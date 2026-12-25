package subscription

import (
	"bytes"
	"encoding/base64"
	"io"
	"strings"
	"testing"
)

func v2rayTestNodes() []Node {
	return []Node{
		{"name": "V1", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p@ss/w=d"},
		{"name": "V2", "type": "trojan", "server": "t.example", "port": 443, "password": "tr@jan/pass", "tls": true, "sni": "sni.example"},
		{"name": "V3", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u-1", "alterId": 0, "cipher": "auto", "tls": true, "sni": "s.example", "network": "ws", "ws-opts": map[string]any{"path": "/ws", "headers": map[string]any{"Host": "h.example"}}},
		{"name": "V4", "type": "hysteria2", "server": "y.example", "port": 443, "password": "hy pass", "tls": true, "sni": "s.example", "skip-cert-verify": true},
		{"name": "V5", "type": "anytls", "server": "a.example", "port": 443, "password": "an pass", "tls": true, "sni": "s.example", "udp": true},
		{"name": "V6", "type": "vless", "server": "l.example", "port": 443, "uuid": "u-2", "tls": true, "sni": "s.example", "network": "ws", "ws-opts": map[string]any{"path": "/ws", "headers": map[string]any{"Host": "h.example"}}},
	}
}

func TestWriteExtraNodesV2RayGolden(t *testing.T) {
	nodes := v2rayTestNodes()
	vmessJSON := `{"add":"v.example","aid":"0","host":"h.example","id":"u-1","net":"ws","path":"/ws","port":"443","ps":"V3","scy":"auto","sni":"s.example","tls":"tls","type":"none","v":"2"}`
	wantLines := []string{
		"ss://YWVzLTEyOC1nY206cEBzcy93PWQ@s.example:443#V1",
		"trojan://tr%40jan%2Fpass@t.example:443?security=tls&sni=sni.example#V2",
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON)),
		"hysteria2://hy%20pass@y.example:443?insecure=1&sni=s.example#V4",
		"anytls://an%20pass@a.example:443?security=tls&sni=s.example&udp=true#V5",
		"vless://u-2@l.example:443?encryption=none&host=h.example&path=%2Fws&security=tls&sni=s.example&type=ws#V6",
	}
	want := base64.StdEncoding.EncodeToString([]byte(strings.Join(wantLines, "\n") + "\n"))
	var buf bytes.Buffer
	if err := WriteExtraNodes(&buf, nodes, "v2ray"); err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if buf.String() != want {
		decoded, _ := base64.StdEncoding.DecodeString(buf.String())
		t.Fatalf("v2ray output mismatch\nwant b64: %s\ndecoded:\n%s", want, decoded)
	}
	legacy, err := Export(nodes, "shadowrocket")
	if err != nil {
		t.Fatalf("legacy export failed: %v", err)
	}
	if !bytes.Equal(buf.Bytes(), legacy.Body) {
		t.Fatal("v2ray output must stay byte-identical to the legacy shadowrocket alias output")
	}
}

func TestWriteExtraNodesV2RayRejectsUnsupported(t *testing.T) {
	cases := []Node{
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p", "udp": true},
		{"name": "x", "type": "tuic", "server": "c.example", "port": 443, "uuid": "u", "password": "p", "tls": true},
		{"name": "x", "type": "http", "server": "h.example", "port": 8080, "tls": true, "sni": "s.example"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p", "tfo": true},
	}
	for i, node := range cases {
		if err := WriteExtraNodes(io.Discard, []Node{node}, "v2ray"); err == nil {
			t.Fatalf("case %d accepted: %#v", i, node)
		}
	}
	dup := []Node{{"name": "d", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p"}, {"name": "d", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p"}}
	if err := WriteExtraNodes(io.Discard, dup, "v2ray"); err == nil || !strings.Contains(err.Error(), "duplicate node name") {
		t.Fatalf("duplicate error = %v", err)
	}
}
