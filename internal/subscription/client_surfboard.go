package subscription

import (
	"errors"
	"strconv"
	"strings"
)

// surfboardCiphers 列出 Surfboard 官方实现接受的 Shadowsocks 加密方式。
var surfboardCiphers = map[string]bool{
	"aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"chacha20-ietf-poly1305": true, "xchacha20-ietf-poly1305": true,
	"rc4": true, "rc4-md5": true, "aes-128-cfb": true, "aes-192-cfb": true, "aes-256-cfb": true,
	"aes-128-ctr": true, "aes-192-ctr": true, "aes-256-ctr": true, "bf-cfb": true,
	"camellia-128-cfb": true, "camellia-192-cfb": true, "camellia-256-cfb": true,
	"salsa20": true, "chacha20": true, "chacha20-ietf": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true,
}

// surfboardBuilder 按协议生成 Surfboard 类型名与参数列表。
type surfboardBuilder func(Node) (string, []string, error)

// surfboardBuilders 保存 Surfboard 各协议的渲染函数映射。
var surfboardBuilders = map[string]surfboardBuilder{
	"ss": surfboardSS, "trojan": surfboardTrojan, "vmess": surfboardVMess,
	"vless": surfboardVLESSS, "http": surfboardHTTP, "socks5": surfboardSOCKS5,
	"hysteria2": surfboardHY2, "tuic": surfboardTUIC, "anytls": surfboardAnyTLS,
}

// renderSurfboardNodes 流式校验并渲染 Surfboard 节点行。
func renderSurfboardNodes(nodes []Node) ([]byte, error) {
	var out extraOutput
	for i, node := range nodes {
		line, err := surfboardLine(node)
		if err != nil {
			return nil, extraNodeError(i, err)
		}
		if err := out.appendLine(line); err != nil {
			return nil, err
		}
	}
	return out.data, nil
}

// surfboardLine 渲染单个 Surfboard 节点行，不输出完整配置段落。
func surfboardLine(n Node) (string, error) {
	name, server, port, err := extraIdentity(n)
	if err != nil {
		return "", err
	}
	build, ok := surfboardBuilders[text(n["type"])]
	if !ok {
		return "", errors.New("unsupported protocol for surfboard")
	}
	typ, params, err := build(n)
	if err != nil {
		return "", err
	}
	prefix := name + "=" + typ + "," + server + "," + strconv.Itoa(port)
	if len(params) == 0 {
		return prefix, nil
	}
	return prefix + "," + strings.Join(params, ","), nil
}

// surfboardSS 渲染 Shadowsocks 节点并拒绝无映射的 tfo 字段。
func surfboardSS(n Node) (string, []string, error) {
	if err := rejectExtraField(n, "tfo", "surfboard"); err != nil {
		return "", nil, err
	}
	cipher := text(n["cipher"])
	if !surfboardCiphers[cipher] {
		return "", nil, errors.New("unsupported Surfboard Shadowsocks cipher")
	}
	parts := []string{"encrypt-method=" + cipher}
	var err error
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return "", nil, err
	}
	return "ss", parts, nil
}

// surfboardTrojan 渲染 Trojan 节点并拒绝 gRPC、Reality、ALPN 与指纹字段。
func surfboardTrojan(n Node) (string, []string, error) {
	if transport(n) == "grpc" {
		return "", nil, errors.New("grpc is not supported by surfboard for trojan")
	}
	if err := rejectExtraFields(n, "surfboard", "alpn", "client-fingerprint", "reality-opts"); err != nil {
		return "", nil, err
	}
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if transport(n) == "ws" {
		if parts, err = appendExtraWS(parts, n); err != nil {
			return "", nil, err
		}
	}
	if parts, err = appendExtraBool(parts, n, "tls", "tls"); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraTLS(parts, n, false, false); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "tfo", "tfo"); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return "", nil, err
	}
	return "trojan", parts, nil
}

// surfboardVMess 渲染 VMess 节点并拒绝无映射的传输与 TLS 扩展字段。
func surfboardVMess(n Node) (string, []string, error) {
	if err := surfboardValidateVMess(n); err != nil {
		return "", nil, err
	}
	parts, err := surfboardVMessBase(n)
	if err != nil {
		return "", nil, err
	}
	parts, err = surfboardVMessTail(parts, n)
	if err != nil {
		return "", nil, err
	}
	return "vmess", parts, nil
}

// surfboardValidateVMess 校验 VMess 目标的传输与扩展字段限制。
func surfboardValidateVMess(n Node) error {
	if transport(n) == "grpc" {
		return errors.New("grpc is not supported by surfboard for vmess")
	}
	return rejectExtraFields(n, "surfboard", "alpn", "client-fingerprint", "reality-opts", "tfo")
}

// surfboardVMessBase 追加 VMess 身份、加密、WS 与 AEAD 参数。
func surfboardVMessBase(n Node) ([]string, error) {
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "username", text(n["uuid"])); err != nil {
		return nil, err
	}
	cipher, err := extraVMessCipher(n)
	if err != nil {
		return nil, err
	}
	if cipher != "" {
		parts = append(parts, "encrypt-method="+cipher)
	}
	if transport(n) == "ws" {
		if parts, err = appendExtraWS(parts, n); err != nil {
			return nil, err
		}
	}
	aead, err := extraVMessAEAD(n)
	if err != nil {
		return nil, err
	}
	return append(parts, "vmess-aead="+aead), nil
}

// surfboardVMessTail 追加 VMess 的 TLS 与 UDP 中继参数。
func surfboardVMessTail(parts []string, n Node) ([]string, error) {
	var err error
	if parts, err = appendExtraBool(parts, n, "tls", "tls"); err != nil {
		return nil, err
	}
	if parts, err = appendExtraTLS(parts, n, false, false); err != nil {
		return nil, err
	}
	return appendExtraBool(parts, n, "udp", "udp-relay")
}

// surfboardVLESSS 渲染 VLESS 节点并保留 WebSocket、gRPC、flow 与 Reality。
func surfboardVLESSS(n Node) (string, []string, error) {
	if err := rejectExtraFields(n, "surfboard", "packet-encoding", "client-fingerprint", "tfo"); err != nil {
		return "", nil, err
	}
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "username", text(n["uuid"])); err != nil {
		return "", nil, err
	}
	if parts, err = surfboardVLESSNet(parts, n); err != nil {
		return "", nil, err
	}
	if flow := text(n["flow"]); flow != "" {
		if parts, err = appendExtraKV(parts, "flow", flow); err != nil {
			return "", nil, err
		}
	}
	if parts, err = surfboardVLESSTLS(parts, n); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return "", nil, err
	}
	return "vless", parts, nil
}

// surfboardVLESSNet 为 VLESS 追加 WS 或 gRPC 传输参数。
func surfboardVLESSNet(parts []string, n Node) ([]string, error) {
	switch transport(n) {
	case "tcp":
		return parts, nil
	case "ws":
		return appendExtraWS(parts, n)
	case "grpc":
		return appendExtraGRPC(parts, n)
	default:
		return nil, errors.New("unsupported transport")
	}
}

// surfboardVLESSTLS 为 VLESS 追加 Reality 或 TLS/sni/alpn 参数。
func surfboardVLESSTLS(parts []string, n Node) ([]string, error) {
	r, err := extraReality(n)
	if err != nil {
		return nil, err
	}
	if r != nil {
		if parts, err = surfboardAppendReality(parts, r); err != nil {
			return nil, err
		}
		if parts, err = appendExtraSNI(parts, n); err != nil {
			return nil, err
		}
		return appendExtraALPN(parts, n)
	}
	parts, err = appendExtraBool(parts, n, "tls", "tls")
	if err != nil {
		return nil, err
	}
	if parts, err = appendExtraTLS(parts, n, false, false); err != nil {
		return nil, err
	}
	if !flag(n, "tls") {
		return parts, nil
	}
	return appendExtraALPN(parts, n)
}

// surfboardAppendReality 追加 Surfboard 官方 Reality 公钥与 short-id 参数。
func surfboardAppendReality(parts []string, r map[string]any) ([]string, error) {
	var err error
	if parts, err = appendExtraKV(parts, "reality-public-key", text(r["public-key"])); err != nil {
		return nil, err
	}
	if r["short-id"] != nil {
		if parts, err = appendExtraKV(parts, "reality-short-id", text(r["short-id"])); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// surfboardHTTP 渲染 HTTP/HTTPS 节点并拒绝 tfo。
func surfboardHTTP(n Node) (string, []string, error) {
	if err := rejectExtraField(n, "tfo", "surfboard"); err != nil {
		return "", nil, err
	}
	typ := "http"
	if flag(n, "tls") {
		typ = "https"
	}
	parts, err := surfboardHTTPStyle(n)
	return typ, parts, err
}

// surfboardSOCKS5 渲染 SOCKS5 节点并拒绝 tfo。
func surfboardSOCKS5(n Node) (string, []string, error) {
	if err := rejectExtraField(n, "tfo", "surfboard"); err != nil {
		return "", nil, err
	}
	typ := "socks5"
	if flag(n, "tls") {
		typ = "socks5-tls"
	}
	parts, err := surfboardHTTPStyle(n)
	if err != nil {
		return "", nil, err
	}
	parts, err = appendExtraBool(parts, n, "udp", "udp-relay")
	return typ, parts, err
}

// surfboardHTTPStyle 追加 HTTP/SOCKS5 通用认证与 TLS 参数。
func surfboardHTTPStyle(n Node) ([]string, error) {
	parts := []string{}
	var err error
	if parts, err = appendExtraString(parts, n, "username", "username"); err != nil {
		return nil, err
	}
	if parts, err = appendExtraString(parts, n, "password", "password"); err != nil {
		return nil, err
	}
	if flag(n, "tls") {
		return appendExtraTLS(parts, n, false, false)
	}
	return parts, nil
}

// surfboardHY2 渲染 Hysteria2 节点并保留混淆、TLS 与下行带宽。
func surfboardHY2(n Node) (string, []string, error) {
	if err := rejectExtraField(n, "up", "surfboard"); err != nil {
		return "", nil, err
	}
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if parts, err = surfboardHY2Obfs(parts, n); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraTLS(parts, n, false, false); err != nil {
		return "", nil, err
	}
	if raw, ok := n["down"]; ok {
		value, err := integer(raw)
		if err != nil || value <= 0 {
			return "", nil, errors.New("down must be positive integer Mbps")
		}
		parts = append(parts, "download-bandwidth="+strconv.Itoa(value))
	}
	return "hysteria2", parts, nil
}

// surfboardHY2Obfs 校验并追加 Hysteria2 salamander 或 gecko 混淆参数。
func surfboardHY2Obfs(parts []string, n Node) ([]string, error) {
	obfs := text(n["obfs"])
	raw, hasPass := n["obfs-password"]
	if obfs == "" {
		if hasPass {
			return nil, errors.New("obfs-password requires obfs")
		}
		return parts, nil
	}
	if obfs != "salamander" && obfs != "gecko" {
		return nil, errors.New("unsupported HY2 obfs")
	}
	if !hasPass {
		return nil, errors.New("HY2 obfuscation requires obfs-password")
	}
	return appendExtraKV(parts, obfs+"-password", text(raw))
}

// surfboardTUIC 渲染 TUIC v5 节点并拒绝无映射的 udp-relay-mode。
func surfboardTUIC(n Node) (string, []string, error) {
	if err := rejectExtraField(n, "udp-relay-mode", "surfboard"); err != nil {
		return "", nil, err
	}
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "uuid", text(n["uuid"])); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraALPN(parts, n); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraTLS(parts, n, false, false); err != nil {
		return "", nil, err
	}
	return "tuic-v5", parts, nil
}

// surfboardAnyTLS 渲染 AnyTLS 节点并拒绝 Reality、ALPN 与指纹扩展。
func surfboardAnyTLS(n Node) (string, []string, error) {
	if err := rejectExtraFields(n, "surfboard", "reality-opts", "alpn", "client-fingerprint", "packet-encoding"); err != nil {
		return "", nil, err
	}
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraTLS(parts, n, false, false); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "tfo", "tfo"); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return "", nil, err
	}
	return "anytls", parts, nil
}
