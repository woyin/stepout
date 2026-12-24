package studio

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestServeHTTPIndexAndAssets 验证工作台首页与自有静态资源均可正常访问。
func TestServeHTTPIndexAndAssets(t *testing.T) {
	cases := []struct {
		path        string
		contentType string
		marker      string
	}{
		{"/studio/", "text/html; charset=utf-8", "Stepout 管理工作台"},
		{"/studio", "text/html; charset=utf-8", "Stepout 管理工作台"},
		{"/studio/studio.css", "text/css; charset=utf-8", "--bg"},
		{"/studio/studio.js", "text/javascript; charset=utf-8", "/api/v1"},
		{"/studio/favicon.svg", "image/svg+xml; charset=utf-8", "<svg"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 状态码 = %d，期望 200", tc.path, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != tc.contentType {
			t.Fatalf("%s Content-Type = %q，期望 %q", tc.path, got, tc.contentType)
		}
		if !strings.Contains(rec.Body.String(), tc.marker) {
			t.Fatalf("%s 响应缺少标记 %q", tc.path, tc.marker)
		}
	}
}

// TestServeHTTPHead 验证 HEAD 请求返回完整头部但不返回响应体。
func TestServeHTTPHead(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodHead, "/studio/studio.js", nil)
	ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD 响应异常: 状态码=%d 长度=%d", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("Content-Length") == "" {
		t.Fatal("HEAD 响应缺少 Content-Length")
	}
}

// TestServeHTTPSecurityHeaders 验证安全响应头已启用且禁止内联脚本。
func TestServeHTTPSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/studio/", nil))
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "frame-ancestors 'none'", "connect-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP 缺少 %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("CSP 不应允许内联或动态执行: %s", csp)
	}
	checks := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "no-store",
	}
	for key, want := range checks {
		if got := rec.Header().Get(key); got != want {
			t.Fatalf("%s = %q，期望 %q", key, got, want)
		}
	}
}

// TestServeHTTPRejectsUnsupportedMethod 验证非只读方法返回 405 并声明 Allow。
func TestServeHTTPRejectsUnsupportedMethod(t *testing.T) {
	rec := httptest.NewRecorder()
	ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/studio/", strings.NewReader("x")))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("状态码 = %d，期望 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("Allow = %q", got)
	}
}

// TestServeHTTPRejectsUnknownPaths 验证未知路径、穿越路径和非工作台前缀均返回 404。
func TestServeHTTPRejectsUnknownPaths(t *testing.T) {
	for _, path := range []string{"/studio/unknown.txt", "/studio/../go.mod", "/other/", "/studio/studio.js/"} {
		rec := httptest.NewRecorder()
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s 状态码 = %d，期望 404", path, rec.Code)
		}
	}
}

// TestAssetsStaySelfContained 验证页面资源不引用外网地址且保留关键接口约定。
func TestAssetsStaySelfContained(t *testing.T) {
	for _, body := range [][]byte{indexHTML, studioCSS, studioJS} {
		text := string(body)
		for _, forbidden := range []string{"http://", "https://", "//cdn", "localStorage", "sessionStorage", "document.cookie"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("静态资源包含禁止内容 %q", forbidden)
			}
		}
	}
	if strings.Contains(string(faviconSVG), "href=") {
		t.Fatal("站点图标不应引用外部地址")
	}
	page := string(indexHTML)
	for _, want := range []string{"/studio/studio.css", "/studio/studio.js", "规则转换", "管理工作台"} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少 %q", want)
		}
	}
	script := string(studioJS)
	for _, want := range []string{"/api/v1", "Authorization", "Bearer ", "subscriptions", "files", "clash", "mihomo", "surge", "loon", "egern", "shadowrocket", "uri"} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少约定 %q", want)
		}
	}
}

// TestAssetsWave3Workbench 验证六大导航与新增接口约定均存在且仍保持无内联约束。
func TestAssetsWave3Workbench(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{"订阅管理", "组合订阅", "文件管理", "规则与重写转换", "分享与令牌", "我的与系统", "主空间", "Sub-Store 独立空间"} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少导航或工作空间标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"/spaces", "/spaces/substore", "X-Stepout-Space", "substore",
		"/collections", "/collection/", "/download/collection/",
		"/sub/flow/", "/api/convert", "/tokens", "/token/",
		"/status", "/metrics", "/backup-status", "/backups", "/restore",
		"/gist/", "兼容后端地址",
		"include", "exclude", "rename", "deduplicate", "sort",
		"intervalSeconds", "targets", "enabled",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
}

// TestAssetsWave5SessionAuth 验证登录页保持登录选项、Cookie 会话接口与后端地址构造约定。
func TestAssetsWave5SessionAuth(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{"id=\"rememberLogin\"", "checked", "保持登录 30 天", "HttpOnly", "安全会话 Cookie", "立即清除"} {
		if !strings.Contains(page, want) {
			t.Fatalf("登录页缺少保持登录约定 %q", want)
		}
	}
	script := string(studioJS)
	for _, want := range []string{
		"credentials: 'same-origin'",
		"/auth/login",
		"/auth/logout",
		"remember",
		"backendUrlPath",
		"main.backendUrlPath",
		"substore",
		"/spaces",
		"restoreSession",
		"location.origin",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少会话认证约定 %q", want)
		}
	}
	for _, forbidden := range []string{"document.cookie", "localStorage", "sessionStorage"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应直接操作浏览器存储 %q", forbidden)
		}
	}
}
