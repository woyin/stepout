package subscription

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// qxCiphers 列出 Quantumult X 官方实现接受的 Shadowsocks 加密方式。
var qxCiphers = map[string]bool{
	"none": true, "rc4-md5": true, "rc4-md5-6": true,
	"aes-128-cfb": true, "aes-192-cfb": true, "aes-256-cfb": true,
	"aes-128-ctr": true, "aes-192-ctr": true, "aes-256-ctr": true,
	"bf-cfb": true, "cast5-cfb": true, "des-cfb": true, "rc2-cfb": true, "salsa20": true,
	"chacha20": true, "chacha20-ietf": true, "aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"chacha20-ietf-poly1305": true, "xchacha20-ietf-poly1305": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true,
}

// qxNextParamPattern 识别会被 Quantumult X 解析为新参数的“逗号 + 键 =”片段。
var qxNextParamPattern = regexp.MustCompile(`,\s*[^=,]+[ \t]*=`)

// qxBuilder 按协议渲染完整 Quantumult X 节点行（含 tag）。
type qxBuilder func(Node) (string, error)

// qxBuilders 保存 Quantumult X 各协议的渲染函数映射。
var qxBuilders = map[string]qxBuilder{
	"ss": qxSS, "trojan": qxTrojan, "vmess": qxVMess, "vless": qxVless,
	"http": qxHTTP, "socks5": qxSOCKS5, "anytls": qxAnyTLS, "hysteria2": qxHY2,
}

// renderQuantumultXNodes 校验并渲染 Quantumult X 节点行。
func renderQuantumultXNodes(nodes []Node) ([]byte, error) {
	var out extraOutput
	for i, node := range nodes {
		line, err := quantumultXLine(node)
		if err != nil {
			return nil, extraNodeError(i, err)
		}
		if err := out.appendLine(line); err != nil {
			return nil, err
		}
	}
	return out.data, nil
}

// quantumultXLine 渲染单个 Quantumult X 节点，Reality 参数按上游顺序追加在 tag 之后。
func quantumultXLine(n Node) (string, error) {
	if err := qxValidateName(n); err != nil {
		return "", err
	}
	build, ok := qxBuilders[text(n["type"])]
	if !ok {
		return "", errors.New("unsupported protocol for quantumultx")
	}
	line, err := build(n)
	if err != nil {
		return "", err
	}
	r, err := extraReality(n)
	if err != nil {
		return "", err
	}
	if r == nil {
		return line, nil
	}
	return qxAppendReality(line, r)
}

// qxValidateName 校验 Quantumult X tag 不允许逗号、等号与控制字符。
func qxValidateName(n Node) error {
	name := text(n["name"])
	if strings.ContainsAny(name, "=,\r\n") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("node name contains unsupported Quantumult X delimiters")
	}
	return nil
}

// qxServerPort 校验主机与端口并返回 host:port 前缀值。
func qxServerPort(n Node) (string, error) {
	server := text(n["server"])
	if strings.ContainsAny(server, ":, =\t\r\n;#\"\\[]") || strings.IndexFunc(server, unicode.IsControl) >= 0 {
		return "", errors.New("invalid node server")
	}
	port, err := integer(n["port"])
	if err != nil || port < 1 || port > 65535 {
		return "", errors.New("invalid node port")
	}
	return server + ":" + strconv.Itoa(port), nil
}

// qxAdd 追加不允许逗号或控制字符的 key=value 参数。
func qxAdd(parts []string, key, value string) ([]string, error) {
	if strings.IndexFunc(value, unicode.IsControl) >= 0 || strings.Contains(value, ",") {
		return nil, fmt.Errorf("%s contains unsupported characters", key)
	}
	return append(parts, key+"="+value), nil
}

// qxAddStrict 追加不允许逗号、等号或控制字符的 key=value 参数。
func qxAddStrict(parts []string, key, value string) ([]string, error) {
	if strings.Contains(value, "=") {
		return nil, fmt.Errorf("%s contains unsupported characters", key)
	}
	return qxAdd(parts, key, value)
}

// qxAddPassword 追加允许普通逗号但拒绝参数注入的口令/凭据参数。
func qxAddPassword(parts []string, key, value string) ([]string, error) {
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return nil, fmt.Errorf("%s contains unsupported characters", key)
	}
	if qxNextParamPattern.MatchString(value) {
		return nil, fmt.Errorf("%s contains a Quantumult X parameter separator", key)
	}
	return append(parts, key+"="+value), nil
}

// qxAddBool 在可选布尔字段存在时追加目标布尔参数。
func qxAddBool(parts []string, n Node, field, param string) ([]string, error) {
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

// qxFinish 追加 tag 参数并返回完整节点行。
func qxFinish(parts []string, n Node) (string, error) {
	if err := qxValidateName(n); err != nil {
		return "", err
	}
	parts = append(parts, "tag="+text(n["name"]))
	return strings.Join(parts, ","), nil
}

// qxSS 渲染 Shadowsocks 节点并校验加密方式白名单。
func qxSS(n Node) (string, error) {
	cipher := text(n["cipher"])
	if !qxCiphers[cipher] {
		return "", errors.New("unsupported Quantumult X Shadowsocks cipher")
	}
	host, err := qxServerPort(n)
	if err != nil {
		return "", err
	}
	parts := []string{"shadowsocks=" + host, "method=" + cipher}
	if parts, err = qxAddPassword(parts, "password", text(n["password"])); err != nil {
		return "", err
	}
	if parts, err = qxAppendPolicy(parts, n); err != nil {
		return "", err
	}
	return qxFinish(parts, n)
}

// qxAppendPolicy 追加 tfo 与 udp 通用布尔参数。
func qxAppendPolicy(parts []string, n Node) ([]string, error) {
	var err error
	if parts, err = qxAddBool(parts, n, "tfo", "fast-open"); err != nil {
		return nil, err
	}
	return qxAddBool(parts, n, "udp", "udp-relay")
}

// qxTrojan 渲染 Trojan 节点并拒绝 gRPC 与无映射指纹字段。
func qxTrojan(n Node) (string, error) {
	if transport(n) == "grpc" {
		return "", errors.New("grpc is not supported by quantumultx for trojan")
	}
	if err := rejectExtraField(n, "client-fingerprint", "quantumultx"); err != nil {
		return "", err
	}
	host, err := qxServerPort(n)
	if err != nil {
		return "", err
	}
	parts := []string{"trojan=" + host}
	if parts, err = qxAddPassword(parts, "password", text(n["password"])); err != nil {
		return "", err
	}
	if transport(n) == "ws" {
		parts, err = qxAppendWS(parts, n, true)
	} else {
		parts = append(parts, "over-tls=true")
	}
	if err != nil {
		return "", err
	}
	if parts, err = qxAppendTLS(parts, n, true); err != nil {
		return "", err
	}
	if parts, err = qxAppendPolicy(parts, n); err != nil {
		return "", err
	}
	return qxFinish(parts, n)
}

// qxAppendWS 追加 WebSocket obfs、路径与 Host 参数。
func qxAppendWS(parts []string, n Node, tls bool) ([]string, error) {
	obfs := "ws"
	if tls {
		obfs = "wss"
	}
	parts = append(parts, "obfs="+obfs)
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
	if parts, err = qxAdd(parts, "obfs-uri", path); err != nil {
		return nil, err
	}
	if host != "" {
		if parts, err = qxAdd(parts, "obfs-host", host); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// qxAppendTLS 追加 ALPN 十六进制编码、证书校验与 sni 参数。
func qxAppendTLS(parts []string, n Node, enabled bool) ([]string, error) {
	if !enabled {
		return parts, nil
	}
	var err error
	if parts, err = qxAppendALPN(parts, n); err != nil {
		return nil, err
	}
	if raw, ok := n["skip-cert-verify"]; ok {
		value, valid := raw.(bool)
		if !valid {
			return nil, errors.New("skip-cert-verify must be boolean")
		}
		parts = append(parts, "tls-verification="+strconv.FormatBool(!value))
	}
	sn, err := servername(n)
	if err != nil {
		return nil, err
	}
	if sn != "" {
		parts, err = qxAdd(parts, "tls-host", sn)
		if err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// qxAppendALPN 将 ALPN 列表编码为 Quantumult X 的“长度十六进制+内容十六进制”格式。
func qxAppendALPN(parts []string, n Node) ([]string, error) {
	values, err := alpn(n)
	if err != nil || len(values) == 0 {
		return parts, err
	}
	var encoded strings.Builder
	for _, item := range values {
		if len(item) > 255 {
			return nil, errors.New("Quantumult X ALPN protocol exceeds 255 bytes")
		}
		fmt.Fprintf(&encoded, "%02x%s", len(item), hex.EncodeToString([]byte(item)))
	}
	return append(parts, "tls-alpn="+encoded.String()), nil
}

// qxVMessMethod 返回 Quantumult X 支持的 VMess 加密方式或明确拒绝。
func qxVMessMethod(n Node) (string, error) {
	raw, ok := n["cipher"]
	if !ok {
		return "chacha20-poly1305", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", errors.New("cipher must be string")
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "auto", "chacha20-poly1305", "chacha20-ietf-poly1305":
		return "chacha20-poly1305", nil
	case "none":
		return "none", nil
	default:
		return "", errors.New("unsupported Quantumult X VMess method")
	}
}

// qxVMess 渲染 VMess 节点并拒绝 gRPC、Reality 与指纹字段。
func qxVMess(n Node) (string, error) {
	if transport(n) == "grpc" {
		return "", errors.New("grpc is not supported by quantumultx for vmess")
	}
	if err := rejectExtraFields(n, "quantumultx", "client-fingerprint", "reality-opts"); err != nil {
		return "", err
	}
	host, err := qxServerPort(n)
	if err != nil {
		return "", err
	}
	method, err := qxVMessMethod(n)
	if err != nil {
		return "", err
	}
	parts := []string{"vmess=" + host, "method=" + method}
	if parts, err = qxAddPassword(parts, "password", text(n["uuid"])); err != nil {
		return "", err
	}
	parts, err = qxAppendVMessNet(parts, n)
	if err != nil {
		return "", err
	}
	if parts, err = qxAppendTLS(parts, n, flag(n, "tls")); err != nil {
		return "", err
	}
	aead, err := extraVMessAEAD(n)
	if err != nil {
		return "", err
	}
	parts = append(parts, "aead="+aead)
	if parts, err = qxAppendPolicy(parts, n); err != nil {
		return "", err
	}
	return qxFinish(parts, n)
}

// qxAppendVMessNet 追加 VMess/VLESS 的 WebSocket 或 TCP+TLS 传输参数。
func qxAppendVMessNet(parts []string, n Node) ([]string, error) {
	if transport(n) == "ws" {
		return qxAppendWS(parts, n, flag(n, "tls"))
	}
	if flag(n, "tls") {
		return append(parts, "obfs=over-tls"), nil
	}
	return parts, nil
}

// qxVless 渲染 VLESS 节点并拒绝 gRPC、packet-encoding 与指纹字段。
func qxVless(n Node) (string, error) {
	if transport(n) == "grpc" {
		return "", errors.New("grpc is not supported by quantumultx for vless")
	}
	if err := rejectExtraFields(n, "quantumultx", "packet-encoding", "client-fingerprint"); err != nil {
		return "", err
	}
	host, err := qxServerPort(n)
	if err != nil {
		return "", err
	}
	parts := []string{"vless=" + host, "method=none"}
	if parts, err = qxAddPassword(parts, "password", text(n["uuid"])); err != nil {
		return "", err
	}
	if parts, err = qxAppendVMessNet(parts, n); err != nil {
		return "", err
	}
	if parts, err = qxAppendTLS(parts, n, flag(n, "tls")); err != nil {
		return "", err
	}
	if flow := text(n["flow"]); flow != "" {
		if parts, err = qxAddStrict(parts, "vless-flow", flow); err != nil {
			return "", err
		}
	}
	if parts, err = qxAppendPolicy(parts, n); err != nil {
		return "", err
	}
	return qxFinish(parts, n)
}

// qxHTTP 渲染 HTTP 节点并保留可选认证与 TLS 参数。
func qxHTTP(n Node) (string, error) {
	return qxHTTPStyle(n, "http", false)
}

// qxSOCKS5 渲染 SOCKS5 节点并保留 UDP 中继。
func qxSOCKS5(n Node) (string, error) {
	return qxHTTPStyle(n, "socks5", true)
}

// qxHTTPStyle 渲染 HTTP/SOCKS5 通用字段并可选追加 UDP 中继。
func qxHTTPStyle(n Node, scheme string, withUDP bool) (string, error) {
	host, err := qxServerPort(n)
	if err != nil {
		return "", err
	}
	parts := []string{scheme + "=" + host}
	if parts, err = qxAppendAuth(parts, n); err != nil {
		return "", err
	}
	if parts, err = qxAddBool(parts, n, "tls", "over-tls"); err != nil {
		return "", err
	}
	if parts, err = qxAppendTLS(parts, n, flag(n, "tls")); err != nil {
		return "", err
	}
	if parts, err = qxAddBool(parts, n, "tfo", "fast-open"); err != nil {
		return "", err
	}
	if withUDP {
		if parts, err = qxAddBool(parts, n, "udp", "udp-relay"); err != nil {
			return "", err
		}
	}
	return qxFinish(parts, n)
}

// qxAppendAuth 追加可选 username 与口令参数。
func qxAppendAuth(parts []string, n Node) ([]string, error) {
	var err error
	if raw, ok := n["username"]; ok {
		value, valid := raw.(string)
		if !valid {
			return nil, errors.New("username must be string")
		}
		if value != "" {
			if parts, err = qxAdd(parts, "username", value); err != nil {
				return nil, err
			}
		}
	}
	if raw, ok := n["password"]; ok {
		value, valid := raw.(string)
		if !valid {
			return nil, errors.New("password must be string")
		}
		if value != "" {
			if parts, err = qxAddPassword(parts, "password", value); err != nil {
				return nil, err
			}
		}
	}
	return parts, nil
}

// qxAnyTLS 渲染 AnyTLS 节点并拒绝 Reality、指纹与 packet-encoding。
func qxAnyTLS(n Node) (string, error) {
	if err := rejectExtraFields(n, "quantumultx", "reality-opts", "client-fingerprint", "packet-encoding"); err != nil {
		return "", err
	}
	host, err := qxServerPort(n)
	if err != nil {
		return "", err
	}
	parts := []string{"anytls=" + host}
	if parts, err = qxAddPassword(parts, "password", text(n["password"])); err != nil {
		return "", err
	}
	parts = append(parts, "over-tls=true")
	if parts, err = qxAppendTLS(parts, n, true); err != nil {
		return "", err
	}
	if parts, err = qxAppendPolicy(parts, n); err != nil {
		return "", err
	}
	return qxFinish(parts, n)
}

// qxHY2 渲染 Hysteria2 节点并校验混淆口令、TLS 与下行带宽。
func qxHY2(n Node) (string, error) {
	if err := rejectExtraField(n, "up", "quantumultx"); err != nil {
		return "", err
	}
	host, err := qxServerPort(n)
	if err != nil {
		return "", err
	}
	parts := []string{"hysteria2=" + host}
	if parts, err = qxAddPassword(parts, "password", text(n["password"])); err != nil {
		return "", err
	}
	if parts, err = qxHY2Obfs(parts, n); err != nil {
		return "", err
	}
	if parts, err = qxAppendHY2TLS(parts, n); err != nil {
		return "", err
	}
	if raw, ok := n["down"]; ok {
		value, err := integer(raw)
		if err != nil || value <= 0 {
			return "", errors.New("down must be positive integer Mbps")
		}
		parts = append(parts, "download-bandwidth="+strconv.Itoa(value))
	}
	return qxFinish(parts, n)
}

// qxHY2Obfs 校验并追加 Hysteria2 的 salamander 或 gecko 混淆参数。
func qxHY2Obfs(parts []string, n Node) ([]string, error) {
	obfs := text(n["obfs"])
	raw, hasPass := n["obfs-password"]
	if obfs == "" {
		if hasPass {
			return nil, errors.New("obfs-password requires obfs")
		}
		return parts, nil
	}
	if obfs != "salamander" && obfs != "gecko" {
		return nil, errors.New("unsupported Quantumult X Hysteria2 obfs")
	}
	if !hasPass {
		return nil, errors.New("Quantumult X Hysteria2 obfs requires obfs-password")
	}
	value := text(raw)
	if len([]byte(value)) < 4 {
		return nil, errors.New("Quantumult X Hysteria2 obfs password must be at least 4 bytes")
	}
	return qxAddPassword(parts, obfs+"-password", value)
}

// qxAppendHY2TLS 按上游 Quantumult X 顺序追加 Hysteria2 的 tls-host 与校验参数。
func qxAppendHY2TLS(parts []string, n Node) ([]string, error) {
	var err error
	if parts, err = qxAppendALPN(parts, n); err != nil {
		return nil, err
	}
	sn, err := servername(n)
	if err != nil {
		return nil, err
	}
	if sn != "" {
		if parts, err = qxAdd(parts, "tls-host", sn); err != nil {
			return nil, err
		}
	}
	if raw, ok := n["skip-cert-verify"]; ok {
		value, valid := raw.(bool)
		if !valid {
			return nil, errors.New("skip-cert-verify must be boolean")
		}
		parts = append(parts, "tls-verification="+strconv.FormatBool(!value))
	}
	return parts, nil
}

// qxAppendReality 在 tag 之后按上游顺序追加 Quantumult X Reality 参数。
func qxAppendReality(line string, r map[string]any) (string, error) {
	pub := text(r["public-key"])
	if strings.ContainsAny(pub, ",=\r\n") || pub == "" || strings.IndexFunc(pub, unicode.IsControl) >= 0 {
		return "", errors.New("Quantumult X Reality public-key is invalid")
	}
	line += ",reality-base64-pubkey=" + pub
	if r["short-id"] == nil {
		return line, nil
	}
	sid := text(r["short-id"])
	if strings.ContainsAny(sid, ",=\r\n") || strings.IndexFunc(sid, unicode.IsControl) >= 0 {
		return "", errors.New("Quantumult X Reality short-id is invalid")
	}
	return line + ",reality-hex-shortid=" + sid, nil
}
