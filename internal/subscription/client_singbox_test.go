package subscription

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteSingBoxNodesGolden(t *testing.T) {
	nodes := []Node{
		{
			"name":     "SS 节点",
			"type":     "ss",
			"server":   "ss.example.com",
			"port":     8388,
			"cipher":   "aes-128-gcm",
			"password": "p\"<&>",
			"udp":      false,
			"tfo":      true,
		},
		{
			"name":               "VLESS Reality",
			"type":               "vless",
			"server":             "vless.example.com",
			"port":               443,
			"uuid":               "22222222-2222-4222-8222-222222222222",
			"flow":               "xtls-rprx-vision",
			"packet-encoding":    "xudp",
			"tls":                true,
			"servername":         "sni.example.com",
			"skip-cert-verify":   false,
			"alpn":               []any{"h2"},
			"client-fingerprint": "chrome",
			"reality-opts":       map[string]any{"public-key": "pbk", "short-id": "08"},
		},
	}
	want := `{
  "outbounds": [
    {
      "method": "aes-128-gcm",
      "network": "tcp",
      "password": "p\"<&>",
      "server": "ss.example.com",
      "server_port": 8388,
      "tag": "SS 节点",
      "tcp_fast_open": true,
      "type": "shadowsocks"
    },
    {
      "flow": "xtls-rprx-vision",
      "packet_encoding": "xudp",
      "server": "vless.example.com",
      "server_port": 443,
      "tag": "VLESS Reality",
      "tls": {
        "alpn": [
          "h2"
        ],
        "enabled": true,
        "insecure": false,
        "reality": {
          "enabled": true,
          "public_key": "pbk",
          "short_id": "08"
        },
        "server_name": "sni.example.com",
        "utls": {
          "enabled": true,
          "fingerprint": "chrome"
        }
      },
      "type": "vless",
      "uuid": "22222222-2222-4222-8222-222222222222"
    }
  ],
  "endpoints": []
}`
	var buf bytes.Buffer
	if err := WriteSingBoxNodes(&buf, nodes); err != nil {
		t.Fatalf("WriteSingBoxNodes returned error: %v", err)
	}
	if got := buf.String(); got != want {
		t.Fatalf("sing-box golden mismatch\nwant:\n%s\ngot:\n%s", want, got)
	}
}

type singBoxParsed struct {
	Outbounds []map[string]any `json:"outbounds"`
	Endpoints []any            `json:"endpoints"`
}

func TestWriteSingBoxNodesCoversProtocols(t *testing.T) {
	nodes := []Node{
		{"name": "vmess-ws", "type": "vmess", "server": "vm.example.com", "port": 443, "uuid": "33333333-3333-4333-8333-333333333333", "cipher": "chacha20-ietf-poly1305", "alterId": 0, "tls": true, "sni": "vm-sni.example.com", "skip-cert-verify": true, "network": "ws", "ws-opts": map[string]any{"path": "/ws", "headers": map[string]any{"Host": "vm-host.example.com"}}, "alpn": []any{"h2"}, "client-fingerprint": "firefox", "udp": false, "tfo": true},
		{"name": "vless-grpc", "type": "vless", "server": "vg.example.com", "port": 443, "uuid": "44444444-4444-4444-8444-444444444444", "packet-encoding": "packetaddr", "tls": true, "sni": "vg-sni.example.com", "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "svc"}, "client-fingerprint": "safari", "tfo": true},
		{"name": "trojan-ws", "type": "trojan", "server": "tj.example.com", "port": 443, "password": "tj-pass", "sni": "tj-sni.example.com", "skip-cert-verify": false, "network": "ws", "ws-opts": map[string]any{"path": "/tj", "headers": map[string]any{"Host": "tj-host.example.com"}}, "alpn": []any{"h2"}, "udp": false, "tfo": true},
		{"name": "http-tls", "type": "http", "server": "hp.example.com", "port": 443, "username": "user", "password": "p\"<&>", "tls": true, "servername": "hp-sni.example.com", "skip-cert-verify": true, "tfo": true},
		{"name": "socks-plain", "type": "socks5", "server": "sk.example.com", "port": 1080, "username": "u", "password": "sp", "udp": false, "tfo": true},
		{"name": "hy2-obfs", "type": "hysteria2", "server": "hy.example.com", "port": 443, "password": "hy-pass", "sni": "hy-sni.example.com", "skip-cert-verify": true, "obfs": "salamander", "obfs-password": "obfs-pass", "up": 10, "down": 20},
		{"name": "tuic-quic", "type": "tuic", "server": "tu.example.com", "port": 443, "uuid": "55555555-5555-4555-8555-555555555555", "password": "tu-pass", "sni": "tu-sni.example.com", "skip-cert-verify": false, "alpn": []any{"h3"}, "udp-relay-mode": "quic"},
		{"name": "anytls-tls", "type": "anytls", "server": "at.example.com", "port": 443, "password": "at-pass", "sni": "at-sni.example.com", "skip-cert-verify": true, "alpn": []any{"h2"}, "client-fingerprint": "ios", "udp": true, "tfo": true, "network": "tcp", "packet-encoding": "none"},
		{"name": "anytls-reality", "type": "anytls", "server": "ar.example.com", "port": 443, "password": "ar-pass", "tls": true, "servername": "ar-sni.example.com", "reality-opts": map[string]any{"public-key": "ar-pbk"}, "udp": true},
		{"name": "hy2-plain", "type": "hysteria2", "server": "hy2.example.com", "port": 443, "password": "plain-pass"},
		{"name": "tuic-native", "type": "tuic", "server": "tn.example.com", "port": 443, "uuid": "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee", "password": "tn-pass"},
		{"name": "vmess-grpc-default-tls", "type": "vmess", "server": "vmg.example.com", "port": 443, "uuid": "ffffffff-ffff-4fff-8fff-ffffffffffff", "cipher": "aes-128-ctr", "alterId": 0, "tls": true, "network": "grpc"},
		{"name": "vmess-ws-empty-header", "type": "vmess", "server": "vmw.example.com", "port": 443, "uuid": "12345678-1234-4123-8123-123456789abc", "cipher": "", "alterId": 0, "network": "ws", "ws-opts": map[string]any{"path": "", "headers": map[string]any{"Host": ""}}},
		{"name": "http-no-creds", "type": "http", "server": "hn.example.com", "port": 80},
	}
	var buf bytes.Buffer
	if err := WriteSingBoxNodes(&buf, nodes); err != nil {
		t.Fatalf("WriteSingBoxNodes returned error: %v", err)
	}
	var parsed singBoxParsed
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("independent sing-box JSON parse failed: %v", err)
	}
	if len(parsed.Outbounds) != len(nodes) {
		t.Fatalf("outbound count mismatch: want %d got %d", len(nodes), len(parsed.Outbounds))
	}
	if parsed.Endpoints == nil || len(parsed.Endpoints) != 0 {
		t.Fatalf("endpoints must be an empty array: %#v", parsed.Endpoints)
	}
	byTag := map[string]map[string]any{}
	for _, out := range parsed.Outbounds {
		tag, ok := out["tag"].(string)
		if !ok || tag == "" {
			t.Fatalf("outbound missing string tag: %+v", out)
		}
		if _, dupe := byTag[tag]; dupe {
			t.Fatalf("duplicate outbound tag %q", tag)
		}
		if _, ok := out["server"].(string); !ok {
			t.Fatalf("outbound %q missing string server", tag)
		}
		if _, ok := out["server_port"].(float64); !ok {
			t.Fatalf("outbound %q missing numeric server_port", tag)
		}
		byTag[tag] = out
	}
	vm := byTag["vmess-ws"]
	if vm["type"] != "vmess" || vm["security"] != "chacha20-poly1305" || vm["alter_id"] != float64(0) || vm["network"] != "tcp" || vm["tcp_fast_open"] != true {
		t.Fatalf("unexpected vmess outbound: %+v", vm)
	}
	vmTLS := vm["tls"].(map[string]any)
	if vmTLS["enabled"] != true || vmTLS["server_name"] != "vm-sni.example.com" || vmTLS["insecure"] != true {
		t.Fatalf("unexpected vmess tls: %+v", vmTLS)
	}
	if alpine := vmTLS["alpn"].([]any); len(alpine) != 1 || alpine[0] != "h2" {
		t.Fatalf("unexpected vmess alpn: %+v", vmTLS["alpn"])
	}
	if utls := vmTLS["utls"].(map[string]any); utls["fingerprint"] != "firefox" {
		t.Fatalf("unexpected vmess utls: %+v", utls)
	}
	vmTr := vm["transport"].(map[string]any)
	if vmTr["type"] != "ws" || vmTr["path"] != "/ws" || vmTr["headers"].(map[string]any)["Host"] != "vm-host.example.com" {
		t.Fatalf("unexpected vmess transport: %+v", vmTr)
	}
	if strings.Contains(buf.String(), "\\u003c") {
		t.Fatal("JSON must not HTML-escape < > &")
	}
	vg := byTag["vless-grpc"]
	if vg["packet_encoding"] != "packetaddr" || vg["tcp_fast_open"] != true {
		t.Fatalf("unexpected vless outbound: %+v", vg)
	}
	vgTr := vg["transport"].(map[string]any)
	if vgTr["type"] != "grpc" || vgTr["service_name"] != "svc" {
		t.Fatalf("unexpected vless grpc transport: %+v", vgTr)
	}
	tj := byTag["trojan-ws"]
	tjTLS := tj["tls"].(map[string]any)
	if tjTLS["enabled"] != true || tjTLS["insecure"] != false || tj["network"] != "tcp" {
		t.Fatalf("unexpected trojan outbound: %+v", tj)
	}
	if _, hasUTLS := tjTLS["utls"]; hasUTLS {
		t.Fatalf("trojan without fingerprint must not emit utls: %+v", tjTLS)
	}
	hp := byTag["http-tls"]
	if hp["type"] != "http" || hp["username"] != "user" || hp["password"] != "p\"<&>" || hp["tcp_fast_open"] != true {
		t.Fatalf("unexpected http outbound: %+v", hp)
	}
	hpTLS := hp["tls"].(map[string]any)
	if hpTLS["enabled"] != true || hpTLS["server_name"] != "hp-sni.example.com" || hpTLS["insecure"] != true {
		t.Fatalf("unexpected http tls: %+v", hpTLS)
	}
	sk := byTag["socks-plain"]
	if sk["type"] != "socks" || sk["version"] != "5" || sk["network"] != "tcp" || sk["tcp_fast_open"] != true || sk["username"] != "u" || sk["password"] != "sp" {
		t.Fatalf("unexpected socks outbound: %+v", sk)
	}
	if _, hasTLS := sk["tls"]; hasTLS {
		t.Fatalf("socks without tls must not emit tls: %+v", sk)
	}
	hy := byTag["hy2-obfs"]
	if hy["up_mbps"] != float64(10) || hy["down_mbps"] != float64(20) || hy["network"] != nil || hy["tcp_fast_open"] != nil {
		t.Fatalf("unexpected hysteria2 outbound: %+v", hy)
	}
	obfs := hy["obfs"].(map[string]any)
	if obfs["type"] != "salamander" || obfs["password"] != "obfs-pass" {
		t.Fatalf("unexpected hysteria2 obfs: %+v", obfs)
	}
	tu := byTag["tuic-quic"]
	if tu["type"] != "tuic" || tu["udp_relay_mode"] != "quic" || tu["network"] != nil || tu["tcp_fast_open"] != nil {
		t.Fatalf("unexpected tuic outbound: %+v", tu)
	}
	tuTLS := tu["tls"].(map[string]any)
	if tuTLS["enabled"] != true || tuTLS["insecure"] != false {
		t.Fatalf("unexpected tuic tls: %+v", tuTLS)
	}
	at := byTag["anytls-tls"]
	if at["type"] != "anytls" || at["tcp_fast_open"] != true {
		t.Fatalf("unexpected anytls outbound: %+v", at)
	}
	atTLS := at["tls"].(map[string]any)
	if atTLS["enabled"] != true || atTLS["server_name"] != "at-sni.example.com" || atTLS["insecure"] != true {
		t.Fatalf("unexpected anytls tls: %+v", atTLS)
	}
	if utls := atTLS["utls"].(map[string]any); utls["fingerprint"] != "ios" {
		t.Fatalf("unexpected anytls utls: %+v", utls)
	}
	ar := byTag["anytls-reality"]
	arTLS := ar["tls"].(map[string]any)
	arReality := arTLS["reality"].(map[string]any)
	if arReality["public_key"] != "ar-pbk" {
		t.Fatalf("unexpected anytls reality: %+v", arReality)
	}
	if utls := arTLS["utls"].(map[string]any); utls["fingerprint"] != "chrome" {
		t.Fatalf("reality without fingerprint must default to chrome: %+v", utls)
	}
	hy2Plain := byTag["hy2-plain"]
	if _, hasObfs := hy2Plain["obfs"]; hasObfs {
		t.Fatalf("plain hysteria2 must not emit obfs: %+v", hy2Plain)
	}
	if _, hasUp := hy2Plain["up_mbps"]; hasUp {
		t.Fatalf("plain hysteria2 must not emit bandwidth: %+v", hy2Plain)
	}
	if hy2Plain["tls"].(map[string]any)["server_name"] != "hy2.example.com" {
		t.Fatalf("hysteria2 without sni must default to server: %+v", hy2Plain["tls"])
	}
	tuicNative := byTag["tuic-native"]
	if _, hasMode := tuicNative["udp_relay_mode"]; hasMode {
		t.Fatalf("native TUIC mode must be omitted: %+v", tuicNative)
	}
	vmessGRPC := byTag["vmess-grpc-default-tls"]
	if vmessGRPC["security"] != "auto" {
		t.Fatalf("unknown VMess security must normalize to auto: %+v", vmessGRPC)
	}
	if vmessGRPC["tls"].(map[string]any)["server_name"] != "vmg.example.com" {
		t.Fatalf("vmess without sni must default to server: %+v", vmessGRPC["tls"])
	}
	vmessGRPCTransport := vmessGRPC["transport"].(map[string]any)
	if vmessGRPCTransport["type"] != "grpc" {
		t.Fatalf("unexpected vmess grpc transport: %+v", vmessGRPCTransport)
	}
	if _, hasName := vmessGRPCTransport["service_name"]; hasName {
		t.Fatalf("empty grpc service name must be omitted: %+v", vmessGRPCTransport)
	}
	vmessWSDefault := byTag["vmess-ws-empty-header"]
	vmessWSTransport := vmessWSDefault["transport"].(map[string]any)
	if vmessWSDefault["security"] != "auto" || vmessWSTransport["path"] != "/" || len(vmessWSTransport["headers"].(map[string]any)) != 0 {
		t.Fatalf("unexpected default ws transport: %+v / %+v", vmessWSDefault, vmessWSTransport)
	}
	httpPlain := byTag["http-no-creds"]
	if httpPlain["type"] != "http" {
		t.Fatalf("unexpected plain http outbound: %+v", httpPlain)
	}
	if _, hasTLS := httpPlain["tls"]; hasTLS {
		t.Fatalf("plain http must not emit tls: %+v", httpPlain)
	}
	if _, hasUser := httpPlain["username"]; hasUser {
		t.Fatalf("plain http without username must omit it: %+v", httpPlain)
	}
}

func TestSingBoxRendererHelperEdges(t *testing.T) {
	if _, err := singBoxOutbound(Node{"type": "wireguard", "name": "x", "server": "x", "port": 1}); err == nil || !strings.Contains(err.Error(), "unsupported protocol") {
		t.Fatalf("direct unknown protocol must fail, got %v", err)
	}
	if err := singBoxDialFields(Node{"udp": "yes"}, map[string]any{}, true); err == nil || !strings.Contains(err.Error(), "boolean") {
		t.Fatalf("non-bool udp must fail, got %v", err)
	}
	if _, err := singBoxTLSReality(Node{"reality-opts": "bad"}, map[string]any{}); err == nil {
		t.Fatal("invalid reality-opts must fail")
	}
	if _, err := singBoxTransport(Node{"network": "http"}); err == nil || !strings.Contains(err.Error(), "unsupported transport") {
		t.Fatalf("unsupported transport must fail, got %v", err)
	}
	cases := map[string]string{
		"":                       "auto",
		"chacha20-ietf-poly1305": "chacha20-poly1305",
		"chacha20-poly1305":      "chacha20-poly1305",
		"zero":                   "zero",
		"aes-128-ctr":            "auto",
	}
	for input, want := range cases {
		if got := singBoxVMessSecurity(input); got != want {
			t.Fatalf("singBoxVMessSecurity(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestWriteSingBoxNodesRejectsUnrepresentable(t *testing.T) {
	base := func(typ string, extra map[string]any) Node {
		n := Node{"name": "bad", "type": typ, "server": "bad.example.com", "port": 443, "password": "SECRET_SHOULD_NOT_LEAK"}
		for k, v := range extra {
			n[k] = v
		}
		return n
	}
	cases := []struct {
		name string
		node Node
		want string
	}{
		{"unknown protocol", Node{"name": "bad", "type": "wireguard", "server": "bad.example.com", "port": 443}, "unsupported protocol"},
		{"unknown field", base("ss", map[string]any{"cipher": "aes-128-gcm", "plugin": "v2ray-plugin"}), "unsupported field"},
		{"bad ss cipher", base("ss", map[string]any{"cipher": "chacha20-unknown"}), "cipher"},
		{"socks tls", base("socks5", map[string]any{"tls": true}), "tls"},
		{"anytls no udp", base("anytls", map[string]any{"udp": false}), "udp"},
		{"anytls packet encoding", base("anytls", map[string]any{"udp": true, "packet-encoding": "xudp"}), "packet-encoding"},
		{"hy2 bad obfs", base("hysteria2", map[string]any{"obfs": "unknown", "obfs-password": "x"}), "obfs"},
		{"hy2 orphan obfs password", base("hysteria2", map[string]any{"obfs-password": "x"}), "obfs"},
		{"hy2 bad up", base("hysteria2", map[string]any{"up": "abc"}), "up"},
		{"tuic bad relay", base("tuic", map[string]any{"uuid": "66666666-6666-4666-8666-666666666666", "udp-relay-mode": "stream"}), "udp-relay-mode"},
		{"bad fingerprint", base("trojan", map[string]any{"client-fingerprint": "unknown-browser"}), "client-fingerprint"},
		{"reality insecure", Node{"name": "bad", "type": "vless", "server": "bad.example.com", "port": 443, "uuid": "77777777-7777-4777-8777-777777777777", "tls": true, "skip-cert-verify": true, "reality-opts": map[string]any{"public-key": "pbk"}}, "skip-cert-verify"},
		{"bad flow", Node{"name": "bad", "type": "vless", "server": "bad.example.com", "port": 443, "uuid": "88888888-8888-4888-8888-888888888888", "tls": true, "flow": "xtls-rprx-direct"}, "flow"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := WriteSingBoxNodes(io.Discard, []Node{tc.node})
			if err == nil {
				t.Fatalf("expected error containing %q", tc.want)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
			if strings.Contains(err.Error(), "SECRET_SHOULD_NOT_LEAK") {
				t.Fatalf("error leaked secret: %v", err)
			}
		})
	}
	valid := base("ss", map[string]any{"cipher": "aes-128-gcm"})
	if err := WriteSingBoxNodes(nil, []Node{valid}); err == nil {
		t.Fatal("nil writer must fail")
	}
	if err := WriteSingBoxNodes(io.Discard, nil); err == nil {
		t.Fatal("empty node list must fail")
	}
	many := make([]Node, MaxNodes+1)
	for i := range many {
		many[i] = Node{"name": "n", "type": "ss", "server": "a.example.com", "port": 8388, "cipher": "aes-128-gcm", "password": "p"}
	}
	if err := WriteSingBoxNodes(io.Discard, many); err == nil {
		t.Fatal("node count over limit must fail")
	}
	dup := []Node{valid, base("ss", map[string]any{"cipher": "aes-128-gcm", "server": "other.example.com"})}
	if err := WriteSingBoxNodes(io.Discard, dup); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate names must fail, got %v", err)
	}
	wErr := errors.New("sink failed")
	if err := WriteSingBoxNodes(failWriter{err: wErr}, []Node{valid}); !errors.Is(err, wErr) {
		t.Fatalf("writer error must propagate, got %v", err)
	}
	if err := WriteSingBoxNodes(shortWriter{}, []Node{valid}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write must return ErrShortWrite, got %v", err)
	}
}

func TestWriteSingBoxNodesNonMutation(t *testing.T) {
	node := Node{
		"name":    "non-mutate",
		"type":    "VMess",
		"server":  "vm.example.com",
		"port":    "443",
		"uuid":    "99999999-9999-4999-8999-999999999999",
		"cipher":  "auto",
		"alterId": 0,
		"network": "ws",
		"tfo":     true,
		"ws-opts": map[string]any{"path": "/x", "headers": map[string]any{"Host": "h"}},
	}
	var buf bytes.Buffer
	if err := WriteSingBoxNodes(&buf, []Node{node}); err != nil {
		t.Fatalf("WriteSingBoxNodes returned error: %v", err)
	}
	if node["type"] != "VMess" || node["port"] != "443" {
		t.Fatalf("input node mutated: %+v", node)
	}
	if ws := node["ws-opts"].(map[string]any); ws["path"] != "/x" {
		t.Fatalf("nested map mutated: %+v", ws)
	}
	var parsed singBoxParsed
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("independent parse failed: %v", err)
	}
	if parsed.Outbounds[0]["type"] != "vmess" || parsed.Outbounds[0]["server_port"] != float64(443) {
		t.Fatalf("unexpected normalized outbound: %+v", parsed.Outbounds[0])
	}
}

func TestWriteSingBoxNodesOfflineSingBoxCheck(t *testing.T) {
	bin, err := exec.LookPath("sing-box")
	if err != nil {
		t.Skip("sing-box client not installed")
	}
	nodes := []Node{
		{"name": "check-ss", "type": "ss", "server": "ss.example.com", "port": 8388, "cipher": "aes-128-gcm", "password": "synthetic-ss-pass", "udp": false, "tfo": true},
		{"name": "check-vmess", "type": "vmess", "server": "vm.example.com", "port": 443, "uuid": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "cipher": "auto", "alterId": 0, "tls": true, "sni": "vm-sni.example.com", "network": "ws", "ws-opts": map[string]any{"path": "/ws", "headers": map[string]any{"Host": "vm-host.example.com"}}},
		{"name": "check-vless", "type": "vless", "server": "vl.example.com", "port": 443, "uuid": "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", "flow": "xtls-rprx-vision", "packet-encoding": "xudp", "tls": true, "servername": "vl-sni.example.com", "client-fingerprint": "chrome", "reality-opts": map[string]any{"public-key": "jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0", "short-id": "0123456789abcdef"}},
		{"name": "check-vless-grpc", "type": "vless", "server": "vg.example.com", "port": 443, "uuid": "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "tls": true, "sni": "vg-sni.example.com", "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "svc"}},
		{"name": "check-trojan", "type": "trojan", "server": "tj.example.com", "port": 443, "password": "synthetic-tj-pass", "sni": "tj-sni.example.com", "network": "ws", "ws-opts": map[string]any{"path": "/tj", "headers": map[string]any{"Host": "tj-host.example.com"}}, "alpn": []any{"h2"}},
		{"name": "check-http", "type": "http", "server": "hp.example.com", "port": 443, "username": "user", "password": "synthetic-http-pass", "tls": true, "servername": "hp-sni.example.com", "skip-cert-verify": true, "tfo": true},
		{"name": "check-socks", "type": "socks5", "server": "sk.example.com", "port": 1080, "username": "user", "password": "synthetic-socks-pass", "udp": false, "tfo": true},
		{"name": "check-hy2", "type": "hysteria2", "server": "hy.example.com", "port": 443, "password": "synthetic-hy-pass", "sni": "hy-sni.example.com", "skip-cert-verify": true, "obfs": "salamander", "obfs-password": "synthetic-obfs-pass", "up": 10, "down": 20},
		{"name": "check-tuic", "type": "tuic", "server": "tu.example.com", "port": 443, "uuid": "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "password": "synthetic-tuic-pass", "sni": "tu-sni.example.com", "alpn": []any{"h3"}, "udp-relay-mode": "quic"},
		{"name": "check-anytls", "type": "anytls", "server": "at.example.com", "port": 443, "password": "synthetic-anytls-pass", "sni": "at-sni.example.com", "alpn": []any{"h2"}, "client-fingerprint": "ios", "udp": true},
	}
	var buf bytes.Buffer
	if err := WriteSingBoxNodes(&buf, nodes); err != nil {
		t.Fatalf("WriteSingBoxNodes returned error: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(buf.Bytes(), &payload); err != nil {
		t.Fatalf("independent parse failed: %v", err)
	}
	outbounds, ok := payload["outbounds"].([]any)
	if !ok {
		t.Fatalf("outbounds missing in %s", buf.String())
	}
	config := map[string]any{
		"outbounds": append(outbounds, map[string]any{"type": "direct", "tag": "direct"}),
		"route":     map[string]any{"final": "direct"},
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		t.Fatalf("marshal check config: %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write check config: %v", err)
	}
	output, err := exec.Command(bin, "check", "-c", path).CombinedOutput()
	if err != nil {
		t.Fatalf("sing-box check failed: %v\n%s", err, output)
	}
}
