package subscription

import (
	"strings"
	"testing"
)

func cloneTestNode(n Node) Node {
	out := Node{}
	for k, v := range n {
		out[k] = v
	}
	return out
}

func TestNameTemplateValidationAndDefault(t *testing.T) {
	valid := []string{"", "{flag} {region} {rate} {index} {name}", "{region}-{index}", "固定名称"}
	for _, template := range valid {
		if err := (Options{NameTemplate: template}).Validate(); err != nil {
			t.Fatalf("rejected valid template %q: %v", template, err)
		}
	}
	invalid := []string{"{unknown}", "{name", "name}", "{{name}}", "{region\n}", strings.Repeat("x", maxNameTemplateBytes+1)}
	for _, template := range invalid {
		if err := (Options{NameTemplate: template}).Validate(); err == nil {
			t.Fatalf("accepted invalid template %q", template)
		}
	}
	nodes, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	before := text(nodes[0]["name"])
	out, err := Process(nodes, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if text(out[0]["name"]) != before {
		t.Fatalf("default processing renamed node: %q", out[0]["name"])
	}
}

func TestNameTemplateRegionsFlagsRatesAndFallback(t *testing.T) {
	cases := []struct {
		name   string
		region string
		flag   string
		rate   string
	}{
		{"日本 1.5x", "日本", "🇯🇵", "1.5x"},
		{"US 2x", "美国", "🇺🇸", "2x"},
		{"🇭🇰 HK node 0.5倍", "香港", "🇭🇰", "0.5x"},
		{"Singapore x3", "新加坡", "🇸🇬", "3x"},
		{"Germany rate:1.25", "德国", "🇩🇪", "1.25x"},
		{"英国伦敦 2.0X", "英国", "🇬🇧", "2x"},
	}
	for _, tc := range cases {
		if got, ok := detectRegion(tc.name); !ok || got.zh != tc.region {
			t.Fatalf("region for %q = %q, want %q", tc.name, got.zh, tc.region)
		}
		if got := flagForCode(detectRegionMustCode(tc.name)); got != tc.flag {
			t.Fatalf("flag for %q = %q, want %q", tc.name, got, tc.flag)
		}
		if got := detectRate(tc.name); got != tc.rate {
			t.Fatalf("rate for %q = %q, want %q", tc.name, got, tc.rate)
		}
	}
	node := Node{"name": "日本 1.5x", "type": "trojan", "server": "proxy.example", "port": 443, "password": "secret"}
	out, err := Process([]Node{node}, Options{NameTemplate: "{flag} {region} {rate} {index} {name}"})
	if err != nil {
		t.Fatal(err)
	}
	want := "🇯🇵 日本 1.5x 01 日本 1.5x"
	if text(out[0]["name"]) != want {
		t.Fatalf("templated name = %q, want %q", out[0]["name"], want)
	}
	unknown := cloneTestNode(node)
	unknown["name"] = "Unknown Node"
	out, err = Process([]Node{unknown}, Options{NameTemplate: "{flag} {region} {index} {name}"})
	if err != nil {
		t.Fatal(err)
	}
	if text(out[0]["name"]) != "Unknown Node" {
		t.Fatalf("unknown region fallback = %q", out[0]["name"])
	}
	out, err = Process([]Node{unknown}, Options{NameTemplate: "{index}-{name}"})
	if err != nil {
		t.Fatal(err)
	}
	if text(out[0]["name"]) != "01-Unknown Node" {
		t.Fatalf("template without region should still render: %q", out[0]["name"])
	}
}

func detectRegionMustCode(name string) string {
	region, ok := detectRegion(name)
	if !ok {
		return ""
	}
	return region.code
}

func TestNameTemplateStableUniqueAndExport(t *testing.T) {
	input := `proxies:
  - {name: "日本 1.5x", type: ss, server: a.example, port: 443, cipher: aes-128-gcm, password: p1}
  - {name: "日本 2x", type: ss, server: b.example, port: 443, cipher: aes-128-gcm, password: p2}
  - {name: "US 3x", type: trojan, server: c.example, port: 443, password: p3}
`
	nodes, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{NameTemplate: "{region}", Deduplicate: true}
	first, err := Process(nodes, opts)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Process(nodes, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 3 || len(second) != 3 {
		t.Fatalf("unexpected count: %d %d", len(first), len(second))
	}
	if text(first[0]["name"]) != "日本" || text(first[1]["name"]) != "日本 2" || text(first[2]["name"]) != "美国" {
		t.Fatalf("unstable or duplicate names: %q %q %q", first[0]["name"], first[1]["name"], first[2]["name"])
	}
	for i := range first {
		if text(first[i]["name"]) != text(second[i]["name"]) {
			t.Fatal("template output is not deterministic")
		}
	}
	for _, target := range []string{"clash", "uri", "egern", "loon", "shadowrocket"} {
		if _, err := Export(first, target); err != nil {
			t.Fatalf("export %s failed: %v", target, err)
		}
	}
	uriOut, err := Export(first[:1], "uri")
	if err != nil {
		t.Fatal(err)
	}
	reparsed, err := Parse(uriOut.Body)
	if err != nil || text(reparsed[0]["name"]) != "日本" {
		t.Fatalf("URI roundtrip lost templated name: %#v %v", reparsed, err)
	}
	long, err := Process(nodes, Options{NameTemplate: strings.Repeat("x", 500) + "{name}"})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range long {
		if len(text(n["name"])) > maxNameTemplateBytes {
			t.Fatalf("name too long: %d", len(text(n["name"])))
		}
	}
}

func TestTemplateHelperBranchesAndOptions(t *testing.T) {
	if _, ok := findRegionByCode("ZZ"); ok {
		t.Fatal("unknown code matched")
	}
	if _, ok := regionFromFlag("no flag here"); ok {
		t.Fatal("plain text parsed as flag")
	}
	if _, ok := regionFromFlag("🇿🇿"); ok {
		t.Fatal("unknown flag matched")
	}
	if flagForCode("Z") != "" || flagForCode("Z1") != "" {
		t.Fatal("invalid country code produced flag")
	}
	if detectRate("plain") != "" {
		t.Fatal("unexpected rate")
	}
	if got := detectRate(strings.Repeat("9", 400) + "x"); !strings.HasSuffix(got, "x") {
		t.Fatalf("overflow rate = %q", got)
	}
	if got := truncateNameBytes("abcdef", 0); got != "" {
		t.Fatalf("zero truncate = %q", got)
	}
	if got := truncateNameBytes("abcdef", 3); got != "abc" {
		t.Fatalf("truncate = %q", got)
	}
	if got := truncateNameBytes("日本", 4); got != "日" {
		t.Fatalf("utf8 truncate = %q", got)
	}
	if got := renderNameTemplate("{rate}", "plain", 1); got != "plain" {
		t.Fatalf("empty render fallback = %q", got)
	}
	invalidOpts := []Options{
		{Rename: make([]Rename, 33)},
		{Rename: []Rename{{Pattern: "a", Replacement: strings.Repeat("x", 1025)}}},
		{Include: strings.Repeat("x", 1025)},
		{Include: "["},
	}
	for _, opts := range invalidOpts {
		if err := opts.Validate(); err == nil {
			t.Fatal("invalid options accepted")
		}
	}
	base := Node{"name": "日本 1x", "type": "ss", "server": "x", "port": 443, "cipher": "aes-128-gcm", "password": "p"}
	other := cloneTestNode(base)
	other["name"] = "US 2x"
	out, err := Process([]Node{base, other}, Options{Include: "日本", Exclude: "US", Rename: []Rename{{Pattern: "日本", Replacement: "JP"}}, NameTemplate: "{name}-{index}"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || text(out[0]["name"]) != "JP 1x-01" {
		t.Fatalf("filter/rename/template = %#v", out)
	}
	if _, err := Process([]Node{base}, Options{Include: "missing"}); err == nil {
		t.Fatal("empty result accepted")
	}
}

func TestDeduplicateFullConnectionIdentity(t *testing.T) {
	bases := []Node{
		{"name": "ss", "type": "ss", "server": "x", "port": 443, "cipher": "aes-128-gcm", "password": "p"},
		{"name": "vmess", "type": "vmess", "server": "x", "port": 443, "uuid": "id", "alterId": 0, "cipher": "auto", "tls": true, "network": "ws", "ws-opts": map[string]any{"path": "/a", "headers": map[string]any{"Host": "h"}}},
		{"name": "vless", "type": "vless", "server": "x", "port": 443, "uuid": "id", "tls": true, "servername": "s", "flow": "xtls-rprx-vision"},
		{"name": "trojan", "type": "trojan", "server": "x", "port": 443, "password": "p", "sni": "s"},
		{"name": "hy2", "type": "hysteria2", "server": "x", "port": 443, "password": "p", "obfs": "salamander", "obfs-password": "o"},
		{"name": "tuic", "type": "tuic", "server": "x", "port": 443, "uuid": "id", "password": "p", "udp-relay-mode": "native"},
		{"name": "anytls", "type": "anytls", "server": "x", "port": 443, "password": "p", "packet-encoding": "xudp"},
		{"name": "http", "type": "http", "server": "x", "port": 443, "username": "u", "password": "p", "tls": true},
		{"name": "socks5", "type": "socks5", "server": "x", "port": 443, "username": "u", "password": "p", "udp": true},
	}
	for _, base := range bases {
		t.Run(text(base["type"]), func(t *testing.T) {
			renamed := cloneTestNode(base)
			renamed["name"] = "另一个展示名"
			out, err := Process([]Node{base, renamed}, Options{Deduplicate: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != 1 {
				t.Fatalf("same connection with different display name not deduplicated: %d", len(out))
			}
			for _, field := range []string{"password", "uuid", "cipher", "servername", "sni", "network", "flow", "obfs", "obfs-password", "packet-encoding", "udp-relay-mode", "username", "tls", "udp", "tfo"} {
				if _, ok := base[field]; !ok {
					continue
				}
				changed := cloneTestNode(base)
				changed["name"] = base["name"]
				if field == "tls" || field == "udp" || field == "tfo" {
					changed[field] = !flag(base, field)
				} else {
					changed[field] = text(base[field]) + "-changed"
				}
				out, err := Process([]Node{base, changed}, Options{Deduplicate: true})
				if err != nil {
					t.Fatal(err)
				}
				if len(out) != 2 {
					t.Fatalf("field %s change was merged", field)
				}
			}
			changedOpts := cloneTestNode(base)
			changedOpts["name"] = base["name"]
			if base["type"] == "vmess" {
				changedOpts["ws-opts"] = map[string]any{"path": "/b", "headers": map[string]any{"Host": "h"}}
			} else if base["type"] == "vless" {
				changedOpts["alpn"] = []any{"h2"}
			} else {
				changedOpts["port"] = 8443
			}
			out, err = Process([]Node{base, changedOpts}, Options{Deduplicate: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != 2 {
				t.Fatal("transport/endpoint change was merged")
			}
		})
	}
}
