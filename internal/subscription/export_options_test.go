package subscription

import (
	"io"
	"strconv"
	"strings"
	"testing"
)

// optionTestNodes 返回一个便携 trojan 节点与一个未实现协议节点，用于验证选项语义。
func optionTestNodes() ([]Node, []Node) {
	known := []Node{{"name": "alpha", "type": "trojan", "server": "a.example", "port": 443, "password": "secretpass", "tls": true}}
	unknown := []Node{{"name": "wg-one", "type": "wireguard", "server": "wg.example", "port": 51820}}
	return known, unknown
}

// TestExportOptionsPrettyYamlIndent 验证 prettyYaml 只改变缩进且解析语义等价。
func TestExportOptionsPrettyYamlIndent(t *testing.T) {
	known, _ := optionTestNodes()
	plain, err := Export(known, "clash")
	if err != nil || !strings.Contains(string(plain.Body), "\n    - name: alpha") {
		t.Fatalf("默认 Clash 排版变化: %v %.120q", err, plain.Body)
	}
	pretty, err := Export(known, "clash", ExportOptions{PrettyYAML: true})
	if err != nil || !strings.Contains(string(pretty.Body), "\n  - name: alpha") {
		t.Fatalf("prettyYaml 未使用 2 空格缩进: %v %.120q", err, pretty.Body)
	}
	if !strings.Contains(string(pretty.Body), "\n    server: a.example") {
		t.Fatalf("prettyYaml 子键缩进错误: %.200q", pretty.Body)
	}
	egernPlain, err := Export(known, "egern")
	if err != nil {
		t.Fatal(err)
	}
	egernPretty, err := Export(known, "egern", ExportOptions{PrettyYAML: true})
	if err != nil || strings.Contains(string(egernPretty.Body), "\n    - trojan") {
		t.Fatalf("egern prettyYaml 未生效: %v %.160q", err, egernPretty.Body)
	}
	if string(egernPlain.Body) == string(egernPretty.Body) {
		t.Fatal("egern prettyYaml 输出与默认相同")
	}
}

// TestExportOptionsUnsupportedProtocolPreservedForClash 验证 Clash 系目标原样保留未实现协议节点。
func TestExportOptionsUnsupportedProtocolPreservedForClash(t *testing.T) {
	_, unknown := optionTestNodes()
	plain, err := Export(unknown, "clash")
	if err != nil || !strings.Contains(string(plain.Body), "wireguard") {
		t.Fatalf("Clash 未保留未实现协议节点: %v %.200q", err, plain.Body)
	}
	kept, err := Export(unknown, "clash", ExportOptions{PrettyYAML: true})
	if err != nil || !strings.Contains(string(kept.Body), "\n  - name: wg-one") {
		t.Fatalf("Clash 保留节点未遵守 prettyYaml: %v %.200q", err, kept.Body)
	}
}

// TestSupportedProtocolClassifies 验证协议支持判断与目标错误分类一致。
func TestSupportedProtocolClassifies(t *testing.T) {
	for _, name := range []string{"ss", "TROJAN", "vmess", "vless", "http", "socks5", "hysteria2", "tuic", "anytls"} {
		if !SupportedProtocol(name) {
			t.Fatalf("已知协议 %q 被误判为未实现", name)
		}
	}
	for _, name := range []string{"wireguard", "snell", "ssr", "", "trojan "} {
		if SupportedProtocol(name) {
			t.Fatalf("未实现协议 %q 被误判为已知", name)
		}
	}
	_, unknown := optionTestNodes()
	if _, err := Export(unknown, "loon"); err == nil || !strings.Contains(err.Error(), "unsupported protocol") {
		t.Fatalf("loon 未拒绝未实现协议: %v", err)
	}
}

// TestExportOptionsIncludeUnsupportedProxyHints 验证显式包含只省略目标无映射的可选提示字段。
func TestExportOptionsIncludeUnsupportedProxyHints(t *testing.T) {
	node := Node{"name": "sb", "type": "vless", "server": "sb.example", "port": 443,
		"uuid": "11111111-1111-4111-8111-111111111111", "tls": true, "servername": "sb.example",
		"network": "ws", "ws-opts": map[string]any{"path": "/ws"}, "packet-encoding": "xudp"}
	var off, on strings.Builder
	if err := WriteExtraNodes(&off, []Node{node}, "surfboard"); err == nil {
		t.Fatal("默认必须严格拒绝无映射提示字段")
	}
	if err := WriteExtraNodes(&on, []Node{node}, "surfboard", ExportOptions{IncludeUnsupportedProxy: true}); err != nil {
		t.Fatalf("显式包含应成功: %v", err)
	}
	if !strings.Contains(on.String(), "sb=vless,sb.example,443") || strings.Contains(on.String(), "packet-encoding") || strings.Contains(on.String(), "xudp") {
		t.Fatalf("输出应包含节点且省略提示字段: %q", on.String())
	}
	if _, mutated := node["packet-encoding"]; !mutated {
		t.Fatal("不得修改调用方节点")
	}
	// 不可安全省略的 reality-opts 即使启用仍拒绝。
	reality := Node{"name": "sb", "type": "trojan", "server": "sb.example", "port": 443,
		"password": "secretpass", "tls": true, "network": "tcp",
		"reality-opts": map[string]any{"public-key": "pubkey"}}
	if err := WriteExtraNodes(io.Discard, []Node{reality}, "surfboard", ExportOptions{IncludeUnsupportedProxy: true}); err == nil {
		t.Fatal("不可省略字段必须拒绝")
	}
}

// TestExportOptions43SupportedFieldsPreserved 验证 includeUnsupportedProxy 开启时
// 不得删除目标原本已支持并输出的字段，且开启开关仍保持真实差异。
func TestExportOptions43SupportedFieldsPreserved(t *testing.T) {
	// Surfboard 的 trojan/anytls 本就支持并输出 tfo，开启开关必须与默认输出一致。
	for _, typ := range []string{"trojan", "anytls"} {
		for _, tfo := range []bool{true, false} {
			node := Node{"name": "sb-" + typ, "type": typ, "server": "sb.example", "port": 443,
				"password": "secretpass", "tls": true, "tfo": tfo}
			off := renderOptionNode(t, node, "surfboard", false)
			on := renderOptionNode(t, node, "surfboard", true)
			want := "tfo=" + strconv.FormatBool(tfo)
			if !strings.Contains(off, want) {
				t.Fatalf("%s 默认应输出 %s: %q", typ, want, off)
			}
			if off != on {
				t.Fatalf("%s 开启开关不得删除已支持的 tfo: off=%q on=%q", typ, off, on)
			}
		}
	}
	// Quantumult X 与 Surge Mac 的 tfo 同样为已支持字段，开启开关不得改变输出。
	for _, target := range []string{"quantumultx", "surgemac"} {
		for _, tfo := range []bool{true, false} {
			node := Node{"name": "tk-" + target, "type": "trojan", "server": "tk.example", "port": 443,
				"password": "secretpass", "tls": true, "tfo": tfo}
			off := renderOptionNode(t, node, target, false)
			on := renderOptionNode(t, node, target, true)
			if !strings.Contains(off, strconv.FormatBool(tfo)) {
				t.Fatalf("%s 默认应输出 tfo 布尔值: %q", target, off)
			}
			if off != on {
				t.Fatalf("%s 开启开关不得删除已支持字段: off=%q on=%q", target, off, on)
			}
		}
	}
	// 同一节点既有已支持字段 tfo 又有无映射字段 client-fingerprint 时，仅省略后者并保留前者。
	mixed := Node{"name": "sb-mixed", "type": "trojan", "server": "sb.example", "port": 443,
		"password": "secretpass", "tls": true, "tfo": true, "client-fingerprint": "chrome"}
	if err := WriteExtraNodes(io.Discard, []Node{mixed}, "surfboard"); err == nil {
		t.Fatal("默认必须严格拒绝无映射的 client-fingerprint")
	}
	on := renderOptionNode(t, mixed, "surfboard", true)
	if !strings.Contains(on, "tfo=true") || strings.Contains(on, "client-fingerprint") {
		t.Fatalf("应保留 tfo 并省略 client-fingerprint: %q", on)
	}
	// 真实差异：Surfboard ss 的 tfo 本就不支持，开启开关省略后成功输出，与默认拒绝形成差异。
	ss := Node{"name": "sb-ss", "type": "ss", "server": "sb.example", "port": 8388,
		"cipher": "aes-128-gcm", "password": "secretpass", "tfo": true}
	if err := WriteExtraNodes(io.Discard, []Node{ss}, "surfboard"); err == nil {
		t.Fatal("默认必须严格拒绝 Surfboard ss 的 tfo")
	}
	if on := renderOptionNode(t, ss, "surfboard", true); !strings.Contains(on, "sb-ss=ss,sb.example,8388") || strings.Contains(on, "tfo") {
		t.Fatalf("开启开关应省略无映射的 tfo 并输出节点: %q", on)
	}
}

// renderOptionNode 渲染单个节点并按开关返回输出文本，渲染失败时终止测试。
func renderOptionNode(t *testing.T, node Node, target string, include bool) string {
	t.Helper()
	var buf strings.Builder
	if err := WriteExtraNodes(&buf, []Node{node}, target, ExportOptions{IncludeUnsupportedProxy: include}); err != nil {
		t.Fatalf("%s include=%v 渲染失败: %v", target, include, err)
	}
	return buf.String()
}

// TestExportOptionsArgumentDefault 验证省略选项与零值选项输出一致。
func TestExportOptionsArgumentDefault(t *testing.T) {
	known, _ := optionTestNodes()
	a, err := Export(known, "loon")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Export(known, "loon", ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Body) != string(b.Body) || a.ContentType != b.ContentType {
		t.Fatalf("零值选项改变了默认输出: %q vs %q", a.Body, b.Body)
	}
}
