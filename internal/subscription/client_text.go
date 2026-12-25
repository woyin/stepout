package subscription

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
)

// maxExtraOutputBytes 是文本客户端节点渲染的单次输出上限（8 MiB）。
const maxExtraOutputBytes = 8 << 20

// extraOutput 以受限缓冲累积文本渲染结果，超限时明确失败。
type extraOutput struct {
	data []byte
}

// appendLine 追加一行文本并校验输出上限。
func (o *extraOutput) appendLine(line string) error {
	if len(line)+1 > maxExtraOutputBytes-len(o.data) {
		return errors.New("output exceeds 8 MiB limit")
	}
	o.data = append(o.data, line...)
	o.data = append(o.data, 10)
	return nil
}

// extraRenderers 保存规范小写目标到节点渲染函数的映射。
var extraRenderers = map[string]func([]Node) ([]byte, error){
	"surfboard":   renderSurfboardNodes,
	"quantumultx": renderQuantumultXNodes,
	"surgemac":    renderSurgeMacNodes,
	"v2ray":       renderV2RayNodes,
}

// WriteExtraNodes 为 Surfboard、Quantumult X、Surge Mac 与 V2Ray 输出纯节点文本。
// 目标仅接受规范小写值 surfboard/quantumultx/surgemac/v2ray，输出不含完整配置段落。
func WriteExtraNodes(w io.Writer, nodes []Node, target string, options ...ExportOptions) error {
	if w == nil {
		return errors.New("writer must not be nil")
	}
	render, ok := extraRenderers[target]
	if !ok {
		return errors.New("unknown target")
	}
	prepared, err := prepareExtraNodes(nodes)
	if err != nil {
		return err
	}
	data, err := render(prepared)
	if err != nil && exportOptionsArgument(options).IncludeUnsupportedProxy {
		// 优先保留严格原转换结果；仅当严格渲染失败时才针对具体目标与协议
		// 省略确实无法表达的提示字段后重试，目标已支持的字段始终保留。
		if retried, retryErr := render(omitUnsupportedHints(prepared, target)); retryErr == nil {
			return writeExtraOutput(w, retried)
		}
	}
	if err != nil {
		return err
	}
	return writeExtraOutput(w, data)
}

// prepareExtraNodes 校验节点数量、复制节点并检查基础字段与重名。
func prepareExtraNodes(nodes []Node) ([]Node, error) {
	if len(nodes) == 0 || len(nodes) > MaxNodes {
		return nil, fmt.Errorf("node count must be 1–%d", MaxNodes)
	}
	out := make([]Node, len(nodes))
	seen := make(map[string]bool, len(nodes))
	for i, node := range nodes {
		copy := cloneNode(node)
		if err := validate(copy); err != nil {
			return nil, extraNodeError(i, err)
		}
		name := text(copy["name"])
		if seen[name] {
			return nil, errors.New("duplicate node name")
		}
		seen[name] = true
		if err := validateTransport(copy); err != nil {
			return nil, extraNodeError(i, err)
		}
		out[i] = copy
	}
	return out, nil
}

// extraNodeError 生成不含节点名与凭据的脱敏节点错误。
func extraNodeError(index int, err error) error {
	return fmt.Errorf("node %d: %w", index+1, err)
}

// writeExtraOutput 写出完整渲染结果并传播写入失败。
func writeExtraOutput(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil || n <= 0 {
			return errors.New("output write failed")
		}
		data = data[n:]
	}
	return nil
}

// extraIdentity 校验并返回 Surfboard/Surge Mac 共用的名称、主机和端口。
func extraIdentity(n Node) (string, string, int, error) {
	name := text(n["name"])
	if len(name) > 512 || strings.TrimSpace(name) != name || strings.ContainsAny(name, "=,[]#;") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", "", 0, errors.New("node name contains unsupported delimiters")
	}
	server := text(n["server"])
	if strings.ContainsAny(server, ",;#\"\\ \t\r\n") {
		return "", "", 0, errors.New("invalid node server")
	}
	port, err := integer(n["port"])
	if err != nil || port < 1 || port > 65535 {
		return "", "", 0, errors.New("invalid node port")
	}
	return name, server, port, nil
}

// extraQuote 校验并必要时为目标参数值加双引号，拒绝引号与反斜杠。
func extraQuote(value string) (string, error) {
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return "", errors.New("value cannot contain control characters")
	}
	if strings.ContainsAny(value, `"\`) {
		return "", errors.New("value cannot contain quote or backslash")
	}
	if value == "" || strings.ContainsAny(value, ",; \t#=") {
		return `"` + value + `"`, nil
	}
	return value, nil
}

// appendExtraKV 追加经过校验与必要引用的 key=value 参数。
func appendExtraKV(parts []string, key, value string) ([]string, error) {
	quoted, err := extraQuote(value)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return append(parts, key+"="+quoted), nil
}

// appendExtraBool 在可选布尔字段存在时追加目标布尔参数。
func appendExtraBool(parts []string, n Node, field, param string) ([]string, error) {
	raw, ok := n[field]
	if !ok {
		return parts, nil
	}
	value, ok := raw.(bool)
	if !ok {
		return nil, fmt.Errorf("%s must be boolean", field)
	}
	return append(parts, param+"="+strconv.FormatBool(value)), nil
}

// appendExtraString 在可选字符串字段非空时追加目标参数。
func appendExtraString(parts []string, n Node, field, param string) ([]string, error) {
	raw, ok := n[field]
	if !ok {
		return parts, nil
	}
	value, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s must be string", field)
	}
	if value == "" {
		return parts, nil
	}
	return appendExtraKV(parts, param, value)
}

// rejectExtraField 在字段存在时返回明确的“不支持”错误。
func rejectExtraField(n Node, field, target string) error {
	if _, ok := n[field]; ok {
		return fmt.Errorf("%s is not supported by %s", field, target)
	}
	return nil
}

// rejectExtraFields 依次检查一组目标不支持的字段。
func rejectExtraFields(n Node, target string, fields ...string) error {
	for _, field := range fields {
		if err := rejectExtraField(n, field, target); err != nil {
			return err
		}
	}
	return nil
}

// appendExtraWS 追加 WebSocket 传输参数，仅允许单个 Host 头。
func appendExtraWS(parts []string, n Node) ([]string, error) {
	parts = append(parts, "ws=true")
	if n["ws-opts"] == nil {
		return parts, nil
	}
	path, headers, err := ws(n)
	if err != nil {
		return nil, err
	}
	host, err := hostOnly(headers)
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(host, "|\"") || strings.IndexFunc(host, unicode.IsControl) >= 0 {
		return nil, errors.New("invalid WS header")
	}
	parts, err = appendExtraKV(parts, "ws-path", path)
	if err != nil {
		return nil, err
	}
	if host != "" {
		parts, err = appendExtraKV(parts, "ws-headers", "Host:"+host)
		if err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// appendExtraGRPC 追加 gRPC 服务名参数并拒绝未知子字段。
func appendExtraGRPC(parts []string, n Node) ([]string, error) {
	opts := object(n["grpc-opts"])
	if opts == nil {
		return nil, errors.New("grpc-opts required")
	}
	if err := only(opts, "grpc-service-name"); err != nil {
		return nil, err
	}
	service, ok := opts["grpc-service-name"].(string)
	if !ok && opts["grpc-service-name"] != nil {
		return nil, errors.New("grpc-service-name must be string")
	}
	parts = append(parts, "grpc=true")
	return appendExtraKV(parts, "grpc-service-name", service)
}

// appendExtraSNI 在 sni/servername 存在时追加通用 sni 参数。
func appendExtraSNI(parts []string, n Node) ([]string, error) {
	sn, err := servername(n)
	if err != nil {
		return nil, err
	}
	if sn == "" {
		return parts, nil
	}
	return appendExtraKV(parts, "sni", sn)
}

// appendExtraTLS 追加通用 TLS 校验、ALPN 与可选客户端指纹参数。
func appendExtraTLS(parts []string, n Node, withALPN, withFP bool) ([]string, error) {
	var err error
	parts, err = appendExtraSNI(parts, n)
	if err != nil {
		return nil, err
	}
	parts, err = appendExtraBool(parts, n, "skip-cert-verify", "skip-cert-verify")
	if err != nil {
		return nil, err
	}
	if withALPN {
		parts, err = appendExtraALPN(parts, n)
		if err != nil {
			return nil, err
		}
	}
	if withFP {
		parts, err = appendExtraString(parts, n, "client-fingerprint", "client-fingerprint")
		if err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// appendExtraALPN 将 ALPN 列表以逗号连接并按需加引号输出。
func appendExtraALPN(parts []string, n Node) ([]string, error) {
	values, err := alpn(n)
	if err != nil || len(values) == 0 {
		return parts, err
	}
	return appendExtraKV(parts, "alpn", strings.Join(values, ","))
}

// extraVMessCipher 将 VMess cipher 映射为目标加密方式，auto 返回空串表示省略。
func extraVMessCipher(n Node) (string, error) {
	raw, ok := n["cipher"]
	if !ok {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", errors.New("cipher must be string")
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "auto":
		return "", nil
	case "aes-128-gcm":
		return "aes-128-gcm", nil
	case "chacha20-poly1305", "chacha20-ietf-poly1305":
		return "chacha20-ietf-poly1305", nil
	default:
		return "", errors.New("unsupported VMess cipher")
	}
}

// extraVMessAEAD 根据 alterId 返回 vmess-aead 布尔值。
func extraVMessAEAD(n Node) (string, error) {
	alterID := 0
	if raw, ok := n["alterId"]; ok {
		value, err := integer(raw)
		if err != nil || value < 0 {
			return "", errors.New("invalid alterId")
		}
		alterID = value
	}
	return strconv.FormatBool(alterID == 0), nil
}

// extraReality 读取并返回已校验的 Reality 参数映射。
func extraReality(n Node) (map[string]any, error) {
	return reality(n)
}
