package subscription

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestWriteExtraNodesQuantumultXGolden(t *testing.T) {
	nodes := []Node{
		{"name": "QS", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-256-gcm", "password": "p,w", "udp": true, "tfo": true},
		{"name": "QT", "type": "trojan", "server": "t.example", "port": 443, "password": "P1", "tls": true, "sni": "s.example", "skip-cert-verify": true, "network": "ws", "ws-opts": map[string]any{"path": "/ws?x=1", "headers": map[string]any{"Host": "h.example"}}, "tfo": true, "udp": false, "alpn": []any{"h2", "http/1.1"}},
		{"name": "QV", "type": "vmess", "server": "v.example", "port": 443, "uuid": "U1", "cipher": "auto", "alterId": 0, "tls": true, "sni": "s.example", "network": "ws", "ws-opts": map[string]any{"path": "/v", "headers": map[string]any{"Host": "h.example"}}, "udp": true, "alpn": []any{"h2"}},
		{"name": "QL", "type": "vless", "server": "l.example", "port": 443, "uuid": "U2", "flow": "xtls-rprx-vision", "tls": true, "sni": "l.example", "network": "tcp", "reality-opts": map[string]any{"public-key": "PBK", "short-id": "SID"}, "udp": true, "alpn": []any{"h2"}},
		{"name": "QH", "type": "http", "server": "h.example", "port": 8080, "username": "u1", "password": "p,1", "tls": true, "sni": "s.example", "skip-cert-verify": false, "tfo": true},
		{"name": "QK", "type": "socks5", "server": "k.example", "port": 1080, "username": "u", "password": "p", "tls": false, "udp": true, "tfo": true},
		{"name": "QA", "type": "anytls", "server": "a.example", "port": 443, "password": "a1", "tls": true, "sni": "s.example", "alpn": []any{"h2"}, "tfo": true, "udp": true},
		{"name": "QY", "type": "hysteria2", "server": "y.example", "port": 443, "password": "h1", "tls": true, "sni": "s.example", "skip-cert-verify": true, "obfs": "salamander", "obfs-password": "sala", "down": 200},
	}
	want := strings.Join([]string{
		`shadowsocks=s.example:443,method=aes-256-gcm,password=p,w,fast-open=true,udp-relay=true,tag=QS`,
		`trojan=t.example:443,password=P1,obfs=wss,obfs-uri=/ws?x=1,obfs-host=h.example,tls-alpn=02683208687474702f312e31,tls-verification=false,tls-host=s.example,fast-open=true,udp-relay=false,tag=QT`,
		`vmess=v.example:443,method=chacha20-poly1305,password=U1,obfs=wss,obfs-uri=/v,obfs-host=h.example,tls-alpn=026832,tls-host=s.example,aead=true,udp-relay=true,tag=QV`,
		`vless=l.example:443,method=none,password=U2,obfs=over-tls,tls-alpn=026832,tls-host=l.example,vless-flow=xtls-rprx-vision,udp-relay=true,tag=QL,reality-base64-pubkey=PBK,reality-hex-shortid=SID`,
		`http=h.example:8080,username=u1,password=p,1,over-tls=true,tls-verification=true,tls-host=s.example,fast-open=true,tag=QH`,
		`socks5=k.example:1080,username=u,password=p,over-tls=false,fast-open=true,udp-relay=true,tag=QK`,
		`anytls=a.example:443,password=a1,over-tls=true,tls-alpn=026832,tls-host=s.example,fast-open=true,udp-relay=true,tag=QA`,
		`hysteria2=y.example:443,password=h1,salamander-password=sala,tls-host=s.example,tls-verification=false,download-bandwidth=200,tag=QY`,
	}, "\n") + "\n"
	var buf bytes.Buffer
	if err := WriteExtraNodes(&buf, nodes, "quantumultx"); err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if buf.String() != want {
		t.Fatalf("output mismatch\nwant:\n%s\ngot:\n%s", want, buf.String())
	}
	if strings.Contains(buf.String(), "[server_local]") {
		t.Fatal("quantumultx nodes output must not contain profile sections")
	}
}

func TestWriteExtraNodesQuantumultXRejectsUnsupported(t *testing.T) {
	cases := []Node{
		{"name": "x", "type": "tuic", "server": "c.example", "port": 443, "uuid": "u", "password": "p", "tls": true},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "tls": true, "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "s"}},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "cipher": "aes-128-gcm"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "not-a-cipher", "password": "p"},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "client-fingerprint": "chrome"},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "tls": true, "packet-encoding": "xudp"},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "tls": true, "reality-opts": map[string]any{"public-key": "pk"}},
		{"name": "x", "type": "anytls", "server": "a.example", "port": 443, "password": "p", "tls": true, "reality-opts": map[string]any{"public-key": "pk"}},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "up": 10},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "obfs": "gecko"},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "obfs": "salamander", "obfs-password": "abc"},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "obfs-password": "abcd"},
		{"name": "x,y", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "x", "type": "ss", "server": "s:example", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "abc,tag=evil"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "abc,other=1"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "line\nbreak"},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "tls": true, "network": "ws", "ws-opts": map[string]any{"path": "/a,b"}},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "tls": true, "alpn": []any{strings.Repeat("a", 256)}},
	}
	for i, node := range cases {
		if err := WriteExtraNodes(io.Discard, []Node{node}, "quantumultx"); err == nil {
			t.Fatalf("case %d accepted: %#v", i, node)
		}
	}
}
