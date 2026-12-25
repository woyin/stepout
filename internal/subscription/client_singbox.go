package subscription

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// singBoxSubscription 是 sing-box 节点订阅的顶层结构，仅含 outbounds 与空 endpoints。
type singBoxSubscription struct {
	Outbounds []map[string]any `json:"outbounds"`
	Endpoints []any            `json:"endpoints"`
}

// singBoxSSCiphers 列出 sing-box 官方文档支持的 Shadowsocks 加密方法。
var singBoxSSCiphers = map[string]struct{}{
	"2022-blake3-aes-128-gcm":       {},
	"2022-blake3-aes-256-gcm":       {},
	"2022-blake3-chacha20-poly1305": {},
	"none":                          {},
	"aes-128-gcm":                   {},
	"aes-192-gcm":                   {},
	"aes-256-gcm":                   {},
	"chacha20-ietf-poly1305":        {},
	"xchacha20-ietf-poly1305":       {},
	"aes-128-ctr":                   {},
	"aes-192-ctr":                   {},
	"aes-256-ctr":                   {},
	"aes-128-cfb":                   {},
	"aes-192-cfb":                   {},
	"aes-256-cfb":                   {},
	"rc4-md5":                       {},
	"chacha20-ietf":                 {},
	"xchacha20":                     {},
}

// singBoxProtocolHandlers 按协议分发 sing-box outbound 字段映射器。
var singBoxProtocolHandlers = map[string]func(Node, map[string]any) error{
	"ss":        singBoxSS,
	"vmess":     singBoxVMess,
	"vless":     singBoxVLess,
	"trojan":    singBoxTrojan,
	"http":      singBoxHTTP,
	"socks5":    singBoxSocks5,
	"hysteria2": singBoxHysteria2,
	"tuic":      singBoxTUIC,
	"anytls":    singBoxAnyTLS,
}

// WriteSingBoxNodes 将节点写为 sing-box 合法 outbounds 节点订阅 JSON，不可表达字段明确报错。
func WriteSingBoxNodes(w io.Writer, nodes []Node) error {
	if w == nil {
		return errors.New("writer is nil")
	}
	prepared, err := prepareClientNodes(nodes, true)
	if err != nil {
		return err
	}
	outbounds := make([]map[string]any, 0, len(prepared))
	for _, node := range prepared {
		out, err := singBoxOutbound(node)
		if err != nil {
			return fmt.Errorf("node %q (%s): %w", text(node["name"]), text(node["type"]), err)
		}
		outbounds = append(outbounds, out)
	}
	body, err := encodeClientJSON(singBoxSubscription{Outbounds: outbounds, Endpoints: []any{}}, maxClientOutputBytes)
	if err != nil {
		return err
	}
	return writeClientBytes(w, body)
}

// singBoxOutbound 生成单个节点的 outbound 基础字段并调用协议映射器。
func singBoxOutbound(n Node) (map[string]any, error) {
	out := map[string]any{"tag": n["name"], "server": n["server"], "server_port": number(n, "port")}
	handler, ok := singBoxProtocolHandlers[text(n["type"])]
	if !ok {
		return nil, errors.New("unsupported protocol")
	}
	if err := handler(n, out); err != nil {
		return nil, err
	}
	return out, nil
}

// singBoxSS 映射 Shadowsocks outbound 的加密方法、密码与拨号字段。
func singBoxSS(n Node, out map[string]any) error {
	cipher := text(n["cipher"])
	if _, ok := singBoxSSCiphers[cipher]; !ok {
		return errors.New("unsupported Shadowsocks cipher for sing-box")
	}
	out["type"] = "shadowsocks"
	out["method"] = cipher
	out["password"] = n["password"]
	return singBoxDialFields(n, out, true)
}

// singBoxVMess 映射 VMess outbound 的认证、加密、传输与 TLS 字段。
func singBoxVMess(n Node, out map[string]any) error {
	out["type"] = "vmess"
	out["uuid"] = n["uuid"]
	out["security"] = singBoxVMessSecurity(text(n["cipher"]))
	out["alter_id"] = number(n, "alterId")
	if err := singBoxApplyPacketEncoding(n, out); err != nil {
		return err
	}
	if err := singBoxDialFields(n, out, true); err != nil {
		return err
	}
	return singBoxApplyTLSAndTransport(n, out, false)
}

// singBoxVLess 映射 VLESS outbound 的 UUID、flow、packet_encoding 与传输字段。
func singBoxVLess(n Node, out map[string]any) error {
	out["type"] = "vless"
	out["uuid"] = n["uuid"]
	if flow := text(n["flow"]); flow != "" {
		out["flow"] = flow
	}
	if err := singBoxApplyPacketEncoding(n, out); err != nil {
		return err
	}
	if err := singBoxDialFields(n, out, true); err != nil {
		return err
	}
	return singBoxApplyTLSAndTransport(n, out, false)
}

// singBoxTrojan 映射 Trojan outbound 的密码、TLS 与传输字段。
func singBoxTrojan(n Node, out map[string]any) error {
	out["type"] = "trojan"
	out["password"] = n["password"]
	if err := singBoxDialFields(n, out, true); err != nil {
		return err
	}
	return singBoxApplyTLSAndTransport(n, out, true)
}

// singBoxHTTP 映射 HTTP CONNECT outbound 的凭据、TL 与拨号字段。
func singBoxHTTP(n Node, out map[string]any) error {
	out["type"] = "http"
	singBoxSetCredentials(n, out)
	if err := singBoxDialFields(n, out, false); err != nil {
		return err
	}
	return singBoxApplyTLSAndTransport(n, out, false)
}

// singBoxSocks5 映射 SOCKS5 outbound，并拒绝 sing-box 不支持的 SOCKS TLS。
func singBoxSocks5(n Node, out map[string]any) error {
	if secure(n) {
		return errors.New("SOCKS5 TLS is not supported by sing-box")
	}
	out["type"] = "socks"
	out["version"] = "5"
	singBoxSetCredentials(n, out)
	return singBoxDialFields(n, out, true)
}

// singBoxHysteria2 映射 Hysteria2 outbound 的认证、混淆、带宽与 TLS 字段。
func singBoxHysteria2(n Node, out map[string]any) error {
	out["type"] = "hysteria2"
	out["password"] = n["password"]
	if err := singBoxHysteria2Obfs(n, out); err != nil {
		return err
	}
	if err := singBoxHysteria2Bandwidth(n, out); err != nil {
		return err
	}
	if err := singBoxDialFields(n, out, true); err != nil {
		return err
	}
	return singBoxApplyTLSAndTransport(n, out, true)
}

// singBoxHysteria2Obfs 映射 Hysteria2 QUIC 混淆配置，无法表达的混淆值明确报错。
func singBoxHysteria2Obfs(n Node, out map[string]any) error {
	obfs := text(n["obfs"])
	key := text(n["obfs-password"])
	if obfs == "" {
		if key != "" {
			return errors.New("Hysteria2 obfs-password requires obfs")
		}
		return nil
	}
	if obfs != "salamander" && obfs != "gecko" {
		return errors.New("unsupported Hysteria2 obfs for sing-box")
	}
	if key == "" {
		return errors.New("Hysteria2 obfs requires obfs-password")
	}
	out["obfs"] = map[string]any{"type": obfs, "password": key}
	return nil
}

// singBoxHysteria2Bandwidth 将 Hysteria2 上下行带宽映射为 up_mbps/down_mbps。
func singBoxHysteria2Bandwidth(n Node, out map[string]any) error {
	for _, pair := range [][2]string{{"up", "up_mbps"}, {"down", "down_mbps"}} {
		if n[pair[0]] == nil {
			continue
		}
		value, err := integer(n[pair[0]])
		if err != nil || value <= 0 {
			return fmt.Errorf("invalid Hysteria2 %s bandwidth", pair[0])
		}
		out[pair[1]] = value
	}
	return nil
}

// singBoxTUIC 映射 TUIC outbound 的凭据、UDP 中继模式与 TLS 字段。
func singBoxTUIC(n Node, out map[string]any) error {
	out["type"] = "tuic"
	out["uuid"] = n["uuid"]
	out["password"] = n["password"]
	mode := text(n["udp-relay-mode"])
	switch mode {
	case "", "native":
	case "quic":
		out["udp_relay_mode"] = "quic"
	default:
		return errors.New("unsupported TUIC udp-relay-mode")
	}
	if err := singBoxDialFields(n, out, true); err != nil {
		return err
	}
	return singBoxApplyTLSAndTransport(n, out, true)
}

// singBoxAnyTLS 映射 AnyTLS outbound，并拒绝 sing-box 无法表达的 UDP 与包编码设置。
func singBoxAnyTLS(n Node, out map[string]any) error {
	if pe := text(n["packet-encoding"]); pe != "" && pe != "none" {
		return errors.New("packet-encoding is not representable for anytls outbound")
	}
	out["type"] = "anytls"
	out["password"] = n["password"]
	if err := singBoxDialFields(n, out, false); err != nil {
		return err
	}
	return singBoxApplyTLSAndTransport(n, out, true)
}

// singBoxSetCredentials 按原版真值规则写入 HTTP/SOCKS 用户名与密码。
func singBoxSetCredentials(n Node, out map[string]any) {
	if username := text(n["username"]); username != "" {
		out["username"] = username
	}
	if password := text(n["password"]); password != "" {
		out["password"] = password
	}
}

// singBoxApplyPacketEncoding 仅映射 sing-box 支持的 xudp/packetaddr 包编码。
func singBoxApplyPacketEncoding(n Node, out map[string]any) error {
	value := text(n["packet-encoding"])
	switch value {
	case "", "none":
		return nil
	case "xudp", "packetaddr":
		out["packet_encoding"] = value
		return nil
	default:
		return errors.New("unsupported packet-encoding")
	}
}

// singBoxDialFields 映射 udp 与 tfo 拨号字段，无法表达的 udp=false 明确报错。
func singBoxDialFields(n Node, out map[string]any, supportsNetwork bool) error {
	if value, ok := n["udp"]; ok {
		enabled, valid := value.(bool)
		if !valid {
			return errors.New("udp must be boolean")
		}
		if !enabled {
			if !supportsNetwork {
				return fmt.Errorf("udp=false is not representable for %s outbound", text(n["type"]))
			}
			out["network"] = "tcp"
		}
	}
	if flag(n, "tfo") {
		out["tcp_fast_open"] = true
	}
	return nil
}

// singBoxApplyTLSAndTransport 按需写入 tls 与 transport 对象。
func singBoxApplyTLSAndTransport(n Node, out map[string]any, tlsAlways bool) error {
	tls, err := singBoxTLS(n, tlsAlways)
	if err != nil {
		return err
	}
	if tls != nil {
		out["tls"] = tls
	}
	transport, err := singBoxTransport(n)
	if err != nil {
		return err
	}
	if transport != nil {
		out["transport"] = transport
	}
	return nil
}

// singBoxTLS 构建 outbound TLS 对象，协议强制 TLS 或源节点启用 TLS 时输出。
func singBoxTLS(n Node, alwaysEnabled bool) (map[string]any, error) {
	if !alwaysEnabled && !secure(n) {
		return nil, nil
	}
	tls, err := singBoxTLSBase(n)
	if err != nil {
		return nil, err
	}
	if err := singBoxTLSALPN(n, tls); err != nil {
		return nil, err
	}
	hasReality, err := singBoxTLSReality(n, tls)
	if err != nil {
		return nil, err
	}
	if err := singBoxTLSUtls(n, tls, hasReality); err != nil {
		return nil, err
	}
	return tls, nil
}

// singBoxTLSBase 写入 TLS 基础开关、服务名与证书校验开关。
func singBoxTLSBase(n Node) (map[string]any, error) {
	serverName, err := servername(n)
	if err != nil {
		return nil, err
	}
	if serverName == "" {
		serverName = text(n["server"])
	}
	return map[string]any{"enabled": true, "server_name": serverName, "insecure": flag(n, "skip-cert-verify")}, nil
}

// singBoxTLSALPN 将源节点 ALPN 列表写入 TLS 对象。
func singBoxTLSALPN(n Node, tls map[string]any) error {
	values, err := alpn(n)
	if err != nil {
		return err
	}
	if len(values) > 0 {
		tls["alpn"] = values
	}
	return nil
}

// singBoxTLSReality 映射 Reality 公钥与短 ID，并返回是否启用 Reality。
func singBoxTLSReality(n Node, tls map[string]any) (bool, error) {
	opts, err := reality(n)
	if err != nil || opts == nil {
		return false, err
	}
	entry := map[string]any{"enabled": true, "public_key": opts["public-key"]}
	if short := text(opts["short-id"]); short != "" {
		entry["short_id"] = short
	}
	tls["reality"] = entry
	return true, nil
}

// singBoxTLSUtls 映射客户端指纹；Reality 未指定指纹时沿用上游默认 chrome。
func singBoxTLSUtls(n Node, tls map[string]any, hasReality bool) error {
	raw := strings.TrimSpace(text(n["client-fingerprint"]))
	if raw == "" {
		if hasReality {
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
		}
		return nil
	}
	fingerprint, ok := singBoxFingerprint(raw)
	if !ok {
		return errors.New("unsupported client-fingerprint for sing-box")
	}
	tls["utls"] = map[string]any{"enabled": true, "fingerprint": fingerprint}
	return nil
}

// singBoxFingerprint 将客户端指纹归一化为 sing-box utls 支持列表内的值。
func singBoxFingerprint(value string) (string, bool) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "chrome", "firefox", "edge", "safari", "360", "qq", "ios", "android", "random", "randomized":
		return normalized, true
	default:
		return "", false
	}
}

// singBoxVMessSecurity 按上游规则归一化 VMess 加密方式，未知值回退 auto。
func singBoxVMessSecurity(cipher string) string {
	value := strings.ToLower(strings.TrimSpace(cipher))
	switch value {
	case "":
		return "auto"
	case "chacha20-ietf-poly1305":
		return "chacha20-poly1305"
	case "auto", "none", "zero", "aes-128-gcm", "chacha20-poly1305":
		return value
	default:
		return "auto"
	}
}

// singBoxTransport 构建 V2Ray Transport；TCP 不输出 transport 对象。
func singBoxTransport(n Node) (map[string]any, error) {
	switch transport(n) {
	case "tcp":
		return nil, nil
	case "ws":
		return singBoxWSTransport(n)
	case "grpc":
		return singBoxGRPCTransport(n)
	default:
		return nil, fmt.Errorf("unsupported transport %s", transport(n))
	}
}

// singBoxWSTransport 映射 WebSocket path 与 headers，保留缺失路径的默认根路径。
func singBoxWSTransport(n Node) (map[string]any, error) {
	path, headers, err := ws(n)
	if err != nil {
		return nil, err
	}
	outputHeaders := map[string]string{}
	for key, value := range headers {
		if textValue := text(value); textValue != "" {
			outputHeaders[key] = textValue
		}
	}
	return map[string]any{"type": "ws", "path": path, "headers": outputHeaders}, nil
}

// singBoxGRPCTransport 映射 gRPC 服务名。
func singBoxGRPCTransport(n Node) (map[string]any, error) {
	transport := map[string]any{"type": "grpc"}
	if opts := object(n["grpc-opts"]); opts != nil {
		if name := text(opts["grpc-service-name"]); name != "" {
			transport["service_name"] = name
		}
	}
	return transport, nil
}
