package studio

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// spriteSymbol 描述雪碧图中单个 symbol 的标识与视口属性。
type spriteSymbol struct {
	ID      string `xml:"id,attr"`
	ViewBox string `xml:"viewBox,attr"`
}

// spriteDocument 用于校验 icons.svg 的 XML 结构与 symbol 列表。
type spriteDocument struct {
	XMLName xml.Name       `xml:"svg"`
	Symbols []spriteSymbol `xml:"symbol"`
}

// requiredIconIDs 返回第40批 D3/D4 必须提供的全部 symbol ID。
func requiredIconIDs() []string {
	return []string{
		"brand", "file", "collection", "more", "edit", "expand", "collapse", "back",
		"share", "copy", "refresh", "clone", "export", "trash", "eye", "qr", "info",
		"close", "history", "nodes", "flow", "download", "settings", "menu", "plus",
		"check", "search", "overview", "token",
		"client-auto", "client-stash", "client-mihomo", "client-clash", "client-egern",
		"client-surfboard", "client-surge", "client-surgemac", "client-loon",
		"client-shadowrocket", "client-quantumultx", "client-singbox", "client-v2ray",
		"client-uri", "client-base64", "client-json",
	}
}

// TestIconsSpriteRouteAndHeaders 验证 icons.svg 已嵌入并由同源精确路由正确响应。
func TestIconsSpriteRouteAndHeaders(t *testing.T) {
	if len(iconsSVG) == 0 || !strings.Contains(string(iconsSVG), "<svg") {
		t.Fatal("icons.svg 未正确嵌入")
	}
	rec := httptest.NewRecorder()
	ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/studio/icons.svg", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/studio/icons.svg 状态码 = %d，期望 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/svg+xml; charset=utf-8" {
		t.Fatalf("/studio/icons.svg Content-Type = %q", got)
	}
	if rec.Body.String() != string(iconsSVG) {
		t.Fatal("/studio/icons.svg 响应正文与嵌入内容不一致")
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("/studio/icons.svg CSP 异常: %s", csp)
	}
	head := httptest.NewRecorder()
	ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/studio/icons.svg", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
		t.Fatalf("/studio/icons.svg HEAD 异常: 状态码=%d 长度=%d", head.Code, head.Body.Len())
	}
}

// TestIconsSpriteWellFormed 验证 icons.svg 为合法 XML 且每个 symbol 均声明 viewBox 与唯一 ID。
func TestIconsSpriteWellFormed(t *testing.T) {
	var doc spriteDocument
	if err := xml.Unmarshal(iconsSVG, &doc); err != nil {
		t.Fatalf("icons.svg 不是合法 XML: %v", err)
	}
	if len(doc.Symbols) != len(requiredIconIDs()) {
		t.Fatalf("symbol 数量 = %d，期望 %d", len(doc.Symbols), len(requiredIconIDs()))
	}
	seen := make(map[string]bool, len(doc.Symbols))
	for _, sym := range doc.Symbols {
		if sym.ID == "" || seen[sym.ID] {
			t.Fatalf("symbol ID 缺失或重复: %q", sym.ID)
		}
		seen[sym.ID] = true
		if sym.ViewBox == "" {
			t.Fatalf("symbol %q 缺少 viewBox", sym.ID)
		}
	}
}

// TestIconsSpriteSymbolsComplete 验证必需 ID 全部存在、每个 symbol 有图形且使用 currentColor。
func TestIconsSpriteSymbolsComplete(t *testing.T) {
	body := string(iconsSVG)
	for _, id := range requiredIconIDs() {
		block, ok := symbolBlock(body, id)
		if !ok {
			t.Fatalf("icons.svg 缺少 symbol %q", id)
		}
		if !strings.Contains(block, "currentColor") {
			t.Fatalf("symbol %q 未使用 currentColor", id)
		}
		if !hasDrawingElement(block) {
			t.Fatalf("symbol %q 缺少可绘制图形", id)
		}
	}
}

// TestIconsSpriteSelfContained 验证雪碧图无脚本、外部资源、文字占位或写死颜色。
func TestIconsSpriteSelfContained(t *testing.T) {
	body := string(iconsSVG)
	for _, forbidden := range []string{
		"<script", "<image", "<text", "<foreignObject", "<iframe", "href=", "style=",
		"onclick=", "onload=", "onerror=", "javascript:", "fill=\"#", "stroke=\"#",
		"color=\"#",
	} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("icons.svg 包含禁止内容 %q", forbidden)
		}
	}
	if strings.Count(body, "http://") != 1 || !strings.Contains(body, "http://www.w3.org/2000/svg") {
		t.Fatal("icons.svg 仅应包含 SVG 命名空间这一个 http:// 字面量")
	}
}

// symbolBlock 截取指定 symbol 的原始片段，便于逐项检查。
func symbolBlock(body, id string) (string, bool) {
	needle := `<symbol id="` + id + `"`
	start := strings.Index(body, needle)
	if start < 0 {
		return "", false
	}
	end := strings.Index(body[start:], "</symbol>")
	if end < 0 {
		return "", false
	}
	return body[start : start+end], true
}

// hasDrawingElement 判断 symbol 片段是否包含至少一个基础图形元素。
func hasDrawingElement(block string) bool {
	for _, tag := range []string{"<path", "<rect", "<circle", "<ellipse", "<polygon", "<line", "<polyline"} {
		if strings.Contains(block, tag) {
			return true
		}
	}
	return false
}
