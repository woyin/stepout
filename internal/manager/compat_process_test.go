package manager

import (
	"encoding/json"
	"errors"
	"testing"
)

// TestParseSubStoreProcessMappings 验证各已支持 process 操作的字段映射结果。
func TestParseSubStoreProcessMappings(t *testing.T) {
	spec := &Spec{}
	raw := json.RawMessage(`[
		{"type":"Regex Filter","args":{"regex":["香港","台湾"],"keep":true}},
		{"type":"Regex Rename Operator","args":{"regex":[{"expr":"旧","now":"新"}]}},
		{"type":"Regex Delete Operator","args":{"regex":["删除"]}},
		{"type":"Sort Operator","args":{}},
		{"type":"Script Filter","args":{"mode":"script","content":"return nodes"}},
		{"type":"Script Operator","disabled":true}
	]`)
	if err := parseSubStoreProcess(raw, spec); err != nil {
		t.Fatal(err)
	}
	if spec.Processing.Include != "香港|台湾" || spec.Processing.Exclude != "" || !spec.Processing.Sort {
		t.Fatalf("unexpected processing: %+v", spec.Processing)
	}
	if len(spec.Processing.Rename) != 2 || spec.Processing.Rename[0].Pattern != "旧" || spec.Processing.Rename[0].Replacement != "新" || spec.Processing.Rename[1].Replacement != "" {
		t.Fatalf("unexpected rename: %+v", spec.Processing.Rename)
	}
	if spec.Script != "return nodes" {
		t.Fatalf("unexpected script: %q", spec.Script)
	}
}

// TestParseSubStoreProcessExclude 验证 keep 为 false 时映射到 Exclude。
func TestParseSubStoreProcessExclude(t *testing.T) {
	spec := &Spec{}
	if err := parseSubStoreProcess(json.RawMessage(`[{"type":"Regex Filter","args":{"regex":["广告"],"keep":false}}]`), spec); err != nil {
		t.Fatal(err)
	}
	if spec.Processing.Exclude != "广告" || spec.Processing.Include != "" {
		t.Fatalf("unexpected processing: %+v", spec.Processing)
	}
}

// TestParseSubStoreProcessUnsupported 验证脚本缺内容、链接模式和未知操作均返回不支持错误。
func TestParseSubStoreProcessUnsupported(t *testing.T) {
	cases := []string{
		`[{"type":"Script Operator"}]`,
		`[{"type":"Script Filter","args":{"mode":"link","content":"https://example.com"}}]`,
		`[{"type":"Script Operator","args":{"mode":"script","content":""}}]`,
		`[{"type":"Unknown Operator"}]`,
	}
	for _, raw := range cases {
		if err := parseSubStoreProcess(json.RawMessage(raw), &Spec{}); !errors.Is(err, errSubStoreUnsupported) {
			t.Fatalf("expected unsupported for %s, got %v", raw, err)
		}
	}
}

// TestSubStoreFlatScriptTemplateRoundTrip 验证扁平 script 与 template 字段的解析与回显。
func TestSubStoreFlatScriptTemplateRoundTrip(t *testing.T) {
	doc := subStoreDocument{
		"name":     json.RawMessage(`"demo"`),
		"source":   json.RawMessage(`"local"`),
		"content":  json.RawMessage(`"trojan://p@example.com:443#n"`),
		"script":   json.RawMessage(`"return nodes"`),
		"template": json.RawMessage(`"custom template"`),
	}
	record, err := recordFromDocument("subscriptions", doc, Record{})
	if err != nil {
		t.Fatal(err)
	}
	if record.Spec.Script != "return nodes" || record.Spec.Template != "custom template" {
		t.Fatalf("flat fields not parsed: %+v", record.Spec)
	}
	echo := documentFor(record)
	if string(echo["script"]) != `"return nodes"` || string(echo["template"]) != `"custom template"` {
		t.Fatalf("flat fields not echoed: %s %s", echo["script"], echo["template"])
	}
}
