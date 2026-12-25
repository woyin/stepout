package studio

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// studio32ExtractFunction 从脚本源码中截取指定函数定义（含函数体），用于纯函数契约测试。
func studio32ExtractFunction(t *testing.T, src, name string) string {
	t.Helper()
	needle := "function " + name + "("
	idx := strings.Index(src, needle)
	if idx < 0 {
		t.Fatalf("脚本缺少函数 %s", name)
	}
	brace := strings.Index(src[idx:], "{")
	if brace < 0 {
		t.Fatalf("函数 %s 缺少函数体", name)
	}
	begin := idx + brace
	depth := 0
	inSingle, inDouble, inBlock, inLine := false, false, false, false
	for i := begin; i < len(src); i++ {
		ch := src[i]
		if inLine {
			if ch == '\n' {
				inLine = false
			}
			continue
		}
		if inBlock {
			if ch == '*' && i+1 < len(src) && src[i+1] == '/' {
				inBlock = false
				i++
			}
			continue
		}
		if inSingle {
			if ch == '\\' {
				i++
				continue
			}
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '\\' {
				i++
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if ch == '/' && i+1 < len(src) && src[i+1] == '/' {
			inLine = true
			i++
			continue
		}
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			inBlock = true
			i++
			continue
		}
		if ch == '\'' {
			inSingle = true
			continue
		}
		if ch == '"' {
			inDouble = true
			continue
		}
		if ch == '{' {
			depth++
		}
		if ch == '}' {
			depth--
			if depth == 0 {
				return src[idx : i+1]
			}
		}
	}
	t.Fatalf("函数 %s 函数体未闭合", name)
	return ""
}

// TestStudio32QREmbedAndRoute 验证 qr.js 已通过 go:embed 接入并由精确路由提供，且 index.html 在 studio.js 前加载。
func TestStudio32QREmbedAndRoute(t *testing.T) {
	if len(qrJS) == 0 || !strings.Contains(string(qrJS), "StepoutQR") {
		t.Fatal("qr.js 未正确嵌入或缺少 StepoutQR 接口")
	}
	rec := httptest.NewRecorder()
	ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/studio/qr.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/studio/qr.js 状态码 = %d，期望 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Fatalf("/studio/qr.js Content-Type = %q", got)
	}
	if !strings.Contains(rec.Body.String(), "StepoutQR") {
		t.Fatal("/studio/qr.js 响应缺少 StepoutQR")
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("/studio/qr.js CSP 不应允许内联或动态执行: %s", csp)
	}
	head := httptest.NewRecorder()
	ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/studio/qr.js", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("/studio/qr.js HEAD 异常: 状态码=%d 长度=%d", head.Code, head.Body.Len())
	}
	page := string(indexHTML)
	qrIdx := strings.Index(page, `/studio/qr.js`)
	jsIdx := strings.Index(page, `/studio/studio.js`)
	if qrIdx < 0 || jsIdx < 0 || qrIdx > jsIdx {
		t.Fatal("index.html 应在 /studio/studio.js 之前外链 /studio/qr.js")
	}
	if strings.Contains(page, `src="http`) {
		t.Fatal("index.html 不应外链远程脚本")
	}
}

// TestStudio32AssetsSelfContainedAndNoInline 验证全部静态资源自包含、无内联脚本/样式与浏览器存储。
func TestStudio32AssetsSelfContainedAndNoInline(t *testing.T) {
	for _, body := range [][]byte{indexHTML, studioCSS, studioJS, qrJS} {
		text := string(body)
		for _, forbidden := range []string{
			"http://", "https://", "//cdn", "localStorage", "sessionStorage", "document.cookie",
		} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("静态资源包含禁止内容 %q", forbidden)
			}
		}
	}
	page := string(indexHTML)
	for _, forbidden := range []string{"onclick=", "onsubmit=", "onchange=", "style=", "javascript:"} {
		if strings.Contains(page, forbidden) {
			t.Fatalf("首页不应包含内联事件或内联样式 %q", forbidden)
		}
	}
	script := string(studioJS)
	for _, forbidden := range []string{
		"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function",
		"document.cookie", "localStorage", "sessionStorage", "X-Stepout-Space", "substore",
	} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
	if !strings.Contains(string(qrJS), "root.StepoutQR") {
		t.Fatal("qr.js 应暴露 root.StepoutQR")
	}
}

// TestStudio32ExportDialogAssets 验证统一导出弹窗、分享与令牌页客户端选择、二维码画布的 DOM 约定。
func TestStudio32ExportDialogAssets(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`id="exportDialog"`,
		`id="exportTitle"`,
		`id="exportSubtitle"`,
		`id="exportTarget"`,
		`id="exportFormat"`,
		`id="exportRuleHint"`,
		`id="exportCheckBtn"`,
		`id="exportCheckState"`,
		`id="exportCheckCode"`,
		`id="exportError"`,
		`id="exportPreviewBtn"`,
		`id="exportPreviewLoading"`,
		`id="exportPreviewError"`,
		`id="exportPreviewText"`,
		`id="exportDownloadBtn"`,
		`id="exportGrantMode"`,
		`id="exportGrantDurationField"`,
		`id="exportGrantDurationValue"`,
		`id="exportGrantDurationUnit"`,
		`id="exportGrantCountField"`,
		`id="exportGrantCount"`,
		`id="exportGrantDatetimeField"`,
		`id="exportGrantDatetime"`,
		`id="exportGrantDeviceName"`,
		`id="exportGrantAlias"`,
		`id="exportGrantGenerateBtn"`,
		`id="exportGrantNotice"`,
		`id="exportGrantResultWrap"`,
		`id="exportGrantPath"`,
		`id="exportGrantCopyBtn"`,
		`id="exportGrantToggleBtn"`,
		`id="exportGrantQrBtn"`,
		`id="exportGrantQrWrap"`,
		`id="exportGrantQrCanvas"`,
		`id="exportGrantRevokeBtn"`,
		"自动识别",
		"通用 URI 明文",
		"通用 Base64",
		"Stash",
		"节点列表",
		"完整配置",
		"签发前检查",
		"以访问设备的 UA 为准",
		"限时",
		"限次",
		"到期时间",
		"不限",
		`type="password"`,
		`id="shareTarget"`,
		`id="shareFormat"`,
		`id="shareSelectionHint"`,
		`id="tokenTarget"`,
		`id="tokenFormat"`,
		`id="tokenTargetHint"`,
		`id="tokenPathWrap"`,
		`id="tokenPathValue"`,
		`id="tokenPathCopyBtn"`,
		`id="tokenPathToggleBtn"`,
		`id="tokenPathQrBtn"`,
		`id="tokenPathQrWrap"`,
		`id="tokenPathQrCanvas"`,
		"专属订阅链接",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 32 批标记 %q", want)
		}
	}
}

// TestStudio32ExportContractFunctions 验证导出/检查/签发/下载/分享/令牌页的脚本契约与关键顺序。
func TestStudio32ExportContractFunctions(t *testing.T) {
	script := string(studioJS)
	for _, want := range []string{
		"EXPORT_EXTENSIONS", "EXPORT_PROFILE_TARGETS", "openExport", "exportURL", "runExportCheck",
		"requestCheck", "renderExportCheck", "exportRuleText", "exportLocalInvalid",
		"updateExportActionState", "loadExportPreview", "downloadExport", "safeExportFilename",
		"issueExportGrant", "renderExportGrant", "exportApplySelection", "exportGrantAuthKey",
		"syncExportGrantStale", "clearExportSensitive", "closeExportDialog", "drawQrToCanvas",
		"clearQrCanvas", "setExportGrantVisible", "renderTokenPath", "setTokenPathVisible",
		"renderSharePath", "check=1", "StepoutQR", "data.path", "grantStale",
		"yaml", "conf", "txt", "exportGrantQrCanvas", "tokenPathQrCanvas",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 32 批约定 %q", want)
		}
	}
	// 打开导出弹窗不得静默签发令牌；签发必须先做 check=1 兼容检查，再 POST /token。
	openBody := studio32ExtractFunction(t, script, "openExport")
	if strings.Contains(openBody, "'/token'") || strings.Contains(openBody, "issueExportGrant") {
		t.Fatal("openExport 不应静默签发令牌")
	}
	issueBody := studio32ExtractFunction(t, script, "issueExportGrant")
	checkIdx := strings.Index(issueBody, "requestCheck(")
	tokenIdx := strings.Index(issueBody, "request('/token'")
	if checkIdx < 0 || tokenIdx < 0 || checkIdx > tokenIdx {
		t.Fatal("issueExportGrant 应先执行 check=1 兼容检查，再调用 /token 签发")
	}
	if !strings.Contains(issueBody, "target") || !strings.Contains(issueBody, "format") || !strings.Contains(issueBody, "data.path") {
		t.Fatal("issueExportGrant 必须携带 target/format 并读取 data.path")
	}
	// 预览与下载均走管理 GET + 认证请求，不使用分享链接。
	previewBody := studio32ExtractFunction(t, script, "loadExportPreview")
	if !strings.Contains(previewBody, "requestURL(API_BASE + exportURL(") || !strings.Contains(previewBody, "text: true") {
		t.Fatal("导出预览必须使用管理 GET 导出接口")
	}
	downloadBody := studio32ExtractFunction(t, script, "downloadExport")
	if !strings.Contains(downloadBody, "requestURL(API_BASE + exportURL(") || !strings.Contains(downloadBody, "blob: true") {
		t.Fatal("导出下载必须使用管理 GET 导出接口")
	}
	if !strings.Contains(downloadBody, "safeExportFilename") || strings.Contains(downloadBody, "/share") {
		t.Fatal("导出下载应使用安全文件名且不得使用分享链接")
	}
	// 分享只追加 target/format，不接受 check。
	shareBody := studio32ExtractFunction(t, script, "renderSharePath")
	if strings.Contains(shareBody, "check") {
		t.Fatal("分享链接不得包含 check 参数")
	}
	if !strings.Contains(shareBody, "exportApplySelection(state.share.path, target, format)") {
		t.Fatal("分享链接切换客户端应只改 URL 查询参数")
	}
	if !strings.Contains(shareBody, "publicShareOrigin() + state.share.path") {
		t.Fatal("分享默认路径必须保留旧行为 publicShareOrigin() + state.share.path")
	}
	// 令牌页：提交时携带可选 target/format，结果展示 data.path。
	submitBody := studio32ExtractFunction(t, script, "submitToken")
	for _, want := range []string{"payload.target", "payload.format", "data.path", "renderTokenPath"} {
		if !strings.Contains(submitBody, want) {
			t.Fatalf("submitToken 缺少 %q", want)
		}
	}
	// 清理与异步防串资源。
	clearBody := studio32ExtractFunction(t, script, "clearTokenSensitive")
	for _, want := range []string{"tokenPathValue", "tokenPathWrap", "clearQrCanvas('tokenPathQrCanvas'", "state.maskTimers.tokenPath"} {
		if !strings.Contains(clearBody, want) {
			t.Fatalf("clearTokenSensitive 缺少 %q", want)
		}
	}
	resetBody := studio32ExtractFunction(t, script, "resetData")
	for _, want := range []string{"clearExportSensitive()", "state.issuedPath = ''"} {
		if !strings.Contains(resetBody, want) {
			t.Fatalf("resetData 缺少 %q", want)
		}
	}
	hideBody := studio32ExtractFunction(t, script, "hideGlobalSecrets")
	for _, want := range []string{"setExportGrantVisible(false)", "clearQrCanvas("} {
		if !strings.Contains(hideBody, want) {
			t.Fatalf("hideGlobalSecrets 缺少 %q", want)
		}
	}
	stackBody := studio32ExtractFunction(t, script, "createSubscriptionCard")
	if !strings.Contains(stackBody, "openExport(") {
		t.Fatal("订阅卡片应提供导出按钮")
	}
	colBody := studio32ExtractFunction(t, script, "createCollectionCard")
	if !strings.Contains(colBody, "openExport(") {
		t.Fatal("组合卡片应提供导出按钮")
	}
	// 既有分享与预览入口保持存在。
	for _, legacy := range []string{"function openPreview(", "function openShare(", "function generateShare(", "function revokeShare(", "previewTarget", "copyPreviewBtn", "sharePath"} {
		if !strings.Contains(script, legacy) {
			t.Fatalf("旧预览/分享功能缺失 %q", legacy)
		}
	}
}

// TestStudio32ExportURLAndLinkRewrite 在 goja 中执行真实脚本函数，验证入口 URL 契约与链接改写。
func TestStudio32ExportURLAndLinkRewrite(t *testing.T) {
	script := string(studioJS)
	vm := goja.New()
	urlSrc := studio32ExtractFunction(t, script, "exportURL")
	if _, err := vm.RunString(urlSrc); err != nil {
		t.Fatalf("加载 exportURL 失败: %v", err)
	}
	exportURL, ok := goja.AssertFunction(vm.Get("exportURL"))
	if !ok {
		t.Fatal("exportURL 不是函数")
	}
	cases := []struct {
		ctx    map[string]string
		target string
		format string
		check  bool
		want   string
	}{
		{map[string]string{"kind": "subscriptions", "id": "abc"}, "clash", "nodes", false, "/subscriptions/abc/export?target=clash&format=nodes"},
		{map[string]string{"kind": "subscriptions", "id": "a/b"}, "auto", "nodes", true, "/subscriptions/a%2Fb/export?target=auto&format=nodes&check=1"},
		{map[string]string{"kind": "collection", "name": "组合/一 100%"}, "surge", "profile", false, "/download/collection/%E7%BB%84%E5%90%88%2F%E4%B8%80%20100%25?target=surge&format=profile"},
		{map[string]string{"kind": "collection", "name": "x"}, "", "", false, "/download/collection/x"},
	}
	for _, tc := range cases {
		call, err := exportURL(goja.Undefined(), vm.ToValue(tc.ctx), vm.ToValue(tc.target), vm.ToValue(tc.format), vm.ToValue(tc.check))
		if err != nil {
			t.Fatalf("exportURL 调用失败: %v", err)
		}
		if got := call.String(); got != tc.want {
			t.Fatalf("exportURL(%v,%q,%q,%v) = %q，期望 %q", tc.ctx, tc.target, tc.format, tc.check, got, tc.want)
		}
	}

	rewriteSrc := studio32ExtractFunction(t, script, "exportApplySelection")
	if _, err := vm.RunString(rewriteSrc); err != nil {
		t.Fatalf("加载 exportApplySelection 失败: %v", err)
	}
	rewrite, ok := goja.AssertFunction(vm.Get("exportApplySelection"))
	if !ok {
		t.Fatal("exportApplySelection 不是函数")
	}
	rewriteCases := []struct{ input, target, format, want string }{
		{"/share/sub/a%2Fb?token=t", "surge", "profile", "/share/sub/a%2Fb?token=t&target=surge&format=profile"},
		{"/share/s/alias/tok?token=t&format=nodes", "auto", "nodes", "/share/s/alias/tok?token=t&target=auto&format=nodes"},
		{"/share/sub/x?token=t", "", "", "/share/sub/x?token=t"},
		{"https://evil.example/x", "clash", "nodes", ""},
		{"//evil.example/x", "clash", "nodes", ""},
		{"", "clash", "nodes", ""},
	}
	for _, tc := range rewriteCases {
		call, err := rewrite(goja.Undefined(), vm.ToValue(tc.input), vm.ToValue(tc.target), vm.ToValue(tc.format))
		if err != nil {
			t.Fatalf("exportApplySelection 调用失败: %v", err)
		}
		if got := call.String(); got != tc.want {
			t.Fatalf("exportApplySelection(%q,%q,%q) = %q，期望 %q", tc.input, tc.target, tc.format, got, tc.want)
		}
	}
}

// TestStudio32MobileAndQRStyles 验证导出弹窗/二维码样式与移动端零横溢约束（无内联样式依赖）。
func TestStudio32MobileAndQRStyles(t *testing.T) {
	css := string(studioCSS)
	for _, want := range []string{
		".export-check",
		".export-check.ok",
		".export-check.error",
		".export-block",
		".qr-wrap",
		".qr-canvas",
		"image-rendering: pixelated",
		"max-width: 100%",
		"flex-wrap: wrap",
		"flex: 1 1 100%",
		"overflow-wrap: anywhere",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("样式缺少第 32 批约定 %q", want)
		}
	}
	page := string(indexHTML)
	if strings.Contains(page, "onclose=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应使用内联事件或内联样式")
	}
}
