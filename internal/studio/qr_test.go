package studio

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// qrHarnessJS 在 goja 中模拟浏览器 canvas 2D 上下文与 stepout 离线二维码接口调用。
const qrHarnessJS = `
var __qrCanvas = null;
function __qrMakeCanvas() {
  var c = { _w: 0, _h: 0, pixels: [], writes: [] };
  Object.defineProperty(c, 'width', { get: function() { return this._w; }, set: function(v) { this._w = v; this.pixels = []; } });
  Object.defineProperty(c, 'height', { get: function() { return this._h; }, set: function(v) { this._h = v; this.pixels = []; } });
  var ctx = {
    fillStyle: '#000000',
    fillRect: function(x, y, w, h) {
      var dark = this.fillStyle === '#000000' ? 1 : 0;
      c.writes.push('fillRect');
      for (var yy = y; yy < y + h; yy++) {
        for (var xx = x; xx < x + w; xx++) {
          if (xx < 0 || yy < 0 || xx >= c._w || yy >= c._h) continue;
          c.pixels[yy * c._w + xx] = dark;
        }
      }
    },
    clearRect: function(x, y, w, h) {
      c.writes.push('clearRect');
      for (var yy = y; yy < y + h; yy++) {
        for (var xx = x; xx < x + w; xx++) {
          if (xx < 0 || yy < 0 || xx >= c._w || yy >= c._h) continue;
          c.pixels[yy * c._w + xx] = 0;
        }
      }
    }
  };
  c.getContext = function(kind) { return kind === '2d' ? ctx : null; };
  return c;
}
function __qrDrawJson(text) {
  var c = __qrMakeCanvas();
  var meta = window.StepoutQR.draw(c, text);
  __qrCanvas = c;
  return JSON.stringify({ meta: meta, width: c.width, height: c.height, pixels: c.pixels.join(''), keys: Object.keys(c) });
}
function __qrClearJson() {
  var c = __qrCanvas;
  window.StepoutQR.clear(c);
  return JSON.stringify({ width: c.width, height: c.height, pixelCount: c.pixels.length, keys: Object.keys(c) });
}
function __qrTryDraw(value) {
  var c = __qrMakeCanvas();
  try {
    window.StepoutQR.draw(c, value);
    return JSON.stringify({ threw: false, width: c.width, height: c.height, pixelCount: c.pixels.length });
  } catch (e) {
    return JSON.stringify({ threw: true, name: e && e.name, message: e && e.message, code: e && e.code, width: c.width, height: c.height, pixelCount: c.pixels.length });
  }
}
function __qrDrawThenFail(good, bad) {
  var c = __qrMakeCanvas();
  window.StepoutQR.draw(c, good);
  var before = c.width;
  var code = '';
  try {
    window.StepoutQR.draw(c, bad);
  } catch (e) {
    code = e && e.code ? e.code : '';
  }
  return JSON.stringify({ before: before, code: code, width: c.width, height: c.height, pixelCount: c.pixels.length });
}
function __qrApiMeta() {
  var api = window.StepoutQR;
  return JSON.stringify({
    keys: Object.keys(api),
    maxBytes: api.maxBytes,
    cellSize: api.cellSize,
    quietZone: api.quietZone,
    drawType: typeof api.draw,
    clearType: typeof api.clear
  });
}
`

// qrDrawResponse 是测试夹具返回的绘制结果结构。
type qrDrawResponse struct {
	Meta struct {
		Width                int    `json:"width"`
		Height               int    `json:"height"`
		ModuleCount          int    `json:"moduleCount"`
		CellSize             int    `json:"cellSize"`
		QuietZone            int    `json:"quietZone"`
		ErrorCorrectionLevel string `json:"errorCorrectionLevel"`
	} `json:"meta"`
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Pixels string   `json:"pixels"`
	Keys   []string `json:"keys"`
}

// qrErrorResponse 是测试夹具返回的错误或清理结果结构。
type qrErrorResponse struct {
	Threw      bool     `json:"threw"`
	Name       string   `json:"name"`
	Message    string   `json:"message"`
	Code       string   `json:"code"`
	Width      int      `json:"width"`
	Height     int      `json:"height"`
	PixelCount int      `json:"pixelCount"`
	Before     int      `json:"before"`
	Keys       []string `json:"keys"`
}

// qrNewHarness 创建加载 qr.js 的 goja 运行时，并预置浏览器 window 对象。
func qrNewHarness(t *testing.T) *goja.Runtime {
	t.Helper()
	source, err := os.ReadFile("qr.js")
	if err != nil {
		t.Fatalf("读取 qr.js 失败: %v", err)
	}
	vm := goja.New()
	if _, err := vm.RunString("var window = {};"); err != nil {
		t.Fatalf("初始化 window 失败: %v", err)
	}
	if _, err := vm.RunString(string(source)); err != nil {
		t.Fatalf("执行 qr.js 失败: %v", err)
	}
	if _, err := vm.RunString(qrHarnessJS); err != nil {
		t.Fatalf("初始化测试夹具失败: %v", err)
	}
	return vm
}

// qrRunJSON 在 goja 中执行表达式并把返回的 JSON 字符串解码到目标结构。
func qrRunJSON(t *testing.T, vm *goja.Runtime, expr string, out interface{}) string {
	t.Helper()
	value, err := vm.RunString(expr)
	if err != nil {
		t.Fatalf("执行 %s 失败: %v", expr, err)
	}
	text := value.String()
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("解析 %s 返回 JSON 失败: %v (%s)", expr, err, text)
	}
	return text
}

// qrDrawAndDecode 通过 StepoutQR.draw 生成像素图，并用独立解码器回读校验。
func qrDrawAndDecode(t *testing.T, vm *goja.Runtime, text string) qrDrawResponse {
	t.Helper()
	if err := vm.Set("__qrInputText", text); err != nil {
		t.Fatalf("设置输入文本失败: %v", err)
	}
	var resp qrDrawResponse
	raw := qrRunJSON(t, vm, "__qrDrawJson(__qrInputText)", &resp)
	if strings.Contains(raw, "secret-plaintext-marker") && !strings.Contains(text, "secret-plaintext-marker") {
		t.Fatal("绘制结果不应包含明文标记")
	}
	if resp.Meta.ModuleCount < 21 || resp.Meta.ModuleCount > 177 || (resp.Meta.ModuleCount-17)%4 != 0 {
		t.Fatalf("模块数无效: %d", resp.Meta.ModuleCount)
	}
	if resp.Meta.CellSize != 4 || resp.Meta.QuietZone != 4 || resp.Meta.ErrorCorrectionLevel != "M" {
		t.Fatalf("元数据异常: %+v", resp.Meta)
	}
	wantSize := (resp.Meta.ModuleCount + resp.Meta.QuietZone*2) * resp.Meta.CellSize
	if resp.Width != wantSize || resp.Height != wantSize || resp.Meta.Width != wantSize || resp.Meta.Height != wantSize {
		t.Fatalf("画布尺寸异常: width=%d height=%d meta=%dx%d expected=%d", resp.Width, resp.Height, resp.Meta.Width, resp.Meta.Height, wantSize)
	}
	if len(resp.Pixels) != resp.Width*resp.Height {
		t.Fatalf("像素数量异常: %d != %d", len(resp.Pixels), resp.Width*resp.Height)
	}
	quietPx := resp.Meta.QuietZone * resp.Meta.CellSize
	if !qrQuietZoneWhite(resp.Pixels, resp.Width, quietPx) {
		t.Fatalf("静区不是纯白: quietPx=%d", quietPx)
	}
	for _, key := range resp.Keys {
		if strings.Contains(key, "style") || strings.Contains(key, "textContent") || strings.Contains(key, text) {
			t.Fatalf("画布残留不应存在的属性: %q", key)
		}
	}
	decoded, err := qrDecodeFromPixels(resp.Width, resp.Height, resp.Pixels)
	if err != nil {
		t.Fatalf("独立解码失败: %v", err)
	}
	if decoded != text {
		t.Fatalf("解码内容不一致: got=%q want=%q", decoded, text)
	}
	return resp
}

// qrQuietZoneWhite 校验四周静区像素全部为白色。
func qrQuietZoneWhite(pixels string, width, quietPx int) bool {
	height := len(pixels) / width
	for y := 0; y < height; y++ {
		row := pixels[y*width : (y+1)*width]
		for x := 0; x < width; x++ {
			if x < quietPx || x >= width-quietPx || y < quietPx || y >= height-quietPx {
				if row[x] != '0' {
					return false
				}
			}
		}
	}
	return true
}

// TestStepoutQRDrawAndDecode 验证多组合成 URL、长链接、Unicode 转义与特殊字符可被独立解码器回读。
func TestStepoutQRDrawAndDecode(t *testing.T) {
	vm := qrNewHarness(t)
	cases := []struct {
		name string
		text string
	}{
		{"短分享链接", "https://stepout.fly.dev/share/s/alias/abc?target=surge"},
		{"长链接", "https://example.com/export?token=pretty-long-token-value&" + strings.Repeat("a=1&", 60) + "end=%E4%B8%AD%E6%96%87"},
		{"Unicode转义", "https://example.com/sub?q=%E4%B8%AD%E6%96%87&esc=\u4e2d\u6587&plus=a+b"},
		{"特殊字符", "https://example.com/#frag?x=1&y=2&z=%20+~\"'<>[]{}|\\^@,;:"},
		{"中文与表情", "中文路径/😀/é/ß?x=1&y=2&name=订阅"},
		{"UTF8多字节容量", strings.Repeat("中", 150) + "?target=loon"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			qrDrawAndDecode(t, vm, tc.text)
		})
	}
}

// TestStepoutQRErrorsAndClear 验证过长、空值、非字符串明确报错并清空画布且不残留明文。
func TestStepoutQRErrorsAndClear(t *testing.T) {
	vm := qrNewHarness(t)
	var api struct {
		Keys      []string `json:"keys"`
		MaxBytes  int      `json:"maxBytes"`
		CellSize  int      `json:"cellSize"`
		QuietZone int      `json:"quietZone"`
		DrawType  string   `json:"drawType"`
		ClearType string   `json:"clearType"`
	}
	qrRunJSON(t, vm, "__qrApiMeta()", &api)
	if api.MaxBytes != 2331 || api.CellSize != 4 || api.QuietZone != 4 || api.DrawType != "function" || api.ClearType != "function" {
		t.Fatalf("公开接口异常: %+v", api)
	}
	keySet := strings.Join(api.Keys, ",")
	for _, want := range []string{"draw", "clear", "maxBytes", "cellSize", "quietZone"} {
		if !strings.Contains(keySet, want) {
			t.Fatalf("公开接口缺少 %q: %v", want, api.Keys)
		}
	}

	tooLong := strings.Repeat("x", 2332)
	var fail qrErrorResponse
	qrRunJSON(t, vm, "__qrTryDraw("+qrJSString(tooLong)+")", &fail)
	if !fail.Threw || fail.Code != "ERR_QR_TOO_LONG" || !strings.Contains(fail.Message, "过长") {
		t.Fatalf("过长内容未明确报错: %+v", fail)
	}
	if fail.Width != 0 || fail.Height != 0 || fail.PixelCount != 0 {
		t.Fatalf("过长报错后画布未清空: %+v", fail)
	}
	var failUTF8 qrErrorResponse
	qrRunJSON(t, vm, "__qrTryDraw("+qrJSString(strings.Repeat("中", 778))+")", &failUTF8)
	if !failUTF8.Threw || failUTF8.Code != "ERR_QR_TOO_LONG" {
		t.Fatalf("UTF-8 字节超限未按字节数拒绝: %+v", failUTF8)
	}
	var empty qrErrorResponse
	qrRunJSON(t, vm, "__qrTryDraw('')", &empty)
	if !empty.Threw || empty.Code != "ERR_QR_EMPTY" || empty.Width != 0 || empty.Height != 0 || empty.PixelCount != 0 {
		t.Fatalf("空内容未明确报错并清空: %+v", empty)
	}
	var nonString qrErrorResponse
	qrRunJSON(t, vm, "__qrTryDraw(123)", &nonString)
	if !nonString.Threw || nonString.Code != "ERR_QR_TEXT" {
		t.Fatalf("非字符串未明确报错: %+v", nonString)
	}

	// 先成功绘制敏感明文，再以错误输入绘制；失败必须清空旧二维码且画布不保留明文属性。
	var afterFail qrErrorResponse
	secret := "https://example.com/secret-plaintext-marker?target=shadowrocket"
	qrRunJSON(t, vm, "__qrDrawThenFail("+qrJSString(secret)+","+qrJSString(tooLong)+")", &afterFail)
	if afterFail.Before <= 0 || afterFail.Code != "ERR_QR_TOO_LONG" {
		t.Fatalf("失败清空场景异常: %+v", afterFail)
	}
	if afterFail.Width != 0 || afterFail.Height != 0 || afterFail.PixelCount != 0 {
		t.Fatalf("失败后旧画布残留: %+v", afterFail)
	}

	// 成功绘制后调用 clear，画布尺寸归零且无任何像素或明文残留。
	qrDrawAndDecode(t, vm, secret)
	var cleared qrErrorResponse
	raw := qrRunJSON(t, vm, "__qrClearJson()", &cleared)
	if cleared.Width != 0 || cleared.Height != 0 || cleared.PixelCount != 0 {
		t.Fatalf("clear 后画布未清空: %+v", cleared)
	}
	if strings.Contains(raw, "secret-plaintext-marker") {
		t.Fatal("clear 结果不得包含明文")
	}
	for _, key := range cleared.Keys {
		if strings.Contains(key, "secret") || strings.Contains(key, "style") || strings.Contains(key, "textContent") {
			t.Fatalf("clear 后残留属性: %q", key)
		}
	}

	// 直接校验非法 canvas 参数抛出明确错误码。
	_, err := vm.RunString("window.StepoutQR.draw(null, 'x')")
	if err == nil || !strings.Contains(err.Error(), "ERR_QR_CANVAS") && !strings.Contains(err.Error(), "canvas") {
		t.Fatalf("非法 canvas 未报错: %v", err)
	}
}

// qrJSString 将 Go 字符串安全编码为 JavaScript 字符串字面量。
func qrJSString(text string) string {
	raw, _ := json.Marshal(text)
	return string(raw)
}

// TestStepoutQRSourceConstraints 验证静态资源满足离线、严格 CSP 与无内联样式/动态执行约束。
func TestStepoutQRSourceConstraints(t *testing.T) {
	source, err := os.ReadFile("qr.js")
	if err != nil {
		t.Fatalf("读取 qr.js 失败: %v", err)
	}
	lower := strings.ToLower(string(source))
	forbidden := []string{
		"eval(", "new function", "innerhtml", "outerhtml", "insertadjacenthtml",
		"http://", "https://", "fetch(", "xmlhttprequest", "websocket", "sendbeacon",
		"localstorage", "sessionstorage", "document.cookie", "document.create",
		"setattribute", "style=", ".style", "onclick=", "importscripts", "module.exports",
	}
	for _, token := range forbidden {
		if strings.Contains(lower, token) {
			t.Fatalf("qr.js 包含禁止内容 %q", token)
		}
	}
	for _, want := range []string{"root.StepoutQR", "draw: draw", "clear: clear", "2331", "utf8Bytes"} {
		if !strings.Contains(string(source), want) {
			t.Fatalf("qr.js 缺少约定实现 %q", want)
		}
	}
	notice, err := os.ReadFile("QR-NOTICE.md")
	if err != nil {
		t.Fatalf("读取 QR-NOTICE.md 失败: %v", err)
	}
	for _, want := range []string{"MIT", "Kazuhiko Arase", "qrcode-generator", "window.StepoutQR"} {
		if !strings.Contains(string(notice), want) {
			t.Fatalf("QR-NOTICE.md 缺少 %q", want)
		}
	}
}
