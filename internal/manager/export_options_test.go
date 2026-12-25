package manager

import (
	"errors"
	"net/url"
	"testing"
)

// TestParseExportOptionsTruthiness 验证三个参数按原版真值语义解析，含官方别名与空值关闭。
func TestParseExportOptionsTruthiness(t *testing.T) {
	empty := parseExportOptions(url.Values{})
	if empty != (exportOptions{}) {
		t.Fatalf("缺省参数必须为零值: %+v", empty)
	}
	blank := parseExportOptions(url.Values{"noFlow": {""}, "prettyYaml": {""}, "includeUnsupportedProxy": {""}})
	if blank != (exportOptions{}) {
		t.Fatalf("空值参数必须关闭: %+v", blank)
	}
	// 原版使用 JavaScript 真值判断：false 同样启用。
	literalFalse := parseExportOptions(url.Values{"noFlow": {"false"}, "prettyYaml": {"false"}, "includeUnsupportedProxy": {"false"}})
	if !literalFalse.NoFlow || !literalFalse.PrettyYAML || !literalFalse.IncludeUnsupportedProxy {
		t.Fatalf("false 字面量应按原版真值启用: %+v", literalFalse)
	}
	alias := parseExportOptions(url.Values{"pretty-yaml": {"true"}})
	if !alias.PrettyYAML {
		t.Fatal("pretty-yaml 官方别名未生效")
	}
	repeated := parseExportOptions(url.Values{"noFlow": {"", "true"}})
	if !repeated.NoFlow {
		t.Fatal("重复参数含非空值时未启用")
	}
	only := parseExportOptions(url.Values{"prettyYaml": {"true"}})
	if only.NoFlow || only.IncludeUnsupportedProxy || !only.PrettyYAML {
		t.Fatalf("参数串扰: %+v", only)
	}
}

// TestExportOptionsKeySuffixAndProfileOptions 验证缓存键后缀与渲染选项映射。
func TestExportOptionsKeySuffixAndProfileOptions(t *testing.T) {
	if got := (exportOptions{}).keySuffix(); got != "" {
		t.Fatalf("零值后缀必须为空: %q", got)
	}
	all := exportOptions{IncludeUnsupportedProxy: true, PrettyYAML: true, NoFlow: true}
	if got := all.keySuffix(); got != ":opt=upn" {
		t.Fatalf("后缀顺序不稳定: %q", got)
	}
	if got := (exportOptions{NoFlow: true}).keySuffix(); got != ":opt=n" {
		t.Fatalf("单选项后缀错误: %q", got)
	}
	if got := (exportOptions{PrettyYAML: true}).keySuffix(); got != ":opt=p" {
		t.Fatalf("pretty 后缀错误: %q", got)
	}
	rec := Record{ID: "opt-key"}
	base := outputKeyMode(rec, "clash", exportFormatNodes)
	if got := outputKeyMode(rec, "clash", exportFormatNodes, exportOptions{}); got != base {
		t.Fatalf("零值选项改变了旧缓存键: %q vs %q", got, base)
	}
	if got := outputKeyMode(rec, "clash", exportFormatNodes, all); got == base {
		t.Fatal("启用选项未隔离缓存键")
	}
	if outputKeyMode(rec, "clash", exportFormatNodes, exportOptions{NoFlow: true}) == outputKeyMode(rec, "clash", exportFormatNodes, exportOptions{PrettyYAML: true}) {
		t.Fatal("不同选项共用同一缓存键")
	}
	if collectionRenderKey("g", "clash", exportFormatNodes, all) == collectionRenderKey("g", "clash", exportFormatNodes) {
		t.Fatal("组合渲染键未按选项隔离")
	}
	if collectionRenderKey("g", "clash", exportFormatNodes, exportOptions{}) != collectionRenderKey("g", "clash", exportFormatNodes) {
		t.Fatal("组合渲染键零值选项改变了旧键")
	}
	profileOpts := all.profileOptions()
	if !profileOpts.PrettyYAML || !profileOpts.IncludeUnsupportedProxy {
		t.Fatalf("渲染选项映射缺失: %+v", profileOpts)
	}
	if got := exportOptionsArgument(nil); got != (exportOptions{}) {
		t.Fatalf("省略选项必须为零值: %+v", got)
	}
	if got := exportOptionsArgument([]exportOptions{all}); got != all {
		t.Fatalf("显式选项未返回: %+v", got)
	}
}

// TestExportCheckCodesIncludeNewCategory 验证新增安全分类码与中文提示均已注册。
func TestExportCheckCodesIncludeNewCategory(t *testing.T) {
	if !exportCheckCodes["unsupported_proxy_not_includable"] {
		t.Fatal("新增分类码未登记")
	}
	if message := exportCheckMessage("unsupported_proxy_not_includable"); message == "当前导出配置不兼容" || message == "" {
		t.Fatalf("新增分类缺少固定中文提示: %q", message)
	}
	if code := classifyExportCheckError(errors.New("render check failed: unsupported_proxy_not_includable")); code != "unsupported_proxy_not_includable" {
		t.Fatalf("检查错误分类解析失败: %q", code)
	}
}
