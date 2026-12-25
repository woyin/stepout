package subscription

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestWriteExtraNodesSurfboardGolden(t *testing.T) {
	nodes := []Node{
		{"name": "S1", "type": "ss", "server": "ss.example", "port": 443, "cipher": "aes-256-gcm", "password": "p,w s", "udp": true},
		{"name": "T1", "type": "trojan", "server": "t.example", "port": 8443, "password": "P@ss#1", "tls": true, "sni": "sni.example", "skip-cert-verify": true, "tfo": true, "udp": false, "network": "ws", "ws-opts": map[string]any{"path": "/ws?ed=2048", "headers": map[string]any{"Host": "cdn.example"}}},
		{"name": "V1", "type": "vmess", "server": "v.example", "port": 443, "uuid": "11111111-1111-1111-1111-111111111111", "cipher": "chacha20-ietf-poly1305", "alterId": 0, "tls": true, "sni": "sni.example", "network": "ws", "ws-opts": map[string]any{"path": "/v", "headers": map[string]any{"Host": "h.example"}}, "udp": true},
		{"name": "L1", "type": "vless", "server": "l.example", "port": 443, "uuid": "22222222-2222-2222-2222-222222222222", "tls": true, "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "svc"}, "reality-opts": map[string]any{"public-key": "PUBKEY", "short-id": "abcd"}, "sni": "l.example", "alpn": []any{"h2", "http/1.1"}, "udp": true},
		{"name": "L2", "type": "vless", "server": "l2.example", "port": 443, "uuid": "U2", "flow": "xtls-rprx-vision", "tls": true, "sni": "s.example"},
		{"name": "H1", "type": "http", "server": "h.example", "port": 8080, "username": "u 1", "password": "p,1", "tls": true, "sni": "s.example"},
		{"name": "K1", "type": "socks5", "server": "k.example", "port": 1080, "username": "u", "password": "p", "udp": true},
		{"name": "Y1", "type": "hysteria2", "server": "y.example", "port": 443, "password": "hy,pass", "tls": true, "sni": "s.example", "skip-cert-verify": true, "obfs": "salamander", "obfs-password": "ob,pw", "down": 100},
		{"name": "C1", "type": "tuic", "server": "c.example", "port": 443, "uuid": "U3", "password": "t,1", "alpn": []any{"h3"}, "sni": "s.example", "skip-cert-verify": false},
		{"name": "A1", "type": "anytls", "server": "a.example", "port": 443, "password": "a,1", "tls": true, "sni": "s.example", "tfo": true, "udp": true},
	}
	want := strings.Join([]string{
		`S1=ss,ss.example,443,encrypt-method=aes-256-gcm,password="p,w s",udp-relay=true`,
		`T1=trojan,t.example,8443,password="P@ss#1",ws=true,ws-path="/ws?ed=2048",ws-headers=Host:cdn.example,tls=true,sni=sni.example,skip-cert-verify=true,tfo=true,udp-relay=false`,
		`V1=vmess,v.example,443,username=11111111-1111-1111-1111-111111111111,encrypt-method=chacha20-ietf-poly1305,ws=true,ws-path=/v,ws-headers=Host:h.example,vmess-aead=true,tls=true,sni=sni.example,udp-relay=true`,
		`L1=vless,l.example,443,username=22222222-2222-2222-2222-222222222222,grpc=true,grpc-service-name=svc,reality-public-key=PUBKEY,reality-short-id=abcd,sni=l.example,alpn="h2,http/1.1",udp-relay=true`,
		`L2=vless,l2.example,443,username=U2,flow=xtls-rprx-vision,tls=true,sni=s.example`,
		`H1=https,h.example,8080,username="u 1",password="p,1",sni=s.example`,
		`K1=socks5,k.example,1080,username=u,password=p,udp-relay=true`,
		`Y1=hysteria2,y.example,443,password="hy,pass",salamander-password="ob,pw",sni=s.example,skip-cert-verify=true,download-bandwidth=100`,
		`C1=tuic-v5,c.example,443,uuid=U3,password="t,1",alpn=h3,sni=s.example,skip-cert-verify=false`,
		`A1=anytls,a.example,443,password="a,1",sni=s.example,tfo=true,udp-relay=true`,
	}, "\n") + "\n"
	var buf bytes.Buffer
	if err := WriteExtraNodes(&buf, nodes, "surfboard"); err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if buf.String() != want {
		t.Fatalf("output mismatch\nwant:\n%s\ngot:\n%s", want, buf.String())
	}
	if strings.Contains(buf.String(), "[Proxy]") || strings.Contains(buf.String(), "[General]") {
		t.Fatal("surfboard nodes output must not contain profile sections")
	}
}

func TestWriteExtraNodesSurfboardRejectsUnsupported(t *testing.T) {
	cases := []Node{
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p", "tfo": true},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "unknown-cipher", "password": "p"},
		{"name": "x", "type": "trojan", "server": "t.example", "port": 443, "password": "p", "tls": true, "alpn": []any{"h2"}},
		{"name": "x", "type": "trojan", "server": "t.example", "port": 443, "password": "p", "tls": true, "reality-opts": map[string]any{"public-key": "pk"}},
		{"name": "x", "type": "trojan", "server": "t.example", "port": 443, "password": "p", "tls": true, "network": "grpc"},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "tls": true, "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "s"}},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "tls": true, "client-fingerprint": "chrome"},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "tls": true, "reality-opts": map[string]any{"public-key": "pk"}},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "cipher": "none"},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "tls": true, "packet-encoding": "xudp"},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "tls": true, "client-fingerprint": "chrome"},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "tls": true, "tfo": true},
		{"name": "x", "type": "http", "server": "h.example", "port": 80, "tfo": true},
		{"name": "x", "type": "socks5", "server": "k.example", "port": 1080, "tfo": true},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "up": 10},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "obfs": "other", "obfs-password": "obfs"},
		{"name": "x", "type": "tuic", "server": "c.example", "port": 443, "uuid": "u", "password": "p", "tls": true, "udp-relay-mode": "native"},
		{"name": "x", "type": "anytls", "server": "a.example", "port": 443, "password": "p", "tls": true, "reality-opts": map[string]any{"public-key": "pk"}},
		{"name": "x", "type": "anytls", "server": "a.example", "port": 443, "password": "p", "tls": true, "alpn": []any{"h2"}},
		{"name": "x=bad", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "x", "type": "ss", "server": "s,example", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "bad\"pass"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "bad\\pass"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "line\nbreak"},
	}
	for i, node := range cases {
		if err := WriteExtraNodes(io.Discard, []Node{node}, "surfboard"); err == nil {
			t.Fatalf("case %d accepted: %#v", i, node)
		}
	}
}
