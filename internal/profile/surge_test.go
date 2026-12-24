package profile

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// surgeSampleNodes 返回覆盖常见协议的 Surge 测试节点集合。
func surgeSampleNodes() []subscription.Node {
	return []subscription.Node{
		{"name": "SS 节点", "type": "ss", "server": "2001:db8::1", "port": 443, "cipher": "aes-128-gcm", "password": "a:@/测试", "udp": true, "tfo": false},
		{"name": "Trojan", "type": "trojan", "server": "t.example", "port": 443, "password": "secret", "sni": "tls.example", "udp": true, "tfo": true, "alpn": []any{"h2", "http/1.1"}, "client-fingerprint": "chrome"},
		{"name": "VLESS", "type": "vless", "server": "v.example", "port": 443, "uuid": "id", "tls": true, "servername": "tls.example", "network": "ws", "ws-opts": map[string]any{"path": "/socket?ed=1", "headers": map[string]any{"Host": "cdn.example"}}, "udp": true, "alpn": []any{"h2"}, "client-fingerprint": "chrome"},
		{"name": "VMess", "type": "vmess", "server": "m.example", "port": 443, "uuid": "id", "alterId": 0, "cipher": "auto", "tls": true, "sni": "tls.example", "network": "ws", "ws-opts": map[string]any{"path": "/ws"}},
		{"name": "HTTP", "type": "http", "server": "h.example", "port": 8080, "username": "u", "password": "p", "tls": true, "sni": "tls.example", "tfo": true},
		{"name": "SOCKS", "type": "socks5", "server": "s.example", "port": 1080, "username": "u", "password": "p", "udp": true},
		{"name": "HY2", "type": "hysteria2", "server": "hy.example", "port": 443, "password": "p", "sni": "tls.example", "skip-cert-verify": true, "obfs": "salamander", "obfs-password": "op", "up": 50, "down": 60},
		{"name": "TUIC", "type": "tuic", "server": "tu.example", "port": 443, "uuid": "id", "password": "p", "sni": "tls.example", "alpn": []any{"h3"}, "udp-relay-mode": "native"},
		{"name": "AnyTLS", "type": "anytls", "server": "a.example", "port": 443, "password": "p", "sni": "tls.example", "udp": true, "tfo": true, "alpn": []any{"h2"}, "client-fingerprint": "chrome"},
		{"name": "Reality", "type": "vless", "server": "r.example", "port": 443, "uuid": "id", "tls": true, "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "svc"}, "reality-opts": map[string]any{"public-key": "pbk", "short-id": "sid"}},
	}
}

// TestWriteSurgeDefaultConfig 验证空模板生成含 [Proxy] 的完整 Surge 配置并保留协议字段。
func TestWriteSurgeDefaultConfig(t *testing.T) {
	nodes := surgeSampleNodes()
	var buf bytes.Buffer
	if err := Write(&buf, nodes, "surge", ""); err != nil {
		t.Fatal(err)
	}
	body := buf.String()
	sections := []string{"[General]", "[Proxy]", "[Proxy Group]", "[Rule]", "FINAL,PROXY"}
	for _, section := range sections {
		if !strings.Contains(body, section) {
			t.Fatalf("缺少段落 %s", section)
		}
	}
	checks := []string{
		"SS 节点 = ss, 2001:db8::1, 443, encrypt-method=aes-128-gcm, password=a:@/测试, udp-relay=true, tfo=false",
		"Trojan = trojan, t.example, 443",
		"password=secret",
		"alpn=\"h2,http/1.1\"",
		"VLESS = vless, v.example, 443",
		"username=id",
		"tls=true",
		"sni=tls.example",
		"ws=true",
		"ws-path=/socket?ed=1",
		"ws-headers=Host:cdn.example",
		"VMess = vmess, m.example, 443",
		"vmess-aead=true",
		"encrypt-method=auto",
		"HTTP = http, h.example, 8080",
		"SOCKS = socks5, s.example, 1080",
		"HY2 = hysteria2, hy.example, 443",
		"obfs=salamander",
		"obfs-password=op",
		"upload-bandwidth=50",
		"download-bandwidth=60",
		"TUIC = tuic-v5, tu.example, 443",
		"udp-relay-mode=native",
		"alpn=h3",
		"AnyTLS = anytls, a.example, 443",
		"Reality = vless, r.example, 443",
		"grpc=true",
		"grpc-service-name=svc",
		"reality-pbk=pbk",
		"reality-sid=sid",
	}
	for _, want := range checks {
		if !strings.Contains(body, want) {
			t.Fatalf("Surge 输出缺少 %q:\n%s", want, body)
		}
	}
	for _, node := range nodes {
		if !strings.Contains(body, node["name"].(string)) {
			t.Fatalf("策略组缺少节点 %s", node["name"])
		}
	}
}

// TestWriteSurgeTemplate 验证模板中 [Proxy] 被替换而其余段落保留。
func TestWriteSurgeTemplate(t *testing.T) {
	nodes := surgeSampleNodes()[:2]
	template := "[General]\nloglevel = notify\n\n[Proxy]\nold = ss, 1.1.1.1, 443, encrypt-method=aes-128-gcm, password=x\n\n[Proxy Group]\nPROXY = select, DIRECT\n\n[Rule]\nFINAL,DIRECT\n"
	var buf bytes.Buffer
	if err := Write(&buf, nodes, "surge", template); err != nil {
		t.Fatal(err)
	}
	body := buf.String()
	if strings.Contains(body, "old = ss") {
		t.Fatal("模板旧代理未替换")
	}
	for _, kept := range []string{"[General]", "loglevel = notify", "[Proxy Group]", "PROXY = select, DIRECT", "[Rule]", "FINAL,DIRECT"} {
		if !strings.Contains(body, kept) {
			t.Fatalf("模板段落丢失: %s", kept)
		}
	}
	if !strings.Contains(body, "SS 节点 = ss") || !strings.Contains(body, "Trojan = trojan") {
		t.Fatalf("新节点未写入: %s", body)
	}
}

// TestWriteSurgeTemplateAppendAndErrors 验证无 [Proxy] 时追加，以及多 [Proxy] 和过长模板失败。
func TestWriteSurgeTemplateAppendAndErrors(t *testing.T) {
	nodes := surgeSampleNodes()[:1]
	var buf bytes.Buffer
	if err := Write(&buf, nodes, "surge", "[General]\nloglevel = notify\n[Rule]\nFINAL,DIRECT"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "[Proxy]\nSS 节点 = ss") {
		t.Fatalf("缺少追加的 [Proxy]: %s", buf.String())
	}
	buf.Reset()
	multi := "[Proxy]\na = b\n[Proxy]\nc = d\n"
	if err := Write(&buf, nodes, "surge", multi); err == nil {
		t.Fatal("多个 [Proxy] 段落应失败")
	}
	buf.Reset()
	huge := "[General]\n" + strings.Repeat("#", maxTemplateBytes)
	if err := Write(&buf, nodes, "surge", huge); err == nil {
		t.Fatal("超大模板应失败")
	}
}

// TestWriteSurgeTemplateTailAndComments 验证 [Proxy] 位于末尾及尾随注释保留。
func TestWriteSurgeTemplateTailAndComments(t *testing.T) {
	nodes := surgeSampleNodes()[:1]
	template := "[General]\nloglevel = notify\n\n[Proxy]\nold = ss, 1.1.1.1, 443\n# 保留注释\n"
	var buf bytes.Buffer
	if err := Write(&buf, nodes, "surge", template); err != nil {
		t.Fatal(err)
	}
	body := buf.String()
	if strings.Contains(body, "old = ss") || !strings.Contains(body, "# 保留注释") {
		t.Fatalf("尾部 Surge 模板处理错误: %s", body)
	}
	if !strings.Contains(body, "SS 节点 = ss") {
		t.Fatalf("缺少新节点: %s", body)
	}
	template2 := "[Proxy]\nold = ss, 1.1.1.1, 443\n# 下一段注释\n[Proxy Group]\nPROXY = select, DIRECT\n"
	buf.Reset()
	if err := Write(&buf, nodes, "surge", template2); err != nil {
		t.Fatal(err)
	}
	body = buf.String()
	if strings.Contains(body, "old = ss") || !strings.Contains(body, "# 下一段注释") {
		t.Fatalf("段落间注释未保留: %s", body)
	}
}

// TestWriteSurgeTemplateWriterError 验证模板写入阶段错误会及时返回。
func TestWriteSurgeTemplateWriterError(t *testing.T) {
	nodes := surgeSampleNodes()[:1]
	failing := &failAfterWriter{remaining: 5, err: errors.New("写失败")}
	if err := Write(failing, nodes, "surge", "[General]\nloglevel = notify\n[Proxy]\n"); err == nil {
		t.Fatal("模板写入错误应返回")
	}
}

// TestWriteSurgeDuplicateNames 验证 Surge 同样执行跨节点重名检查。
func TestWriteSurgeDuplicateNames(t *testing.T) {
	node := surgeSampleNodes()[0]
	var buf bytes.Buffer
	if err := Write(&buf, []subscription.Node{node, node}, "surge", ""); err == nil || buf.Len() != 0 {
		t.Fatal("Surge 重名应在写出前失败")
	}
}

// TestSurgeProtocolFieldRejections 验证 Surge 映射严格拒绝未映射字段和不可表达配置。
func TestSurgeProtocolFieldRejections(t *testing.T) {
	ss := subscription.Node{"name": "n", "type": "ss", "server": "x.example", "port": 443, "cipher": "aes-128-gcm", "password": "p", "plugin": "obfs"}
	cases := []subscription.Node{
		{"name": "n", "type": "unknown", "server": "x", "port": 443},
		ss,
		{"name": "n", "type": "trojan", "server": "x", "port": 443},
		{"name": "bad, name", "type": "ss", "server": "x", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": " padded", "type": "ss", "server": "x", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "n", "type": "ss", "server": "bad,host", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "n", "type": "ss", "server": "x", "port": 0, "cipher": "aes-128-gcm", "password": "p"},
		{"name": 1, "type": "ss", "server": "x", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "n", "type": 1, "server": "x", "port": 443},
		{"name": "n", "type": "ss", "server": "x", "port": "bad", "cipher": "aes-128-gcm", "password": "p"},
		{"name": "n", "type": "ss", "server": "x", "port": 443, "cipher": "aes-128-gcm", "password": "p", "udp": "yes"},
		{"name": "n", "type": "ss", "server": "x", "port": 443, "cipher": 1, "password": "p"},
		{"name": "n", "type": "ss", "server": "x", "port": 443, "cipher": "", "password": "p"},
	}
	for i, node := range cases {
		var buf bytes.Buffer
		if err := Write(&buf, []subscription.Node{node}, "surge", ""); err == nil {
			t.Fatalf("case %d 应被拒绝", i)
		}
	}
}

// TestSurgeFeatureRejections 验证协议特性冲突、传输限制和字段映射错误。
func TestSurgeFeatureRejections(t *testing.T) {
	cases := []subscription.Node{
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "packet-encoding": "xudp"},
		{"name": "n", "type": "vmess", "server": "x", "port": 443, "uuid": "id", "alterId": 4},
		{"name": "n", "type": "vmess", "server": "x", "port": 443, "uuid": "id", "cipher": "bad"},
		{"name": "n", "type": "hysteria2", "server": "x", "port": 443, "password": "p", "obfs": "bad"},
		{"name": "n", "type": "hysteria2", "server": "x", "port": 443, "password": "p", "obfs-password": "op"},
		{"name": "n", "type": "hysteria2", "server": "x", "port": 443, "password": "p", "up": 0},
		{"name": "n", "type": "tuic", "server": "x", "port": 443, "uuid": "id", "password": "p", "udp-relay-mode": "bad"},
		{"name": "n", "type": "anytls", "server": "x", "port": 443, "password": "p", "network": "ws"},
		{"name": "n", "type": "anytls", "server": "x", "port": 443, "password": "p", "packet-encoding": "xudp"},
		{"name": "n", "type": "trojan", "server": "x", "port": 443, "password": "p", "tls": false},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "sni": "s"},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "sni": "a", "servername": "b"},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "alpn": "h2"},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{"path": 1}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{"headers": map[string]any{"X": "y"}}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{"headers": "bad"}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{"headers": map[string]any{"host": "a", "Host": "b"}}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{"unknown": 1}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "grpc"},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": 1}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "quic"},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "ws-opts": map[string]any{}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "grpc-opts": map[string]any{}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": false, "reality-opts": map[string]any{"public-key": "k"}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "reality-opts": "bad"},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "reality-opts": map[string]any{"public-key": 1}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "reality-opts": map[string]any{"public-key": "k", "short-id": 1}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "skip-cert-verify": true, "reality-opts": map[string]any{"public-key": "k"}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{"path": "/"}, "reality-opts": map[string]any{"public-key": "k"}},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "flow": "bad"},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{}, "flow": "xtls-rprx-vision"},
		{"name": "n", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "flow": "xtls-rprx-vision", "network": "ws", "ws-opts": map[string]any{}},
	}
	for i, node := range cases {
		var buf bytes.Buffer
		if err := Write(&buf, []subscription.Node{node}, "surge", ""); err == nil {
			t.Fatalf("case %d 应被拒绝: %#v", i, node)
		}
	}
}

// TestSurgeMappingVariants 验证 http/socks/grpc/ws 等可选字段组合与错误边界。
func TestSurgeMappingVariants(t *testing.T) {
	cases := []subscription.Node{
		{"name": "tcp", "type": "vless", "server": "x", "port": 443, "uuid": "id"},
		{"name": "grpc", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "svc"}},
		{"name": "ws-default", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws"},
		{"name": "ws-headers", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{"path": "", "headers": map[string]any{"Host": "cdn"}}},
		{"name": "ws-empty-host", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "network": "ws", "ws-opts": map[string]any{"headers": map[string]any{}}},
		{"name": "hy2-plain", "type": "hysteria2", "server": "x", "port": 443, "password": "p"},
		{"name": "hy2-empty-obfs", "type": "hysteria2", "server": "x", "port": 443, "password": "p", "obfs": ""},
		{"name": "tuic-quic", "type": "tuic", "server": "x", "port": 443, "uuid": "id", "password": "p", "udp-relay-mode": "quic"},
		{"name": "http-no-creds", "type": "http", "server": "x", "port": 80},
		{"name": "anytls-tcp", "type": "anytls", "server": "x", "port": 443, "password": "p", "network": "tcp"},
		{"name": "flow", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "flow": "xtls-rprx-vision"},
		{"name": "empty-flow", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "flow": ""},
		{"name": "cipher-empty", "type": "vmess", "server": "x", "port": 443, "uuid": "id", "cipher": ""},
		{"name": "no-cipher", "type": "vmess", "server": "x", "port": 443, "uuid": "id"},
		{"name": "cipher-legacy", "type": "vmess", "server": "x", "port": 443, "uuid": "id", "cipher": "chacha20-ietf-poly1305"},
		{"name": "reality-no-sid", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "reality-opts": map[string]any{"public-key": "k"}},
		{"name": "reality-empty-sid", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "reality-opts": map[string]any{"public-key": "k", "short-id": ""}},
		{"name": "trojan-ws", "type": "trojan", "server": "x", "port": 443, "password": "p", "network": "ws", "ws-opts": map[string]any{"path": "/p", "headers": map[string]any{"Host": "cdn"}}},
		{"name": "socks-tls", "type": "socks5", "server": "x", "port": 1080, "tls": true, "sni": "s"},
	}
	for i, node := range cases {
		var buf bytes.Buffer
		if err := Write(&buf, []subscription.Node{node}, "surge", ""); err != nil {
			t.Fatalf("case %d 应成功: %v", i, err)
		}
		if !strings.Contains(buf.String(), "[Proxy]") {
			t.Fatalf("case %d 缺少 [Proxy]", i)
		}
	}
}

// TestSurgeIdentityHelperErrors 验证身份解析辅助函数的防御性错误。
func TestSurgeIdentityHelperErrors(t *testing.T) {
	if _, err := parseSurgeIdentity(subscription.Node{"name": "n"}); err == nil {
		t.Fatal("缺失字段应失败")
	}
	if _, err := parseSurgeIdentity(subscription.Node{"name": strings.Repeat("a", 513), "type": "ss", "server": "x", "port": 443}); err == nil {
		t.Fatal("超长名称应失败")
	}
	if _, err := parseSurgeIdentity(subscription.Node{"name": "a\x00", "type": "ss", "server": "x", "port": 443}); err == nil {
		t.Fatal("控制字符名称应失败")
	}
	if _, err := parseSurgeIdentity(subscription.Node{"name": "n", "type": "ss", "server": "bad server", "port": 443}); err == nil {
		t.Fatal("非法服务器应失败")
	}
	if _, err := parseSurgeIdentity(subscription.Node{"name": "n", "type": "ss", "server": "x", "port": 70000}); err == nil {
		t.Fatal("非法端口应失败")
	}
}

// TestSurgeNumberAndFieldHelperErrors 验证数值、字段和必需项校验辅助函数。
func TestSurgeNumberAndFieldHelperErrors(t *testing.T) {
	if _, err := surgeInteger(1.5); err == nil {
		t.Fatal("小数端口应失败")
	}
	if _, err := surgeInteger(uint64(1) << 63); err == nil {
		t.Fatal("超大整数应失败")
	}
	if err := validateSurgeFields(subscription.Node{"x": 1}, "ss"); err == nil {
		t.Fatal("未知字段应失败")
	}
	if err := validateSurgeRequired(subscription.Node{"cipher": 1}, "ss"); err == nil {
		t.Fatal("必需字符串字段应失败")
	}
	if typ := surgeTypeName("custom"); typ != "custom" {
		t.Fatalf("未知类型名应原样返回: %s", typ)
	}
}

// TestSurgeAlpnAndQuoteHelperErrors 验证 ALPN 与值转义辅助函数的错误分支。
func TestSurgeAlpnAndQuoteHelperErrors(t *testing.T) {
	if _, err := surgeAlpnValues("bad"); err == nil {
		t.Fatal("非数组 alpn 应失败")
	}
	if _, err := surgeAlpnValues([]any{1}); err == nil {
		t.Fatal("非字符串 alpn 应失败")
	}
	if _, err := surgeAlpnValues([]string{""}); err == nil {
		t.Fatal("空 alpn 应失败")
	}
	if _, err := surgeQuote("a\nb"); err == nil {
		t.Fatal("控制字符值应失败")
	}
	if _, err := surgeQuote("a\"b c"); err == nil {
		t.Fatal("需引号但含引号应失败")
	}
	if _, err := surgeKeyValue("k", "a\nb"); err == nil {
		t.Fatal("键值转义错误应失败")
	}
}

// TestSurgeTransportHelperErrors 验证 WebSocket、gRPC 和传输校验辅助函数。
func TestSurgeTransportHelperErrors(t *testing.T) {
	if _, err := surgeWS(subscription.Node{"network": "ws", "ws-opts": "bad"}); err == nil {
		t.Fatal("非对象 ws-opts 应失败")
	}
	if _, err := surgeGRPC(subscription.Node{"network": "grpc", "grpc-opts": "bad"}); err == nil {
		t.Fatal("非对象 grpc-opts 应失败")
	}
	if _, err := surgeGRPC(subscription.Node{"network": "grpc"}); err == nil {
		t.Fatal("缺失 grpc-opts 应失败")
	}
	if _, err := surgeTransport(subscription.Node{"network": "ws"}); err != nil {
		t.Fatal("默认 ws 应成功")
	}
	if err := surgeTransportPair(subscription.Node{"ws-opts": map[string]any{}}, "tcp"); err == nil {
		t.Fatal("ws-opts 配 tcp 应失败")
	}
	if err := surgeTransportPair(subscription.Node{"grpc-opts": map[string]any{}}, "tcp"); err == nil {
		t.Fatal("grpc-opts 配 tcp 应失败")
	}
	if _, err := surgeTransport(subscription.Node{"network": "quic"}); err == nil {
		t.Fatal("未知传输应失败")
	}
	if _, err := surgeWS(subscription.Node{"network": "ws", "ws-opts": map[string]any{"headers": map[string]any{"Host": 1}}}); err == nil {
		t.Fatal("非字符串 Host 应失败")
	}
}

// TestSurgeWSHeaderHelperErrors 验证 WebSocket Host 头辅助函数。
func TestSurgeWSHeaderHelperErrors(t *testing.T) {
	if _, err := surgeWS(subscription.Node{"network": "ws", "ws-opts": map[string]any{"headers": map[string]any{"Host": "a\nb"}}}); err == nil {
		t.Fatal("换行 Host 应失败")
	}
	if _, err := surgeWSHeaders(map[string]any{"X": "y"}); err == nil {
		t.Fatal("非 Host 头应失败")
	}
	if _, err := surgeWSHeaders(map[string]any{"host": "a", "Host": "b"}); err == nil {
		t.Fatal("冲突 Host 头应失败")
	}
	if _, err := surgeWSHeaders(map[string]any{"Host": "a"}); err != nil {
		t.Fatal("合法 Host 头应成功")
	}
}
