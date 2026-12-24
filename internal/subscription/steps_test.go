package subscription

import (
	"encoding/json"
	"strings"
	"testing"
)

// stepsSampleNodes 构造包含重名、重复连接与乱序名称的测试节点。
func stepsSampleNodes() []Node {
	return []Node{
		{"name": "US alpha", "type": "ss", "server": "a.example", "port": 443, "cipher": "aes-128-gcm", "password": "p1"},
		{"name": "US alpha", "type": "ss", "server": "a.example", "port": 443, "cipher": "aes-128-gcm", "password": "p1"},
		{"name": "DE beta", "type": "trojan", "server": "b.example", "port": 443, "password": "p2"},
		{"name": "JP drop", "type": "ss", "server": "d.example", "port": 443, "cipher": "aes-128-gcm", "password": "p4"},
	}
}

// TestOptionsDisabledStepsValidation 验证禁用步骤字段序列化与非法值拒绝。
func TestOptionsDisabledStepsValidation(t *testing.T) {
	b, err := json.Marshal(Options{DisabledSteps: []string{"deduplicate", "script"}})
	if err != nil || !strings.Contains(string(b), `"disabledSteps":["deduplicate","script"]`) {
		t.Fatalf("marshal disabledSteps = %s %v", b, err)
	}
	var decoded Options
	if err := json.Unmarshal([]byte(`{"disabledSteps":["filter","rename"]}`), &decoded); err != nil || len(decoded.DisabledSteps) != 2 {
		t.Fatalf("unmarshal disabledSteps = %+v %v", decoded, err)
	}
	for _, bad := range [][]string{{"unknown"}, {"filter", "filter"}, {"", "sort"}, {"filter", "rename", "deduplicate", "template", "sort", "script", "filter"}} {
		if err := (Options{DisabledSteps: bad}).Validate(); err == nil {
			t.Fatalf("expected invalid disabledSteps %v", bad)
		}
	}
	if err := (Options{DisabledSteps: StepIDs}).Validate(); err != nil {
		t.Fatalf("all valid steps rejected: %v", err)
	}
}

// TestProcessStagedDefaultMatchesProcess 验证默认阶段执行顺序、统计与旧 Process 一致。
func TestProcessStagedDefaultMatchesProcess(t *testing.T) {
	nodes := stepsSampleNodes()
	sources := []int{1, 1, 2, 2}
	opts := Options{Include: "US|DE", Deduplicate: true, Sort: true, NameTemplate: "{index}-{name}", Rename: []Rename{{Pattern: "^US ", Replacement: "United "}}}
	want, wantSources, wantStats, err := ProcessTracked(nodes, sources, opts)
	if err != nil {
		t.Fatalf("ProcessTracked failed: %v", err)
	}
	got, gotSources, stats, steps, err := ProcessStaged(nodes, sources, opts, "")
	if err != nil {
		t.Fatalf("ProcessStaged failed: %v", err)
	}
	if len(got) != len(want) || len(gotSources) != len(wantSources) || stats != wantStats {
		t.Fatalf("staged mismatch: got=%v src=%v stats=%+v want=%v src=%v stats=%+v", got, gotSources, stats, want, wantSources, wantStats)
	}
	for i := range got {
		if text(got[i]["name"]) != text(want[i]["name"]) || gotSources[i] != wantSources[i] {
			t.Fatalf("node %d mismatch: %v src=%d want %v src=%d", i, got[i], gotSources[i], want[i], wantSources[i])
		}
	}
	ids := []string{"filter", "rename", "deduplicate", "template", "sort"}
	if len(steps) != len(ids) {
		t.Fatalf("steps = %+v", steps)
	}
	for i, id := range ids {
		if steps[i].ID != id || !steps[i].Enabled {
			t.Fatalf("step %d = %+v", i, steps[i])
		}
	}
	if steps[0].Before != 4 || steps[0].After != 3 || steps[2].Before != 3 || steps[2].After != 2 || steps[4].Before != 2 || steps[4].After != 2 {
		t.Fatalf("unexpected step counts: %+v", steps)
	}
}

// TestProcessStagedDisabledStepsPreserveConfig 验证禁用步骤保留原配置并独立跳过。
func TestProcessStagedDisabledStepsPreserveConfig(t *testing.T) {
	nodes := stepsSampleNodes()
	sources := []int{1, 1, 2, 2}
	opts := Options{
		Include: "US|DE", Deduplicate: true, Sort: true,
		Rename:        []Rename{{Pattern: "^US ", Replacement: "United "}},
		NameTemplate:  "fixed",
		DisabledSteps: []string{"filter", "rename", "deduplicate", "template", "sort"},
	}
	out, outSources, stats, steps, err := ProcessStaged(nodes, sources, opts, "")
	if err != nil {
		t.Fatalf("ProcessStaged failed: %v", err)
	}
	if len(out) != 4 || stats.Filtered != 0 || stats.Duplicates != 0 || stats.Final != 4 {
		t.Fatalf("disabled steps changed output: %+v stats=%+v", out, stats)
	}
	names := []string{"US alpha", "US alpha", "DE beta", "JP drop"}
	for i, name := range names {
		if text(out[i]["name"]) != name || outSources[i] != sources[i] {
			t.Fatalf("node %d = %v src=%d want %s src=%d", i, out[i], outSources[i], name, sources[i])
		}
	}
	for _, step := range steps {
		if step.Enabled || step.Before != 4 || step.After != 4 {
			t.Fatalf("disabled step = %+v", step)
		}
	}
}

// TestProcessStagedCutoffAndSources 验证阶段截止停止后续步骤并保留来源映射。
func TestProcessStagedCutoffAndSources(t *testing.T) {
	nodes := stepsSampleNodes()
	sources := []int{1, 1, 2, 2}
	opts := Options{Include: "US|DE", Deduplicate: true, Sort: true, Rename: []Rename{{Pattern: "^US ", Replacement: "United "}}}
	out, outSources, stats, steps, err := ProcessStaged(nodes, sources, opts, "filter")
	if err != nil {
		t.Fatalf("filter stage failed: %v", err)
	}
	if len(out) != 3 || stats.Filtered != 1 || stats.Final != 3 {
		t.Fatalf("filter stage = %+v stats=%+v", out, stats)
	}
	if text(out[0]["name"]) != "US alpha" || len(outSources) != 3 || outSources[0] != 1 || outSources[2] != 2 {
		t.Fatalf("filter stage names/sources = %v %v", out, outSources)
	}
	if steps[1].After != 3 || steps[2].After != 3 || steps[4].After != 3 {
		t.Fatalf("later steps should not execute: %+v", steps)
	}
	renamed, _, _, _, err := ProcessStaged(nodes, sources, opts, "rename")
	if err != nil || text(renamed[0]["name"]) != "United alpha" {
		t.Fatalf("rename stage = %v %v", renamed, err)
	}
	if _, _, _, _, err := ProcessStaged(nodes, sources, opts, "bogus"); err == nil {
		t.Fatal("expected unsupported stage error")
	}
}
