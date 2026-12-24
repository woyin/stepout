package profile

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/subscription"
	"gopkg.in/yaml.v3"
)

const profileFixture = `proxies:
  - name: 日本 SS
    type: ss
    server: 2001:db8::1
    port: 443
    cipher: aes-128-gcm
    password: 'a:@/测试'
  - name: Trojan
    type: trojan
    server: proxy.example
    port: 443
    password: secret
    sni: tls.example
  - name: VLESS
    type: vless
    server: proxy.example
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    tls: true
    servername: tls.example
    network: ws
    ws-opts:
      path: /socket?ed=1
      headers:
        Host: cdn.example
`

// mustParseFixture 解析共享测试夹具，失败时终止当前测试。
func mustParseFixture(t *testing.T, raw string) []subscription.Node {
	t.Helper()
	nodes, err := subscription.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return nodes
}

// countingWriter 记录写入次数与内容，用于验证流式输出确实分批写入。
type countingWriter struct {
	buf    bytes.Buffer
	writes int
}

// Write 实现 io.Writer 并累计写入次数。
func (w *countingWriter) Write(p []byte) (int, error) {
	w.writes++
	return w.buf.Write(p)
}

// failAfterWriter 在累计写入达到阈值后返回错误，用于验证写入失败能及时传播。
type failAfterWriter struct {
	remaining int
	err       error
}

// Write 实现 io.Writer，超过阈值后返回预设错误。
func (w *failAfterWriter) Write(p []byte) (int, error) {
	if w.remaining <= 0 {
		return 0, w.err
	}
	n := len(p)
	if n > w.remaining {
		n = w.remaining
	}
	w.remaining -= n
	return n, nil
}

// badCountWriter 返回非法写入长度，用于验证防御性短写检查。
type badCountWriter struct{}

// Write 返回大于输入长度的非法计数。
func (badCountWriter) Write(p []byte) (int, error) {
	return len(p) + 1, nil
}

// TestWriteDelegatesOtherTargets 验证其余目标完全委托给 subscription.Export。
func TestWriteDelegatesOtherTargets(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)
	for _, target := range []string{"loon", "egern", "uri", "shadowrocket"} {
		var got bytes.Buffer
		if err := Write(&got, nodes, target, ""); err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		want, err := subscription.Export(nodes, target)
		if err != nil {
			t.Fatalf("%s export: %v", target, err)
		}
		if !bytes.Equal(got.Bytes(), want.Body) {
			t.Fatalf("%s 输出与 subscription.Export 不一致", target)
		}
	}
}

// TestWriteArgumentErrors 验证空写入器、非法节点数和未知目标会明确失败。
func TestWriteArgumentErrors(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)
	var buf bytes.Buffer
	if err := Write(nil, nodes, "clash", ""); err == nil {
		t.Fatal("nil writer 应失败")
	}
	if err := Write(&buf, nil, "clash", ""); err == nil {
		t.Fatal("空节点列表应失败")
	}
	tooMany := make([]subscription.Node, subscription.MaxNodes+1)
	if err := Write(&buf, tooMany, "clash", ""); err == nil {
		t.Fatal("超过节点上限应失败")
	}
	if err := Write(&buf, nodes, "unknown-target", ""); err == nil {
		t.Fatal("未知目标应失败")
	}
	if buf.Len() != 0 {
		t.Fatal("参数校验失败前不应写出内容")
	}
}

// TestWriteClashMatchesLegacyExport 验证空模板与 mihomo 目标兼容旧 Clash 输出。
func TestWriteClashMatchesLegacyExport(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)
	want, err := subscription.Export(nodes, "clash")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"clash", "mihomo", "  MIHOMO  ", ""} {
		var buf bytes.Buffer
		if err := Write(&buf, nodes, target, "   \n"); err != nil {
			t.Fatalf("%q: %v", target, err)
		}
		if !bytes.Equal(buf.Bytes(), want.Body) {
			t.Fatalf("%q 输出与旧 Clash 不一致:\n%s", target, buf.String())
		}
	}
}

// TestWriteClashStreamsPerNode 验证 Clash 输出按节点逐次写入而非一次性整批写入。
func TestWriteClashStreamsPerNode(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)
	out := &countingWriter{}
	if err := Write(out, nodes, "clash", ""); err != nil {
		t.Fatal(err)
	}
	if out.writes < len(nodes) {
		t.Fatalf("写入次数 %d 小于节点数 %d", out.writes, len(nodes))
	}
}

// TestWriteClashTemplate 验证 Mihomo 模板替换 proxies 并保留其余顶层段落。
func TestWriteClashTemplate(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)
	template := "mixed-port: 7890\nproxies:\n  - name: old\n    type: ss\nproxy-groups:\n  - name: Proxy\n    type: select\n    proxies:\n      - 日本 SS\nrules:\n  - MATCH,Proxy\ndns:\n  enable: true\n"
	var buf bytes.Buffer
	if err := Write(&buf, nodes, "mihomo", template); err != nil {
		t.Fatal(err)
	}
	body := buf.String()
	if strings.Contains(body, "name: old") {
		t.Fatal("模板旧 proxies 未被替换")
	}
	for _, kept := range []string{"mixed-port: 7890", "proxy-groups:", "rules:", "MATCH,Proxy", "dns:", "enable: true"} {
		if !strings.Contains(body, kept) {
			t.Fatalf("模板内容丢失: %s", kept)
		}
	}
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
		Groups  []map[string]any `yaml:"proxy-groups"`
		Rules   []string         `yaml:"rules"`
	}
	if err := yaml.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("模板输出不是合法 YAML: %v", err)
	}
	if len(doc.Proxies) != len(nodes) || len(doc.Groups) != 1 || len(doc.Rules) != 1 {
		t.Fatalf("模板输出结构错误: %#v", doc)
	}
}

// TestWriteClashTemplateAppendAndInline 验证缺少 proxies 或使用内联空列表时仍能正确替换。
func TestWriteClashTemplateAppendAndInline(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)[:1]
	cases := []struct{ name, template string }{
		{"append", "rules:\n  - MATCH,DIRECT"},
		{"inline", "mode: rule\nproxies: []\nrules:\n  - MATCH,DIRECT\n"},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		if err := Write(&buf, nodes, "clash", tc.template); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var doc struct {
			Proxies []map[string]any `yaml:"proxies"`
		}
		if err := yaml.Unmarshal(buf.Bytes(), &doc); err != nil {
			t.Fatalf("%s YAML: %v", tc.name, err)
		}
		if len(doc.Proxies) != 1 {
			t.Fatalf("%s 应保留一个节点", tc.name)
		}
	}
}

// TestWriteClashTemplateErrors 验证非法、多文档及多 proxies 模板会被拒绝。
func TestWriteClashTemplateErrors(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)[:1]
	templates := []string{
		"proxies: [",
		"- just-a-list\n",
		"proxies: []\n---\nrules: []\n",
		"proxies: []\nproxies: []\n",
		"\"proxies\": []\n",
	}
	for _, tmpl := range templates {
		var buf bytes.Buffer
		if err := Write(&buf, nodes, "clash", tmpl); err == nil {
			t.Fatalf("非法模板未被拒绝: %q", tmpl)
		}
	}
	var buf bytes.Buffer
	if err := Write(&buf, nodes, "clash", "proxies:\n  - a\n...\n"); err != nil {
		t.Fatalf("文档结束符模板应可用: %v", err)
	}
}

// TestWriteClashTemplateTailAndComments 验证 proxies 位于末尾及段落尾随注释保留。
func TestWriteClashTemplateTailAndComments(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)[:1]
	cases := []string{
		"rules:\n  - MATCH,DIRECT\nproxies:\n  - name: old\n    type: ss\n",
		"proxies:\n  - name: old\n    type: ss\n# 保留注释\nproxy-groups: []\n",
	}
	for _, tmpl := range cases {
		var buf bytes.Buffer
		if err := Write(&buf, nodes, "clash", tmpl); err != nil {
			t.Fatalf("模板处理失败: %v", err)
		}
		body := buf.String()
		if strings.Contains(body, "name: old") {
			t.Fatal("旧 proxies 内容仍残留")
		}
		if strings.Contains(tmpl, "# 保留注释") && !strings.Contains(body, "# 保留注释") {
			t.Fatal("尾随注释未保留")
		}
		var doc struct {
			Proxies []map[string]any `yaml:"proxies"`
		}
		if err := yaml.Unmarshal(buf.Bytes(), &doc); err != nil || len(doc.Proxies) != 1 {
			t.Fatalf("尾部模板输出无效: %v %#v", err, doc)
		}
	}
}

// TestWriteClashDuplicateAndWriterErrors 验证跨节点重名、节点错误及写入器错误。
func TestWriteClashDuplicateAndWriterErrors(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)
	dup := []subscription.Node{nodes[0], nodes[0]}
	var buf bytes.Buffer
	if err := Write(&buf, dup, "clash", ""); err == nil || buf.Len() != 0 {
		t.Fatal("重名应在写出前失败")
	}
	bad := subscription.Node{"name": "bad", "type": "ss", "server": "x", "port": 443}
	if err := Write(&buf, []subscription.Node{bad}, "clash", ""); err == nil {
		t.Fatal("无效节点应失败")
	}
	failing := &failAfterWriter{remaining: 12, err: errors.New("写入失败")}
	if err := Write(failing, nodes, "clash", ""); err == nil {
		t.Fatal("写入错误应向上传播")
	}
	if err := Write(badCountWriter{}, nodes, "clash", ""); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("非法写入计数应返回 ErrShortWrite: %v", err)
	}
}

// TestWriteClashTemplateSizeLimit 验证超大模板在写出前被拒绝。
func TestWriteClashTemplateSizeLimit(t *testing.T) {
	nodes := mustParseFixture(t, profileFixture)[:1]
	var buf bytes.Buffer
	tmpl := "rules: []\n" + strings.Repeat("#", maxTemplateBytes)
	if err := Write(&buf, nodes, "clash", tmpl); err == nil {
		t.Fatal("超大模板应失败")
	}
}
