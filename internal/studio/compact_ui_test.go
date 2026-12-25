package studio

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// TestCompact40DOMContract 验证第40批紧凑卡片与客户端弹窗的 DOM 契约。
func TestCompact40DOMContract(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`id="clientDialog"`, `id="clientTitle"`, "预览/拷贝订阅",
		`id="clientOptUnsupported"`, `id="clientOptPretty"`, `id="clientOptNoFlow"`, `id="clientOptWebPreview"`,
		`id="clientModeLink"`, `id="clientModeQr"`,
		`href="/studio/icons.svg#overview"`, `href="/studio/icons.svg#brand"`,
		`href="/studio/icons.svg#close"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第40批标记 %q", want)
		}
	}
	// 默认仅「在网页中预览」勾选。
	if strings.Contains(page, `id="clientOptUnsupported" type="checkbox" checked`) ||
		strings.Contains(page, `id="clientOptPretty" type="checkbox" checked`) ||
		strings.Contains(page, `id="clientOptNoFlow" type="checkbox" checked`) {
		t.Fatal("三个参数开关默认必须关闭")
	}
	if !strings.Contains(page, `id="clientOptWebPreview" type="checkbox" checked`) {
		t.Fatal("网页预览开关默认必须开启")
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
}

// TestCompact40ScriptContract 验证第40批图标、两层卡片、克隆/配置导出与参数顺序的脚本契约。
func TestCompact40ScriptContract(t *testing.T) {
	script := string(studioJS)
	for _, want := range []string{
		"createElementNS", "/studio/icons.svg#", "'/clone'", "/config-export?",
		"buildCardFrame", "fillCardLayer1", "fillCardLayer2", "bindCardLayers",
		"clientOptionExtras", "includeUnsupportedProxy=true", "prettyYaml=true", "noFlow=true",
		"clientLinkURL", "clientWebPreviewEnabled", "downloadClientTarget",
		"setClientMode", "closeAllCardLayers", "triggerBlobDownload",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第40批约定 %q", want)
		}
	}
	// 参数固定顺序：includeUnsupportedProxy -> prettyYaml -> noFlow。
	opt := studio32ExtractFunction(t, script, "clientOptionExtras")
	i1 := strings.Index(opt, "includeUnsupportedProxy=true")
	i2 := strings.Index(opt, "prettyYaml=true")
	i3 := strings.Index(opt, "noFlow=true")
	if i1 < 0 || i2 < 0 || i3 < 0 || !(i1 < i2 && i2 < i3) {
		t.Fatalf("参数顺序必须为 includeUnsupportedProxy、prettyYaml、noFlow: %s", opt)
	}
	// 卡片两层：第一层含分享/复制/刷新等，第二层含蓝克隆/绿导出/红删除。
	sub := studio32ExtractFunction(t, script, "createSubscriptionCard")
	for _, want := range []string{"'share'", "'copy'", "'refresh'", "fillCardLayer2", "confirmDeleteResource("} {
		if !strings.Contains(sub, want) {
			t.Fatalf("订阅卡片两层操作缺少 %q", want)
		}
	}
	row := studio32ExtractFunction(t, script, "createClientRow")
	for _, want := range []string{"'client-' + client.target", "client-view-", "client-copy-", "client-qr-", "client-row-name"} {
		if !strings.Contains(row, want) {
			t.Fatalf("客户端行缺少 %q", want)
		}
	}
	if strings.Contains(row, "client-row-hint") {
		t.Fatal("客户端行不应再渲染说明副标题")
	}
	// 旧能力不得降级：高级导出/节点/历史/流量仍可从卡片进入。
	col := studio32ExtractFunction(t, script, "createCollectionCard")
	for _, want := range []string{"openExport(", "openPreview(", "openShare(", "copyGenericLink", "confirmDeleteCollection("} {
		if !strings.Contains(col, want) {
			t.Fatalf("组合卡片缺少旧能力 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "localStorage", "sessionStorage", "document.cookie", "eval("} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
}

// TestCompact40CSSContract 验证中性深灰/暖白/珊瑚红主题、紧凑高度与 912 两列布局样式。
func TestCompact40CSSContract(t *testing.T) {
	css := string(studioCSS)
	for _, want := range []string{
		"--primary: #e8635a;", "--bg: #f4f1ec;", "--bg: #151618;", "--primary: #ef7268;",
		"grid-template-columns: 184px minmax(0, 1fr);",
		"min-height: 76px;", "min-height: 40px;", ".card-act.clone", ".card-act.export", ".card-act.trash",
		"@media (max-width: 640px)", ".client-options", ".client-row-actions",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("样式缺少第40批约定 %q", want)
		}
	}
	if strings.Contains(css, "#4f46e5") || strings.Contains(css, "#090e1a") {
		t.Fatal("样式不应保留旧海军蓝主题色")
	}
}

// TestCompact40OptionOrderGoja 在 goja 中执行真实 clientOptionExtras，验证勾选组合与固定顺序。
func TestCompact40OptionOrderGoja(t *testing.T) {
	script := string(studioJS)
	vm := goja.New()
	studio35LoadFunctions(t, vm, script, "clientOptionExtras")
	preamble := `var __boxes = {}; function el(id){ return __boxes[id] || null; }`
	if _, err := vm.RunString(preamble); err != nil {
		t.Fatalf("初始化桩失败: %v", err)
	}
	var got [][]string
	expr := `(function(){
		__boxes = {};
		var a = clientOptionExtras();
		__boxes = {clientOptNoFlow:{checked:true}, clientOptPretty:{checked:true}, clientOptUnsupported:{checked:true}};
		var b = clientOptionExtras();
		__boxes = {clientOptPretty:{checked:true}};
		var c = clientOptionExtras();
		return JSON.stringify([a, b, c]);
	})()`
	value, err := vm.RunString(expr)
	if err != nil {
		t.Fatalf("执行失败: %v", err)
	}
	if err := json.Unmarshal([]byte(value.String()), &got); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	want := [][]string{
		{},
		{"includeUnsupportedProxy=true", "prettyYaml=true", "noFlow=true"},
		{"prettyYaml=true"},
	}
	for i := range want {
		if len(got[i]) != len(want[i]) {
			t.Fatalf("第 %d 组 = %v，期望 %v", i, got[i], want[i])
		}
		for j := range want[i] {
			if got[i][j] != want[i][j] {
				t.Fatalf("第 %d 组第 %d 项 = %q，期望 %q", i, j, got[i][j], want[i][j])
			}
		}
	}
}
