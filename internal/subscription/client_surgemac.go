package subscription

import (
	"errors"
	"strconv"
	"strings"
)

// surgeMacCiphers 列出 Surge/Surge Mac 官方实现接受的 Shadowsocks 加密方式。
var surgeMacCiphers = map[string]bool{
	"aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"chacha20-ietf-poly1305": true, "xchacha20-ietf-poly1305": true,
	"rc4": true, "rc4-md5": true, "aes-128-cfb": true, "aes-192-cfb": true, "aes-256-cfb": true,
	"aes-128-ctr": true, "aes-192-ctr": true, "aes-256-ctr": true, "bf-cfb": true,
	"camellia-128-cfb": true, "camellia-192-cfb": true, "camellia-256-cfb": true,
	"cast5-cfb": true, "des-cfb": true, "idea-cfb": true, "rc2-cfb": true, "seed-cfb": true,
	"salsa20": true, "chacha20": true, "chacha20-ietf": true, "none": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true,
}

// surgeMacBuilder 按协议生成 Surge Mac 类型名与参数列表。
type surgeMacBuilder func(Node) (string, []string, error)

// surgeMacBuilders 保存 Surge Mac 各协议的渲染函数映射。
var surgeMacBuilders = map[string]surgeMacBuilder{
	"ss": surgeMacSS, "trojan": surgeMacTrojan, "vmess": surgeMacVMess,
	"vless": surgeMacVless, "http": surgeMacHTTP, "socks5": surgeMacSOCKS5,
	"hysteria2": surgeMacHY2, "tuic": surgeMacTUIC, "anytls": surgeMacAnyTLS,
}

// renderSurgeMacNodes 校验并渲染 Surge Mac 节点行（不含完整配置段落）。
func renderSurgeMacNodes(nodes []Node) ([]byte, error) {
	var out extraOutput
	for i, node := range nodes {
		line, err := surgeMacLine(node)
		if err != nil {
			return nil, extraNodeError(i, err)
		}
		if err := out.appendLine(line); err != nil {
			return nil, err
		}
	}
	return out.data, nil
}

// surgeMacLine 渲染单个 Surge Mac 策略行。
func surgeMacLine(n Node) (string, error) {
	name, server, port, err := extraIdentity(n)
	if err != nil {
		return "", err
	}
	build, ok := surgeMacBuilders[text(n["type"])]
	if !ok {
		return "", errors.New("unsupported protocol for surgemac")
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

// surgeMacSS 渲染 Shadowsocks 节点并校验加密方式与 udp/tfo。
func surgeMacSS(n Node) (string, []string, error) {
	cipher := text(n["cipher"])
	if !surgeMacCiphers[cipher] {
		return "", nil, errors.New("unsupported Surge Mac Shadowsocks cipher")
	}
	parts := []string{"encrypt-method=" + cipher}
	var err error
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "tfo", "tfo"); err != nil {
		return "", nil, err
	}
	return "ss", parts, nil
}

// surgeMacTrojan 渲染 Trojan 节点并拒绝 gRPC 与 Reality。
func surgeMacTrojan(n Node) (string, []string, error) {
	network := transport(n)
	if network == "grpc" {
		return "", nil, errors.New("grpc is not supported by surgemac for trojan")
	}
	if err := rejectExtraField(n, "reality-opts", "surgemac"); err != nil {
		return "", nil, err
	}
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if network == "ws" {
		if parts, err = appendExtraWS(parts, n); err != nil {
			return "", nil, err
		}
	}
	if parts, err = appendExtraBool(parts, n, "tls", "tls"); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraTLS(parts, n, true, true); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "tfo", "tfo"); err != nil {
		return "", nil, err
	}
	return "trojan", parts, nil
}

// surgeMacVMess 渲染 VMess 节点并拒绝 gRPC、Reality 与不支持的 cipher。
func surgeMacVMess(n Node) (string, []string, error) {
	if err := surgeMacValidateVMess(n); err != nil {
		return "", nil, err
	}
	parts, err := surgeMacVMessBase(n)
	if err != nil {
		return "", nil, err
	}
	parts, err = surgeMacVMessTail(parts, n)
	if err != nil {
		return "", nil, err
	}
	return "vmess", parts, nil
}

// surgeMacValidateVMess 校验 VMess 目标的传输与 Reality 限制。
func surgeMacValidateVMess(n Node) error {
	if transport(n) == "grpc" {
		return errors.New("grpc is not supported by surgemac for vmess")
	}
	return rejectExtraField(n, "reality-opts", "surgemac")
}

// surgeMacVMessBase 追加 VMess 身份、加密、WS 与 AEAD 参数。
func surgeMacVMessBase(n Node) ([]string, error) {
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

// surgeMacVMessTail 追加 VMess 的 TLS、UDP 与 tfo 参数。
func surgeMacVMessTail(parts []string, n Node) ([]string, error) {
	var err error
	if parts, err = appendExtraBool(parts, n, "tls", "tls"); err != nil {
		return nil, err
	}
	if flag(n, "tls") {
		if parts, err = appendExtraTLS(parts, n, true, true); err != nil {
			return nil, err
		}
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return nil, err
	}
	return appendExtraBool(parts, n, "tfo", "tfo")
}

// surgeMacVless 渲染 VLESS 节点并保留 WS/gRPC、flow、Reality 与 TLS 参数。
func surgeMacVless(n Node) (string, []string, error) {
	if err := surgeMacValidateVless(n); err != nil {
		return "", nil, err
	}
	parts, err := surgeMacVlessBase(n)
	if err != nil {
		return "", nil, err
	}
	if parts, err = surgeMacVLESSTLS(parts, n); err != nil {
		return "", nil, err
	}
	if parts, err = surgeMacPolicy(parts, n); err != nil {
		return "", nil, err
	}
	return "vless", parts, nil
}

// surgeMacValidateVless 校验 VLESS 的 packet-encoding 与 gRPC 组合限制。
func surgeMacValidateVless(n Node) error {
	if err := rejectExtraField(n, "packet-encoding", "surgemac"); err != nil {
		return err
	}
	network := transport(n)
	if network == "grpc" && (text(n["flow"]) != "" || !flag(n, "tls")) {
		return errors.New("VLESS gRPC with flow or without TLS is not supported by surgemac")
	}
	return nil
}

// surgeMacVlessBase 追加 VLESS 身份、传输与 flow 参数。
func surgeMacVlessBase(n Node) ([]string, error) {
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "username", text(n["uuid"])); err != nil {
		return nil, err
	}
	if parts, err = surgeMacVLESSNet(parts, n); err != nil {
		return nil, err
	}
	if flow := text(n["flow"]); flow != "" {
		if parts, err = appendExtraKV(parts, "flow", flow); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// surgeMacPolicy 追加 UDP 中继与 tfo 策略参数。
func surgeMacPolicy(parts []string, n Node) ([]string, error) {
	var err error
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return nil, err
	}
	return appendExtraBool(parts, n, "tfo", "tfo")
}

// surgeMacVLESSNet 追加 VLESS 的 WS 或 gRPC 传输参数。
func surgeMacVLESSNet(parts []string, n Node) ([]string, error) {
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

// surgeMacVLESSTLS 追加 VLESS Reality 或 TLS、ALPN 与指纹参数。
func surgeMacVLESSTLS(parts []string, n Node) ([]string, error) {
	r, err := extraReality(n)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return surgeMacVlessTLS(parts, n)
	}
	return surgeMacAppendReality(parts, n, r)
}

// surgeMacVlessTLS 追加 VLESS 常规 TLS 与 TLS 专属参数。
func surgeMacVlessTLS(parts []string, n Node) ([]string, error) {
	var err error
	if parts, err = appendExtraBool(parts, n, "tls", "tls"); err != nil {
		return nil, err
	}
	if !flag(n, "tls") {
		return parts, nil
	}
	return appendExtraTLS(parts, n, true, true)
}

// surgeMacAppendReality 追加 VLESS Reality 公钥、short-id、SNI、ALPN 与指纹。
func surgeMacAppendReality(parts []string, n Node, r map[string]any) ([]string, error) {
	var err error
	if parts, err = appendExtraKV(parts, "reality-public-key", text(r["public-key"])); err != nil {
		return nil, err
	}
	if r["short-id"] != nil {
		if parts, err = appendExtraKV(parts, "reality-short-id", text(r["short-id"])); err != nil {
			return nil, err
		}
	}
	if parts, err = appendExtraSNI(parts, n); err != nil {
		return nil, err
	}
	if parts, err = appendExtraALPN(parts, n); err != nil {
		return nil, err
	}
	return appendExtraString(parts, n, "client-fingerprint", "client-fingerprint")
}

// surgeMacHTTP 渲染 HTTP/HTTPS 节点并保留认证、TLS 与 tfo。
func surgeMacHTTP(n Node) (string, []string, error) {
	typ := "http"
	if flag(n, "tls") {
		typ = "https"
	}
	parts, err := surgeMacHTTPStyle(n)
	if err != nil {
		return "", nil, err
	}
	parts, err = appendExtraBool(parts, n, "tfo", "tfo")
	return typ, parts, err
}

// surgeMacSOCKS5 渲染 SOCKS5/SOCKS5-TLS 节点并保留 UDP 与 tfo。
func surgeMacSOCKS5(n Node) (string, []string, error) {
	typ := "socks5"
	if flag(n, "tls") {
		typ = "socks5-tls"
	}
	parts, err := surgeMacHTTPStyle(n)
	if err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "tfo", "tfo"); err != nil {
		return "", nil, err
	}
	return typ, parts, nil
}

// surgeMacHTTPStyle 追加 HTTP/SOCKS5 通用认证、TLS 与 tfo 参数。
func surgeMacHTTPStyle(n Node) ([]string, error) {
	parts := []string{}
	var err error
	if parts, err = appendExtraString(parts, n, "username", "username"); err != nil {
		return nil, err
	}
	if parts, err = appendExtraString(parts, n, "password", "password"); err != nil {
		return nil, err
	}
	if flag(n, "tls") {
		if parts, err = appendExtraTLS(parts, n, false, false); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// surgeMacHY2 渲染 Hysteria2 节点并保留混淆、TLS 与下行带宽。
func surgeMacHY2(n Node) (string, []string, error) {
	if err := rejectExtraField(n, "up", "surgemac"); err != nil {
		return "", nil, err
	}
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if parts, err = surgeMacHY2Obfs(parts, n); err != nil {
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

// surgeMacHY2Obfs 校验并追加 Hysteria2 salamander 或 gecko 混淆参数。
func surgeMacHY2Obfs(parts []string, n Node) ([]string, error) {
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

// surgeMacTUIC 渲染 TUIC v5 节点并校验 udp-relay-mode。
func surgeMacTUIC(n Node) (string, []string, error) {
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
	if raw, ok := n["udp-relay-mode"]; ok {
		value, valid := raw.(string)
		if !valid || (value != "native" && value != "quic") {
			return "", nil, errors.New("invalid udp-relay-mode")
		}
		parts = append(parts, "udp-relay-mode="+value)
	}
	return "tuic-v5", parts, nil
}

// surgeMacAnyTLS 渲染 AnyTLS 节点并拒绝 Reality 与 packet-encoding。
func surgeMacAnyTLS(n Node) (string, []string, error) {
	if err := rejectExtraFields(n, "surgemac", "reality-opts", "packet-encoding"); err != nil {
		return "", nil, err
	}
	parts := []string{}
	var err error
	if parts, err = appendExtraKV(parts, "password", text(n["password"])); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraTLS(parts, n, true, true); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "udp", "udp-relay"); err != nil {
		return "", nil, err
	}
	if parts, err = appendExtraBool(parts, n, "tfo", "tfo"); err != nil {
		return "", nil, err
	}
	return "anytls", parts, nil
}
