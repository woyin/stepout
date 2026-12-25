package subscription

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestWriteExtraNodesSurgeMacGolden(t *testing.T) {
	nodes := []Node{
		{"name": "MS", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-256-gcm", "password": "p,w s", "udp": true, "tfo": true},
		{"name": "MT", "type": "trojan", "server": "t.example", "port": 443, "password": "P1", "tls": true, "sni": "s.example", "skip-cert-verify": true, "alpn": []any{"h2", "http/1.1"}, "client-fingerprint": "chrome", "network": "ws", "ws-opts": map[string]any{"path": "/ws", "headers": map[string]any{"Host": "h.example"}}, "udp": true, "tfo": false},
		{"name": "MV", "type": "vmess", "server": "v.example", "port": 443, "uuid": "U1", "cipher": "chacha20-poly1305", "alterId": 0, "tls": true, "sni": "s.example", "network": "ws", "ws-opts": map[string]any{"path": "/v", "headers": map[string]any{"Host": "h.example"}}, "udp": true, "tfo": true},
		{"name": "ML", "type": "vless", "server": "l.example", "port": 443, "uuid": "U2", "tls": true, "sni": "l.example", "network": "tcp", "reality-opts": map[string]any{"public-key": "PBK", "short-id": "SID"}, "alpn": []any{"h2"}, "client-fingerprint": "chrome", "udp": true, "tfo": true},
		{"name": "MG", "type": "vless", "server": "l2.example", "port": 443, "uuid": "U3", "tls": true, "sni": "s.example", "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "svc"}},
		{"name": "MH", "type": "http", "server": "h.example", "port": 8443, "username": "u1", "password": "p1", "tls": true, "sni": "s.example", "skip-cert-verify": false, "tfo": true},
		{"name": "MK", "type": "socks5", "server": "k.example", "port": 1080, "username": "u", "password": "p", "tls": true, "sni": "s.example", "udp": true, "tfo": false},
		{"name": "MY", "type": "hysteria2", "server": "y.example", "port": 443, "password": "hy1", "tls": true, "sni": "s.example", "skip-cert-verify": true, "obfs": "salamander", "obfs-password": "sala1", "down": 100},
		{"name": "MC", "type": "tuic", "server": "c.example", "port": 443, "uuid": "U4", "password": "tp1", "tls": true, "alpn": []any{"h3"}, "sni": "s.example", "skip-cert-verify": false, "udp-relay-mode": "native"},
		{"name": "MA", "type": "anytls", "server": "a.example", "port": 443, "password": "ap1", "tls": true, "sni": "s.example", "skip-cert-verify": false, "alpn": []any{"h2"}, "tfo": true, "udp": true},
	}
	want := strings.Join([]string{
		`MS=ss,s.example,443,encrypt-method=aes-256-gcm,password="p,w s",udp-relay=true,tfo=true`,
		`MT=trojan,t.example,443,password=P1,ws=true,ws-path=/ws,ws-headers=Host:h.example,tls=true,sni=s.example,skip-cert-verify=true,alpn="h2,http/1.1",client-fingerprint=chrome,udp-relay=true,tfo=false`,
		`MV=vmess,v.example,443,username=U1,encrypt-method=chacha20-ietf-poly1305,ws=true,ws-path=/v,ws-headers=Host:h.example,vmess-aead=true,tls=true,sni=s.example,udp-relay=true,tfo=true`,
		`ML=vless,l.example,443,username=U2,reality-public-key=PBK,reality-short-id=SID,sni=l.example,alpn=h2,client-fingerprint=chrome,udp-relay=true,tfo=true`,
		`MG=vless,l2.example,443,username=U3,grpc=true,grpc-service-name=svc,tls=true,sni=s.example`,
		`MH=https,h.example,8443,username=u1,password=p1,sni=s.example,skip-cert-verify=false,tfo=true`,
		`MK=socks5-tls,k.example,1080,username=u,password=p,sni=s.example,udp-relay=true,tfo=false`,
		`MY=hysteria2,y.example,443,password=hy1,salamander-password=sala1,sni=s.example,skip-cert-verify=true,download-bandwidth=100`,
		`MC=tuic-v5,c.example,443,uuid=U4,password=tp1,alpn=h3,sni=s.example,skip-cert-verify=false,udp-relay-mode=native`,
		`MA=anytls,a.example,443,password=ap1,sni=s.example,skip-cert-verify=false,alpn=h2,udp-relay=true,tfo=true`,
	}, "\n") + "\n"
	var buf bytes.Buffer
	if err := WriteExtraNodes(&buf, nodes, "surgemac"); err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if buf.String() != want {
		t.Fatalf("output mismatch\nwant:\n%s\ngot:\n%s", want, buf.String())
	}
	if strings.Contains(buf.String(), "[Proxy]") || strings.Contains(buf.String(), "[General]") {
		t.Fatal("surgemac nodes output must not contain profile sections")
	}
}

func TestWriteExtraNodesSurgeMacRejectsUnsupported(t *testing.T) {
	cases := []Node{
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "unknown-cipher", "password": "p"},
		{"name": "x", "type": "trojan", "server": "t.example", "port": 443, "password": "p", "tls": true, "network": "grpc"},
		{"name": "x", "type": "trojan", "server": "t.example", "port": 443, "password": "p", "tls": true, "reality-opts": map[string]any{"public-key": "pk"}},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "tls": true, "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "s"}},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "tls": true, "reality-opts": map[string]any{"public-key": "pk"}},
		{"name": "x", "type": "vmess", "server": "v.example", "port": 443, "uuid": "u", "cipher": "none"},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "tls": true, "packet-encoding": "xudp"},
		{"name": "x", "type": "vless", "server": "l.example", "port": 443, "uuid": "u", "network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "s"}},
		{"name": "x", "type": "anytls", "server": "a.example", "port": 443, "password": "p", "tls": true, "reality-opts": map[string]any{"public-key": "pk"}},
		{"name": "x", "type": "anytls", "server": "a.example", "port": 443, "password": "p", "tls": true, "packet-encoding": "xudp"},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "up": 10},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "obfs": "other", "obfs-password": "obfs"},
		{"name": "x", "type": "hysteria2", "server": "y.example", "port": 443, "password": "p", "tls": true, "obfs": "salamander", "obfs-password": "obfs", "down": "abc"},
		{"name": "x", "type": "tuic", "server": "c.example", "port": 443, "uuid": "u", "password": "p", "tls": true, "udp-relay-mode": "bad"},
		{"name": "x;bad", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "x", "type": "ss", "server": "s#example", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "x", "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "bad\"pass"},
	}
	for i, node := range cases {
		if err := WriteExtraNodes(io.Discard, []Node{node}, "surgemac"); err == nil {
			t.Fatalf("case %d accepted: %#v", i, node)
		}
	}
}
