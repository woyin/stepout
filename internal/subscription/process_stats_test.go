package subscription

import (
	"reflect"
	"testing"
)

// TestProcessTrackedStatsAndSources 验证统计计数、来源序号与 Process 结果一致。
func TestProcessTrackedStatsAndSources(t *testing.T) {
	nodes := []Node{
		{"name": "US alpha", "type": "ss", "server": "a.example", "port": 443, "cipher": "aes-128-gcm", "password": "p1"},
		{"name": "US alpha", "type": "ss", "server": "a.example", "port": 443, "cipher": "aes-128-gcm", "password": "p1"},
		{"name": "DE beta", "type": "trojan", "server": "b.example", "port": 443, "password": "p2"},
		{"name": "JP drop", "type": "ss", "server": "d.example", "port": 443, "cipher": "aes-128-gcm", "password": "p4"},
	}
	sources := []int{1, 1, 2, 3}
	options := Options{Include: "US|DE", Deduplicate: true, Sort: true, Rename: []Rename{{Pattern: "^US ", Replacement: "United "}}}
	got, gotSources, stats, err := ProcessTracked(nodes, sources, options)
	if err != nil {
		t.Fatalf("ProcessTracked failed: %v", err)
	}
	want, err := Process(nodes, options)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked output differs from Process: %#v vs %#v", got, want)
	}
	if stats.Raw != 4 || stats.Filtered != 1 || stats.Duplicates != 1 || stats.Final != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if !reflect.DeepEqual(gotSources, []int{2, 1}) {
		t.Fatalf("unexpected sources: %v", gotSources)
	}
	if got[0]["name"] != "DE beta" || got[1]["name"] != "United alpha" {
		t.Fatalf("unexpected order: %v %v", got[0]["name"], got[1]["name"])
	}
}

// TestProcessTrackedEmptyAndInvalidSources 验证过滤为空报错与缺失来源记为未知。
func TestProcessTrackedEmptyAndInvalidSources(t *testing.T) {
	if _, _, _, err := ProcessTracked([]Node{{"name": "a", "type": "ss", "server": "a.example", "port": 443, "cipher": "aes-128-gcm", "password": "p"}}, []int{1}, Options{Include: "nomatch"}); err == nil {
		t.Fatal("expected error when no nodes remain")
	}
	node := Node{"name": "only", "type": "ss", "server": "a.example", "port": 443, "cipher": "aes-128-gcm", "password": "p"}
	out, sources, stats, err := ProcessTracked([]Node{node}, nil, Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || len(sources) != 1 || sources[0] != 0 || stats.Final != 1 {
		t.Fatalf("missing sources must map to 0: %v %+v", sources, stats)
	}
}

// TestRateOf 验证展示名倍率识别与未识别时返回空串。
func TestRateOf(t *testing.T) {
	if got := RateOf("US rate:2.5x"); got != "2.5x" {
		t.Fatalf("rate = %q", got)
	}
	if got := RateOf("plain node"); got != "" {
		t.Fatalf("plain rate = %q", got)
	}
}
