package studio

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// studio35LoadFunctions 把脚本中的真实函数定义加载到 goja 运行时，供纯函数与交互回归使用。
func studio35LoadFunctions(t *testing.T, vm *goja.Runtime, script string, names ...string) {
	t.Helper()
	for _, name := range names {
		src := studio32ExtractFunction(t, script, name)
		needle := "function " + name + "("
		if idx := strings.Index(script, needle); idx >= 0 && strings.HasSuffix(script[:idx], "async ") {
			src = "async " + src
		}
		if _, err := vm.RunString(src); err != nil {
			t.Fatalf("加载函数 %s 失败: %v", name, err)
		}
	}
}

// studio35EvalJSON 执行表达式并把结果按 JSON 解码到目标结构，便于断言真实脚本行为。
func studio35EvalJSON(t *testing.T, vm *goja.Runtime, expr string, out interface{}) {
	t.Helper()
	value, err := vm.RunString(expr)
	if err != nil {
		t.Fatalf("执行表达式失败: %v", err)
	}
	raw := value.String()
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		t.Fatalf("解析 JSON 失败: %v; raw=%s", err, raw)
	}
}

// TestStudio35ClientCatalogOrder 验证客户端列表固定 16 行、规范小写 target 与顺序完全符合契约。
func TestStudio35ClientCatalogOrder(t *testing.T) {
	script := string(studioJS)
	vm := goja.New()
	studio35LoadFunctions(t, vm, script, "clientCatalog")
	var clients []struct {
		Name   string `json:"name"`
		Target string `json:"target"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify(clientCatalog())", &clients)
	want := []struct{ name, target string }{
		{"通用订阅", "auto"},
		{"Stash", "stash"},
		{"Mihomo", "mihomo"},
		{"Clash", "clash"},
		{"Egern", "egern"},
		{"Surfboard", "surfboard"},
		{"Surge", "surge"},
		{"Surge Mac", "surgemac"},
		{"Loon", "loon"},
		{"Shadowrocket", "shadowrocket"},
		{"Quantumult X", "quantumultx"},
		{"sing-box", "singbox"},
		{"V2Ray", "v2ray"},
		{"URI", "uri"},
		{"Base64", "base64"},
		{"JSON", "json"},
	}
	if len(clients) != len(want) {
		t.Fatalf("客户端数量 = %d，期望 %d", len(clients), len(want))
	}
	for i, item := range want {
		if clients[i].Name != item.name || clients[i].Target != item.target {
			t.Fatalf("第 %d 行 = %+v，期望 %s/%s", i+1, clients[i], item.name, item.target)
		}
	}
}

// TestStudio35DOMAndAssetContract 验证客户端列表、个人链接与专属分享授权的新 DOM 与脚本契约。
func TestStudio35DOMAndAssetContract(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`id="clientDialog"`,
		`id="clientTitle"`,
		`id="clientSubtitle"`,
		`id="clientError"`,
		`id="clientStatus"`,
		`id="clientList"`,
		`id="clientFallbackWrap"`,
		`id="clientFallbackLink"`,
		`id="clientFallbackSelectBtn"`,
		`id="clientQrWrap"`,
		`id="clientQrCanvas"`,
		`id="clientQrLabel"`,
		`id="clientAdvancedDetails"`,
		`id="clientAdvancedBtn"`,
		`id="clientShareBtn"`,
		`id="sharePersonalWrap"`,
		`id="sharePersonalResult"`,
		`id="sharePersonalPath"`,
		`id="sharePersonalToggleBtn"`,
		`id="sharePersonalQrWrap"`,
		`id="sharePersonalQrCanvas"`,
		`id="sharePersonalCopyBtn"`,
		`id="sharePersonalQrBtn"`,
		`id="sharePersonalRevokeBtn"`,
		`id="shareNotice"`,
		`id="shareLegacyBlock"`,
		`id="exportDialog"`,
		`id="exportGrantPath"`,
		"客户端列表",
		"高级导出",
		"专属分享授权",
		"个人长期链接",
		"确认替换",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 35 批标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"/personal-links", "method: 'DELETE'", "format=nodes",
		"openClientList", "renderClientList", "bindCardMain", "copyGenericLink",
		"copyClientLink", "toggleClientQr", "viewClient", "clearClientSensitive",
		"clearClientQr", "clearShareSensitive", "revokeSharePersonal",
		"personalLinkBody", "personalLinkURL", "requestPersonalLink",
		"askConfirm", "sharePersonalQrCanvas", "clientQrCanvas",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 35 批约定 %q", want)
		}
	}
	for _, forbidden := range []string{
		"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function",
		"document.cookie", "localStorage", "sessionStorage", "X-Stepout-Space", "substore",
	} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
	// 卡片精简后仍保留全部旧能力与统一主体交互。
	frameBody := studio32ExtractFunction(t, script, "buildCardFrame")
	if !strings.Contains(frameBody, "bindCardMain") {
		t.Fatal("卡片骨架必须绑定统一主体交互 bindCardMain")
	}
	stackBody := studio32ExtractFunction(t, script, "createSubscriptionCard")
	for _, want := range []string{"buildCardFrame", "copyGenericLink", "openEditor('subscriptions'", "refreshResource('subscriptions'", "openExport(", "openPreview(", "openNodes(", "openVersions(", "openFlow(", "openShare(", "confirmDeleteResource("} {
		if !strings.Contains(stackBody, want) {
			t.Fatalf("订阅卡片缺少能力或统一交互 %q", want)
		}
	}
	colBody := studio32ExtractFunction(t, script, "createCollectionCard")
	for _, want := range []string{"buildCardFrame", "copyGenericLink", "openCollectionEditor(", "openExport(", "openPreview(", "openShare(", "confirmDeleteCollection("} {
		if !strings.Contains(colBody, want) {
			t.Fatalf("组合卡片缺少能力或统一交互 %q", want)
		}
	}
	// 打开客户端列表不得批量预检或预签发。
	openClient := studio32ExtractFunction(t, script, "openClientList")
	for _, forbidden := range []string{"request(", "personal-links", "runExportCheck", "requestCheck", "/token"} {
		if strings.Contains(openClient, forbidden) {
			t.Fatalf("openClientList 不得发起网络请求或预检: %q", forbidden)
		}
	}
	// 打开旧分享不再自动重发；替换已有分享必须显式确认。
	openShare := studio32ExtractFunction(t, script, "openShare")
	if strings.Contains(openShare, "generateShare()") || strings.Contains(openShare, "request(") {
		t.Fatal("openShare 打开时不得自动生成或替换分享")
	}
	genShare := studio32ExtractFunction(t, script, "generateShare")
	if !strings.Contains(genShare, "askConfirm(") || !strings.Contains(genShare, "share.shared") || strings.Contains(genShare, "check=1") {
		t.Fatal("generateShare 必须在已有分享替换前确认且不带 check 参数")
	}
	revokePersonal := studio32ExtractFunction(t, script, "revokeSharePersonal")
	if !strings.Contains(revokePersonal, "askConfirm(") || !strings.Contains(revokePersonal, "method: 'DELETE'") {
		t.Fatal("撤销个人链接必须先确认再 DELETE")
	}
	// 旧预览/分享/导出能力保留。
	for _, legacy := range []string{"function openPreview(", "function openShare(", "function generateShare(", "function revokeShare(", "previewTarget", "copyPreviewBtn", "sharePath", "exportGrantQrCanvas"} {
		if !strings.Contains(script, legacy) {
			t.Fatalf("旧预览/分享/导出功能缺失 %q", legacy)
		}
	}
	css := string(studioCSS)
	for _, want := range []string{".card-main", ".card-more", ".client-list", ".client-row", ".advanced-details"} {
		if !strings.Contains(css, want) {
			t.Fatalf("样式缺少第 35 批约定 %q", want)
		}
	}
}

// TestStudio35PersonalLinkPureGoja 在 goja 中执行真实函数，验证个人链接请求体与同源客户端 URL 契约。
func TestStudio35PersonalLinkPureGoja(t *testing.T) {
	script := string(studioJS)
	vm := goja.New()
	studio35LoadFunctions(t, vm, script, "personalLinkBody", "exportApplySelection", "personalLinkURL")
	var bodyCases []struct {
		Input  string
		Kind   string
		ID     string
		Name   string
		Expect string
	}
	_ = bodyCases
	var results []struct {
		OK   bool   `json:"ok"`
		Type string `json:"type"`
		Res  string `json:"resource"`
	}
	expr := `(function(){var out=[];var cases=[{kind:'subscriptions',id:'sub/一',name:'名'},{kind:'collection',name:'组合/一 100%'},{kind:'files',id:'f1',name:'文件'},{kind:'subscriptions',name:'缺 id'},null];for(var i=0;i<cases.length;i++){var b=personalLinkBody(cases[i]);out.push(b?{ok:true,type:b.type,resource:b.resource}:{ok:false,type:'',resource:''});}return JSON.stringify(out);})()`
	studio35EvalJSON(t, vm, expr, &results)
	want := []struct {
		ok   bool
		kind string
		res  string
	}{{true, "sub", "sub/一"}, {true, "col", "组合/一 100%"}, {false, "", ""}, {false, "", ""}, {false, "", ""}}
	for i, tc := range want {
		if results[i].OK != tc.ok || results[i].Type != tc.kind || results[i].Res != tc.res {
			t.Fatalf("personalLinkBody 第 %d 项 = %+v，期望 %+v", i, results[i], tc)
		}
	}
	var urls []string
	expr = `(function(){var targets=['auto','stash','mihomo','clash','egern','surfboard','surge','surgemac','loon','shadowrocket','quantumultx','singbox','v2ray','uri','base64','json'];var out=[];for(var i=0;i<targets.length;i++){out.push(personalLinkURL('/share/p/opaque123/tok_abc',targets[i]));}return JSON.stringify(out);})()`
	studio35EvalJSON(t, vm, expr, &urls)
	for i := range urls {
		if !strings.HasPrefix(urls[i], "/share/p/opaque123/tok_abc?target=") || !strings.HasSuffix(urls[i], "&format=nodes") {
			t.Fatalf("personalLinkURL 第 %d 项 = %q", i, urls[i])
		}
		if strings.Contains(urls[i], "check=") || strings.Contains(urls[i], "//") {
			t.Fatalf("personalLinkURL 不应包含 check 或协议相对路径: %q", urls[i])
		}
	}
	var invalid []string
	expr = `(function(){var out=[];var bad=['https://evil.example/share/p/a/b','//evil.example/share/p/a/b','/share/s/alias/tok','/manage/key/api','','/share/p/'];for(var i=0;i<bad.length;i++){out.push(personalLinkURL(bad[i],'stash'));}out.push(personalLinkURL('/share/p/a/b','bad target'));return JSON.stringify(out);})()`
	studio35EvalJSON(t, vm, expr, &invalid)
	for i, got := range invalid {
		if got != "" {
			t.Fatalf("personalLinkURL 非法输入第 %d 项应拒绝，得到 %q", i, got)
		}
	}
	var kept string
	expr = `(function(){return JSON.stringify(personalLinkURL('/share/p/a/b?token=keep&target=clash&format=profile','surfboard'));})()`
	studio35EvalJSON(t, vm, expr, &kept)
	if kept != "/share/p/a/b?token=keep&target=surfboard&format=nodes" {
		t.Fatalf("personalLinkURL 应保留其它查询并替换 target/format，得到 %q", kept)
	}
}

// studio35ClientPreamble 返回客户端交互 goja 测试的合成浏览器与网络桩代码。
func studio35ClientPreamble() string {
	return `
var __calls=[], __copied=[], __fallbacks=[], __errors=[], __toasts=[], __opened=0, __drawn=[], __clearedQr=[], __statuses=[], __previews=[], __closed=0, __result=undefined;
var __copyResult = true;
var window = { clearTimeout: function(){}, setTimeout: function(){ return 1; } };
var __checkResult = {status: 200, body: {ok: true, target: 'surfboard'}};
var state = { sessionEpoch: 3, personalCopySeq: 0, maskTimers: {clientQr: 0}, client: {context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, copySeq:0, qrSeq:0, viewSeq:0, qrTarget:'', qrOpen:false} };
function el(id){ return { id:id, textContent:'', hidden:false, value:'', className:'', type:'text' }; }
function ApiError(status, message){ this.name='ApiError'; this.status=status; this.message=message; }
ApiError.prototype = Object.create(Error.prototype);
function request(url, options){ __calls.push({url:url, method: options && options.method, body: options && options.body}); return Promise.resolve({path:'/share/p/opaque/token'}); }
function requestCheck(url){ __calls.push({url:url, method:'CHECK', body:null}); return Promise.resolve(__checkResult); }
function publicShareOrigin(){ return 'https://studio.example'; }
function copyText(text){ __copied.push(String(text)); return Promise.resolve(__copyResult); }
function clearClientError(){}
function showClientError(msg){ __errors.push(String(msg)); }
function showClientFallback(text){ __fallbacks.push(String(text)); }
function hideClientFallback(){ __fallbacks.push('HIDE'); }
function handleClientError(err){ __errors.push(String(err && err.message || err)); }
function showClientStatus(msg, cls){ __statuses.push({msg:String(msg), cls:String(cls || '')}); }
function clearClientStatus(){}
function clearClientSensitive(){ __closed += 100; }
function renderClientList(){ __opened += 10; }
function clearClientQr(){ __clearedQr.push('clear'); }
function scheduleClientQrClear(){}
function clearQrCanvas(canvasId, wrapId){ __clearedQr.push(canvasId + '|' + wrapId); }
function drawQrToCanvas(canvasId, wrapId, text, errorBox){ __drawn.push(String(text)); return true; }
function showDialog(id){ __opened += 1000; }
function closeDialog(id){ __closed += 1; }
function closeClientDialog(){ __closed += 1; }
function openPreview(context, target, format){ __previews.push({context:context, target:target, format:format || ''}); }
function lockSession(msg){ __errors.push('LOCK:' + String(msg)); }
function exportURL(context, target, format, check){ return '/subscriptions/' + encodeURIComponent(context.id) + '/export?target=' + encodeURIComponent(target) + '&format=' + encodeURIComponent(format) + (check ? '&check=1' : ''); }
function showToast(msg, tone){ __toasts.push(String(msg)); }
function describeError(err){ return String(err && err.message || err); }
function hideGlobalSecrets(){}
`
}

// TestStudio35ClientInteractionGoja 在 goja 中执行真实客户端交互函数，验证按需调用、无批量请求与异步隔离。
func TestStudio35ClientInteractionGoja(t *testing.T) {
	script := string(studioJS)
	vm := goja.New()
	if _, err := vm.RunString(studio35ClientPreamble()); err != nil {
		t.Fatalf("初始化客户端桩失败: %v", err)
	}
	studio35LoadFunctions(t, vm, script, "personalLinkBody", "exportApplySelection", "personalLinkURL", "requestPersonalLink", "copyClientLink", "copyGenericLink", "toggleClientQr", "clearClientQr", "viewClient", "openClientList", "clientOptionExtras", "appendQuery", "clientLinkURL", "clientWebPreviewEnabled", "resetClientOptions", "setClientMode")
	// 打开客户端列表本身不发起任何请求：直接调用 openClientList 场景另测（下面调用）。
	if _, err := vm.RunString("openClientList({kind:'subscriptions', id:'s1', name:'合成订阅'})"); err != nil {
		t.Fatalf("openClientList 调用失败: %v", err)
	}
	var openResult struct {
		Opened   int  `json:"opened"`
		Cleared  int  `json:"cleared"`
		Requests int  `json:"requests"`
		HasCtx   bool `json:"hasCtx"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({opened:__opened, cleared:__closed, requests:__calls.length, hasCtx: !!state.client && !!state.client.context})", &openResult)
	if openResult.Opened < 1000 || openResult.Requests != 0 || !openResult.HasCtx {
		t.Fatalf("openClientList 应只展示列表且不发请求: %+v", openResult)
	}
	// 复制指定客户端：只发一次 POST /personal-links，并同源追加 target/format=nodes。
	_, _ = vm.RunString("__calls=[];__copied=[];__fallbacks=[];__errors=[];__result=undefined; state.client={context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, copySeq:0, qrSeq:0, viewSeq:0, qrTarget:'', qrOpen:false}; copyClientLink({name:'Surfboard', target:'surfboard'}).then(function(v){__result=v;});")
	var copyResult struct {
		Calls  []map[string]interface{} `json:"calls"`
		Copied []string                 `json:"copied"`
		Errors []string                 `json:"errors"`
		Result interface{}              `json:"result"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({calls:__calls, copied:__copied, errors:__errors, result:__result})", &copyResult)
	if len(copyResult.Calls) != 1 || copyResult.Calls[0]["url"] != "/personal-links" || copyResult.Calls[0]["method"] != "POST" {
		t.Fatalf("复制客户端应只调用一次 personal-links POST: %+v", copyResult.Calls)
	}
	body, _ := copyResult.Calls[0]["body"].(map[string]interface{})
	if body["type"] != "sub" || body["resource"] != "s1" {
		t.Fatalf("personal-links 请求体不符合契约: %+v", body)
	}
	wantURL := "https://studio.example/share/p/opaque/token?target=surfboard&format=nodes"
	if len(copyResult.Copied) != 1 || copyResult.Copied[0] != wantURL || len(copyResult.Errors) != 0 {
		t.Fatalf("复制结果 = %+v，期望 %q", copyResult, wantURL)
	}
	// 卡片通用链接：组合按 name 传 col，客户端 URL 为 auto + nodes。
	_, _ = vm.RunString("__calls=[];__copied=[];__fallbacks=[];__errors=[];__result=undefined;__copyResult=true; copyGenericLink({kind:'collection', name:'组合 一', title:'组合 一'}).then(function(v){__result=v;});")
	studio35EvalJSON(t, vm, "JSON.stringify({calls:__calls, copied:__copied, errors:__errors, result:__result})", &copyResult)
	body, _ = copyResult.Calls[0]["body"].(map[string]interface{})
	if len(copyResult.Calls) != 1 || body["type"] != "col" || body["resource"] != "组合 一" {
		t.Fatalf("通用链接组合请求体不符合契约: %+v", copyResult.Calls)
	}
	if len(copyResult.Copied) != 1 || copyResult.Copied[0] != "https://studio.example/share/p/opaque/token?target=auto&format=nodes" {
		t.Fatalf("通用链接 URL 不符合契约: %+v", copyResult.Copied)
	}
	// Safari 剪贴板失败回退：保留可见兜底输入并提示手动复制。
	_, _ = vm.RunString("__calls=[];__copied=[];__fallbacks=[];__errors=[];__toasts=[];__result=undefined;__copyResult=false; state.client={context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, copySeq:0, qrSeq:0, viewSeq:0, qrTarget:'', qrOpen:false}; copyClientLink({name:'Stash', target:'stash'}).then(function(v){__result=v;});")
	var fallbackResult struct {
		Copied    []string `json:"copied"`
		Fallbacks []string `json:"fallbacks"`
		Result    bool     `json:"result"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({copied:__copied, fallbacks:__fallbacks, result:__result})", &fallbackResult)
	if len(fallbackResult.Copied) != 1 || len(fallbackResult.Fallbacks) != 1 || fallbackResult.Fallbacks[0] != "https://studio.example/share/p/opaque/token?target=stash&format=nodes" || fallbackResult.Result {
		t.Fatalf("剪贴板失败应保留手动兜底链接: %+v", fallbackResult)
	}
	// 异步失效：请求期间切换会话/退出后旧响应不得再复制或弹兜底。
	_, _ = vm.RunString("__calls=[];__copied=[];__fallbacks=[];__errors=[];__result=undefined;__copyResult=true; state.client={context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, copySeq:0, qrSeq:0, viewSeq:0, qrTarget:'', qrOpen:false}; state.sessionEpoch=9; var __oldRequest=request; request=function(){ __calls.push({url:'/personal-links'}); state.sessionEpoch=10; return Promise.resolve({path:'/share/p/opaque/token'}); }; copyClientLink({name:'Stash', target:'stash'}).then(function(v){__result=v;});")
	var staleResult struct {
		Copied []string `json:"copied"`
		Result bool     `json:"result"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({copied:__copied, result:__result})", &staleResult)
	if len(staleResult.Copied) != 0 || staleResult.Result {
		t.Fatalf("会话切换后旧响应不应继续复制: %+v", staleResult)
	}
	// 二维码：点击时获取个人链接并在本地绘制，再次点击只清理不重复请求。
	_, _ = vm.RunString("__calls=[];__drawn=[];__clearedQr=[];__errors=[]; state.sessionEpoch=11; state.client={context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, copySeq:0, qrSeq:0, viewSeq:0, qrTarget:'', qrOpen:false}; request=function(url, options){__calls.push({url:url, method:options&&options.method}); return Promise.resolve({path:'/share/p/opaque/token'});}; toggleClientQr({name:'sing-box', target:'singbox'});")
	var qrResult struct {
		Calls  []map[string]interface{} `json:"calls"`
		Drawn  []string                 `json:"drawn"`
		QrOpen bool                     `json:"qrOpen"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({calls:__calls, drawn:__drawn, qrOpen: !!state.client.qrOpen})", &qrResult)
	if len(qrResult.Calls) != 1 || len(qrResult.Drawn) != 1 || qrResult.Drawn[0] != "https://studio.example/share/p/opaque/token?target=singbox&format=nodes" || !qrResult.QrOpen {
		t.Fatalf("二维码应按需请求并本地绘制: %+v", qrResult)
	}
	_, _ = vm.RunString("__calls=[];__clearedQr=[]; toggleClientQr({name:'sing-box', target:'singbox'});")
	var qrOff struct {
		Calls   int      `json:"calls"`
		Cleared []string `json:"cleared"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({calls:__calls.length, cleared:__clearedQr})", &qrOff)
	if qrOff.Calls != 0 || len(qrOff.Cleared) == 0 {
		t.Fatalf("再次点击二维码应只清理不再请求: %+v", qrOff)
	}
	// 查看行：只对当前行执行一次 check=1，成功后关闭列表并打开对应 preview。
	_, _ = vm.RunString("__calls=[];__statuses=[];__previews=[];__closed=0;__errors=[]; state.sessionEpoch=12; state.client={context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, copySeq:0, qrSeq:0, viewSeq:0, qrTarget:'', qrOpen:false}; __checkResult={status:200, body:{ok:true, target:'surfboard'}}; viewClient({name:'Surfboard', target:'surfboard'});")
	var viewOK struct {
		Calls    []map[string]interface{} `json:"calls"`
		Previews []map[string]interface{} `json:"previews"`
		Closed   int                      `json:"closed"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({calls:__calls, previews:__previews, closed:__closed})", &viewOK)
	if len(viewOK.Calls) != 1 || viewOK.Calls[0]["url"] != "/subscriptions/s1/export?target=surfboard&format=nodes&check=1" {
		t.Fatalf("查看应只执行当前行一次 check: %+v", viewOK.Calls)
	}
	if len(viewOK.Previews) != 1 || viewOK.Previews[0]["target"] != "surfboard" || viewOK.Previews[0]["format"] != "nodes" {
		t.Fatalf("兼容后应打开对应客户端预览: %+v", viewOK.Previews)
	}
	_, _ = vm.RunString("__calls=[];__statuses=[];__previews=[];__closed=0; state.client={context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, copySeq:0, qrSeq:0, viewSeq:0, qrTarget:'', qrOpen:false}; __checkResult={status:422, body:{ok:false, code:'field_or_protocol_unsupported', message:'不兼容中文原因'}}; viewClient({name:'Surfboard', target:'surfboard'});")
	var viewErr struct {
		Statuses []map[string]interface{} `json:"statuses"`
		Previews []interface{}            `json:"previews"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({statuses:__statuses, previews:__previews})", &viewErr)
	if len(viewErr.Statuses) == 0 || viewErr.Statuses[len(viewErr.Statuses)-1]["cls"] != "error" || len(viewErr.Previews) != 0 {
		t.Fatalf("不兼容查看应展示安全错误且不打开预览: %+v", viewErr)
	}
}

// TestStudio35ShareInteractionGoja 在 goja 中验证 openShare 不重发、已有分享确认替换与个人链接撤销确认。
func TestStudio35ShareInteractionGoja(t *testing.T) {
	script := string(studioJS)
	vm := goja.New()
	preamble := `
var __shown=[], __confirm=[], __confirmOk=false, __calls=[], __order=[], __toasts=[], __cleared=0, __personalCleared=0;
var state = { sessionEpoch: 5, maskTimers: {}, share: null };
function el(id){ return { id:id, textContent:'', hidden:false, value:'', type:'text' }; }
function clearShareSensitive(){ __cleared += 1; state.share = null; }
function syncShareSelection(){}
function updateShareDialogState(){ __order.push('update'); }
function showDialog(id){ __shown.push(id); }
function closeDialog(id){}
function renderSharePath(){ __order.push('render'); }
function loadBackendMeta(){ return Promise.resolve(); }
function loadView(v){ __order.push('loadView'); }
function showToast(msg, tone){ __toasts.push(String(msg)); }
function handleError(err, box){ __toasts.push('ERR:' + String(err && err.message || err)); }
function describeError(err){ return String(err && err.message || err); }
function askConfirm(msg, label){ __confirm.push(String(msg)); __order.push('confirm'); return Promise.resolve(__confirmOk); }
function request(url, options){ __calls.push({url:url, method: options && options.method, body: options && options.body}); __order.push('request'); return Promise.resolve({path:'/share/sub/s1/token-direct'}); }
function hasOwn(){ return false; }
function requestPersonalLinkStub(){}
function clearSharePersonalResult(){ __personalCleared += 1; }
`
	if _, err := vm.RunString(preamble); err != nil {
		t.Fatalf("初始化分享桩失败: %v", err)
	}
	// openShare 只展示弹窗，不自动生成分享或发起请求。
	if _, err := vm.RunString("var __gen=0; function generateShare(){ __gen += 1; }"); err != nil {
		t.Fatal(err)
	}
	studio35LoadFunctions(t, vm, script, "openShare")
	if _, err := vm.RunString("openShare({kind:'subscriptions', id:'s1', name:'合成订阅', shared:true});"); err != nil {
		t.Fatalf("openShare 调用失败: %v", err)
	}
	var openOut struct {
		Gen     int      `json:"gen"`
		Calls   int      `json:"calls"`
		Shown   []string `json:"shown"`
		Shared  bool     `json:"shared"`
		Cleared int      `json:"cleared"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({gen:__gen, calls:__calls.length, shown:__shown, shared: !!(state.share && state.share.shared), cleared:__cleared})", &openOut)
	if openOut.Gen != 0 || openOut.Calls != 0 || len(openOut.Shown) != 1 || openOut.Shown[0] != "shareDialog" || !openOut.Shared {
		t.Fatalf("openShare 不得自动重发或并发请求: %+v", openOut)
	}
	// generateShare：已有分享需确认，取消不发请求，确认后只 POST 一次。
	studio35LoadFunctions(t, vm, script, "generateShare")
	_, _ = vm.RunString("__order=[];__calls=[];__confirm=[];__confirmOk=false; state.share={context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, path:'', shared:true, personalPath:'', busy:false}; generateShare();")
	var cancelOut struct {
		Order []string                 `json:"order"`
		Calls []map[string]interface{} `json:"calls"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({order:__order, calls:__calls})", &cancelOut)
	if len(cancelOut.Calls) != 0 || len(cancelOut.Order) == 0 || cancelOut.Order[0] != "confirm" {
		t.Fatalf("取消替换不得发起请求且必须先确认: %+v", cancelOut)
	}
	_, _ = vm.RunString("__order=[];__calls=[];__confirm=[];__confirmOk=true; state.share={context:{kind:'subscriptions', id:'s1', name:'合成订阅'}, path:'', shared:true, personalPath:'', busy:false}; generateShare();")
	var replaceOut struct {
		Order  []string                 `json:"order"`
		Calls  []map[string]interface{} `json:"calls"`
		Shared bool                     `json:"shared"`
		Path   string                   `json:"path"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({order:__order, calls:__calls, shared: !!(state.share && state.share.shared), path: (state.share && state.share.path) || ''})", &replaceOut)
	if len(replaceOut.Calls) != 1 || replaceOut.Calls[0]["url"] != "/subscriptions/s1/share" || replaceOut.Calls[0]["method"] != "POST" || replaceOut.Order[0] != "confirm" || !replaceOut.Shared || replaceOut.Path != "/share/sub/s1/token-direct" {
		t.Fatalf("确认后替换分享不符合契约: %+v", replaceOut)
	}
	if strings.Contains(replaceOut.Calls[0]["url"].(string), "check=") {
		t.Fatal("旧分享替换不得携带 check 参数")
	}
	// 组合订阅旧分享接口不适用：不请求旧分享端点。
	_, _ = vm.RunString("__calls=[];__toasts=[]; state.share={context:{kind:'collection', name:'组合 一'}, path:'', shared:false, personalPath:'', busy:false}; generateShare();")
	var colOut struct {
		Calls  int      `json:"calls"`
		Toasts []string `json:"toasts"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({calls:__calls.length, toasts:__toasts})", &colOut)
	if colOut.Calls != 0 || len(colOut.Toasts) == 0 {
		t.Fatalf("组合旧分享不应调用不存在的接口: %+v", colOut)
	}
	// 撤销个人链接：取消不发 DELETE，确认后 DELETE 同 JSON。
	studio35LoadFunctions(t, vm, script, "personalLinkBody", "revokeSharePersonal")
	_, _ = vm.RunString("__order=[];__calls=[];__confirm=[];__confirmOk=false;__personalCleared=0; state.share={context:{kind:'collection', name:'组合 一'}, path:'', shared:false, personalPath:'/share/p/x/y', busy:false, revoking:false}; revokeSharePersonal();")
	var revokeCancel struct {
		Order []string                 `json:"order"`
		Calls []map[string]interface{} `json:"calls"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({order:__order, calls:__calls})", &revokeCancel)
	if len(revokeCancel.Calls) != 0 || len(revokeCancel.Order) == 0 || revokeCancel.Order[0] != "confirm" {
		t.Fatalf("取消撤销不得发 DELETE: %+v", revokeCancel)
	}
	_, _ = vm.RunString("__order=[];__calls=[];__confirm=[];__confirmOk=true;__personalCleared=0; state.share={context:{kind:'collection', name:'组合 一'}, path:'', shared:false, personalPath:'/share/p/x/y', busy:false, revoking:false}; revokeSharePersonal();")
	var revokeOK struct {
		Order   []string                 `json:"order"`
		Calls   []map[string]interface{} `json:"calls"`
		Cleared int                      `json:"cleared"`
	}
	studio35EvalJSON(t, vm, "JSON.stringify({order:__order, calls:__calls, cleared:__personalCleared})", &revokeOK)
	if len(revokeOK.Calls) != 1 || revokeOK.Calls[0]["url"] != "/personal-links" || revokeOK.Calls[0]["method"] != "DELETE" {
		t.Fatalf("确认后撤销个人链接不符合契约: %+v", revokeOK)
	}
	body, _ := revokeOK.Calls[0]["body"].(map[string]interface{})
	if body["type"] != "col" || body["resource"] != "组合 一" || revokeOK.Order[0] != "confirm" || revokeOK.Cleared == 0 {
		t.Fatalf("个人链接撤销请求体/顺序不符合契约: %+v", revokeOK)
	}
}
