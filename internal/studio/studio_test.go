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
	for _, want := range []string{"/studio/studio.css", "/studio/studio.js", "配置静态检查", "管理工作台"} {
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
	for _, want := range []string{"首页概览", "订阅管理", "组合订阅", "文件管理", "分享与令牌", "我的与系统", "配置静态检查"} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少导航或配置检查标记 %q", want)
		}
	}
	for _, unwanted := range []string{"规则与重写转换", "工作空间", "主空间", "Sub-Store 独立空间", `data-view="convert"`} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("首页不应包含旧空间或转换管理入口 %q", unwanted)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"/backend", "publicOrigin", "backendLoadBtn",
		"/collections", "/collection/", "/download/collection/",
		"/sub/flow/", "/tokens", "/token/",
		"/status", "/metrics", "/backup-status", "/backups", "/restore",
		"/gist/", "rotate: true",
		"include", "exclude", "rename", "deduplicate", "sort",
		"intervalSeconds", "targets", "enabled",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "/spaces", "X-Stepout-Space", "/api/convert"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
}

// TestAssetsWave6DeviceManagement 验证令牌设备信息与登录设备管理的前端契约。
func TestAssetsWave6DeviceManagement(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		"id=\"tokenDeviceName\"",
		"id=\"sessionList\"",
		"id=\"sessionListState\"",
		"id=\"sessionError\"",
		"id=\"sessionRefreshBtn\"",
		"登录设备",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少设备管理标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"/tokens/",
		"deviceName",
		"lastUsedAt",
		"/auth/sessions",
		"/auth/sessions/",
		"/auth/logout",
		"本机",
		"退出当前设备",
		"退出其他设备",
		"sessionError",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少设备管理约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage"} {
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
		"/subscriptions",
		"probeSession",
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

// TestAssetsWave8VersionHistory 验证订阅与文件历史版本入口、列表、恢复与冲突约束。
func TestAssetsWave8VersionHistory(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		"id=\"versionsDialog\"",
		"id=\"versionsSubtitle\"",
		"id=\"versionsError\"",
		"id=\"versionList\"",
		"id=\"versionListState\"",
		"id=\"versionRefreshBtn\"",
		"历史版本",
		"刷新历史",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少历史版本标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"/versions",
		"/restore",
		"If-Match",
		"ETag",
		"openVersions",
		"loadVersions",
		"restoreVersion",
		"versionsSeq",
		"state.versions",
		"createVersionItem",
		"previewVersionDiff",
		"比较差异",
		"changedFields",
		"addedLines",
		"removedLines",
		"当前版本",
		"历史版本",
		"暂无历史版本",
		"刷新历史",
		"result.headers.get('ETag')",
		"encodeURIComponent(String(item.version))",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少历史版本约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
}

// TestAssetsWave9AutomationTokensAndRefreshThresholds 验证自动化令牌、最近访问与刷新保护阈值的界面契约。
func TestAssetsWave9AutomationTokensAndRefreshThresholds(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		"id=\"specRefreshMaxDropPercent\"",
		"id=\"specRefreshMaxStaleSeconds\"",
		"节点降幅保护",
		"回退缓存上限",
		"id=\"automationPanel\"",
		"<details",
		"<summary",
		"自动化令牌",
		"最近访问",
		"id=\"apiTokenForm\"",
		"id=\"apiTokenName\"",
		"id=\"apiTokenKind\"",
		"id=\"apiTokenResource\"",
		"id=\"apiTokenPermission\"",
		"id=\"apiTokenDays\"",
		"id=\"apiTokenError\"",
		"id=\"apiTokenSubmitBtn\"",
		"id=\"apiTokenResultWrap\"",
		"id=\"apiTokenResultValue\"",
		"id=\"apiTokenCopyBtn\"",
		"id=\"apiTokenRevokeBtn\"",
		"id=\"apiTokenList\"",
		"id=\"apiTokenListState\"",
		"id=\"apiTokenRefreshBtn\"",
		"id=\"accessLogList\"",
		"id=\"accessLogListState\"",
		"id=\"accessLogRefreshBtn\"",
		"最近 100 条命名下载鉴权",
		"重启清空",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少自动化令牌或刷新阈值标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"maxDropPercent",
		"maxStaleSeconds",
		"specRefreshMaxDropPercent",
		"specRefreshMaxStaleSeconds",
		"/api-tokens",
		"/access-log",
		"apiTokens",
		"accessLog",
		"apiTokenIssued",
		"apiTokenSeq",
		"accessLogSeq",
		"resourceId",
		"permission",
		"expiresAt",
		"lastUsedAt",
		"clearApiTokenSensitive",
		"节点降幅保护需为 0–99 的整数",
		"回退缓存上限需为非负整数",
		"仅显示一次",
		"明文仅显示一次",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少自动化令牌或刷新阈值约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
}

// TestAssetsWave11OverviewConfigCheckAndNameTemplate 验证首页概览、配置静态检查面板与节点命名模板字段的前端契约。
func TestAssetsWave11OverviewConfigCheckAndNameTemplate(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`<button class="kind-tab active" type="button" data-view="overview" aria-pressed="true">`,
		`id="viewOverview"`,
		`id="overviewTitle"`,
		`id="overviewError"`,
		`id="overviewRefreshBtn"`,
		`id="overviewCounts"`,
		`id="overviewLastRefresh"`,
		`id="overviewMetrics"`,
		`id="overviewIssuesState"`,
		`id="overviewIssues"`,
		`data-goto="subscriptions"`,
		`data-goto="collections"`,
		`data-goto="files"`,
		`data-goto="tokens"`,
		`data-goto="system"`,
		"首页概览",
		"不会自动拉取远程订阅源",
		`id="configCheckForm"`,
		`id="configCheckFormat"`,
		`id="configCheckContent"`,
		`id="configCheckError"`,
		`id="configCheckSubmitBtn"`,
		`id="configCheckClearBtn"`,
		`id="configCheckStatus"`,
		`id="configCheckState"`,
		`id="configCheckIssues"`,
		"配置静态检查",
		"512 KiB",
		`id="specNameTemplate"`,
		"{name}",
		"{flag}",
		"{region}",
		"{index}",
		"{rate}",
		"留空保持原有节点名称不变",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 11 批标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"view: 'overview'",
		"switchView('overview', true)",
		"/config-check",
		"loadOverview",
		"renderOverviewCounts",
		"renderOverviewRefresh",
		"renderOverviewIssues",
		"renderOverviewMetrics",
		"submitConfigCheck",
		"renderConfigCheck",
		"overviewIssues",
		"overviewCounts",
		"overviewLastRefresh",
		"overviewMetrics",
		"data-goto",
		"specNameTemplate",
		"nameTemplate",
		"configCheckContent",
		"configCheckIssues",
		"首页概览",
		"暂未刷新",
		"第 ",
		"不会自动拉取远程源",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 11 批约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
}

// TestStudioNavigation 验证统一工作台已移除空间切换与转换管理入口，并保留配置检查与独立凭据面板。
func TestStudioNavigation(t *testing.T) {
	assets := string(indexHTML) + string(studioJS) + string(studioCSS)
	for _, unwanted := range []string{"旧版独立转换页", "复制兼容链接", "兼容后端地址", "geoLookup", "/geo-lookup", "geo-result-list", `data-view="convert"`, "复制转换链接", "规则与重写转换", "工作空间", "Sub-Store 独立空间"} {
		if strings.Contains(assets, unwanted) {
			t.Errorf("工作台仍包含 %q", unwanted)
		}
	}
	for _, want := range []string{`data-view="overview"`, `id="configCheckForm"`, `id="backendLoadBtn"`, `id="backendKeyInput"`, "读取凭据", "复制密钥", "复制兼容地址"} {
		if !strings.Contains(string(indexHTML), want) {
			t.Errorf("缺少入口 %q", want)
		}
	}
}

// TestPasskeyAssets 验证通行密钥前端契约。
func TestPasskeyAssets(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`id="passkeyLoginBtn"`,
		`id="passkeyLoginHint"`,
		"使用通行密钥登录",
		"保留管理密钥登录",
		`id="passkeyPanel"`,
		`id="passkeyForm"`,
		`id="passkeyName"`,
		`id="passkeyAdminKey"`,
		`id="passkeyError"`,
		`id="passkeyRegisterBtn"`,
		`id="passkeyRefreshBtn"`,
		`id="passkeyStatus"`,
		`id="passkeyList"`,
		"通行密钥",
		"重新输入管理密钥",
		"立即清空",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 13 批标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"/passkeys",
		"/passkeys/register/begin",
		"/passkeys/register/finish",
		"/passkeys/login/begin",
		"/passkeys/login/finish",
		"passkeyLoginBtn",
		"passkeyAdminKey",
		"parseCreationOptionsFromJSON",
		"parseRequestOptionsFromJSON",
		"toJSON",
		"PublicKeyCredential",
		"NotAllowedError",
		"AbortError",
		"challengeId",
		"credential",
		"remember",
		"loadPasskeys",
		"renderPasskeys",
		"submitPasskeyRegister",
		"revokePasskey",
		"submitPasskeyLogin",
		"clearPasskeySensitive",
		"passkeySeq",
		"createdAt",
		"当前浏览器不支持通行密钥",
		"已取消",
		"切换视图或退出登录后清除",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 13 批约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
	css := string(studioCSS)
	for _, want := range []string{".auth-divider"} {
		if !strings.Contains(css, want) {
			t.Fatalf("样式缺少第 13 批约定 %q", want)
		}
	}
}

// TestAssetsWave12NotificationsAndDeviceHealth 验证通知设置与设备健康反馈面板的前端契约。
func TestAssetsWave12NotificationsAndDeviceHealth(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		"id=\"notifyPanel\"",
		"<details",
		"<summary",
		"id=\"notifyForm\"",
		"id=\"notifyEnabled\"",
		"id=\"notifyThreshold\"",
		"id=\"notifyWebhookUrl\"",
		"id=\"notifyTelegramToken\"",
		"id=\"notifyTelegramChatId\"",
		"id=\"notifyError\"",
		"id=\"notifySaveBtn\"",
		"id=\"notifyClearWebhookBtn\"",
		"id=\"notifyClearTelegramBtn\"",
		"id=\"notifyRefreshBtn\"",
		"id=\"notifyStatus\"",
		"通知设置",
		"留空保持不变",
		"显式清除",
		"id=\"deviceHealthPanel\"",
		"id=\"deviceHealthForm\"",
		"id=\"deviceHealthName\"",
		"id=\"deviceHealthError\"",
		"id=\"deviceHealthCreateBtn\"",
		"id=\"deviceHealthRefreshBtn\"",
		"id=\"deviceHealthResultWrap\"",
		"id=\"deviceHealthResultValue\"",
		"id=\"deviceHealthCopyBtn\"",
		"id=\"deviceHealthListState\"",
		"id=\"deviceHealthList\"",
		"设备健康反馈",
		"7 天统计",
		"/api/v1/health-report",
		"latencyMs",
		"独立 Bearer",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 12 批标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"/notifications",
		"loadNotifications",
		"submitNotifySettings",
		"clearNotifyChannel",
		"renderNotifications",
		"notifyWebhookUrl",
		"notifyTelegramToken",
		"notifyTelegramChatId",
		"notifyThreshold",
		"webhookConfigured",
		"telegramConfigured",
		"webhookUrl",
		"telegramBotToken",
		"telegramChatId",
		"notifySeq",
		"clearNotifySensitive",
		"1–6",
		"/health-devices",
		"loadDeviceHealth",
		"renderDeviceHealth",
		"submitDeviceHealth",
		"revokeDeviceHealth",
		"deviceHealthHistoryTable",
		"deviceHealthSeq",
		"clearDeviceHealthSensitive",
		"lastSeenAt",
		"medianMs",
		"successes",
		"history",
		"deviceHealthIssued",
		"仅显示一次",
		"7 天统计",
		"确认清除",
		"确认撤销",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 12 批约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
}

// TestAssetsWave14CompatLinkAndSensitiveMasks 验证独立凭据脱敏与敏感输入掩码的前端契约。
func TestAssetsWave14CompatLinkAndSensitiveMasks(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`id="backendUrlInput"`,
		`id="toggleBackendUrlBtn"`,
		`id="backendKeyInput"`,
		`id="toggleBackendKeyBtn"`,
		`id="backendHostValue"`,
		`id="backendPublicOriginValue"`,
		`id="backendLoadBtn"`,
		`id="specUrlsToggleBtn"`,
		`id="specHeadersToggleBtn"`,
		"展开查看编辑",
		`type="password"`,
		`autocomplete="off"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 14 批标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"SECRET_REVEAL_MS",
		"30000",
		"visibilitychange",
		"setBackendVisible",
		"clearBackendSensitive",
		"validPublicOrigin",
		"publicShareOrigin",
		"hideGlobalSecrets",
		"resetEditorSecrets",
		"renderEditorSecret",
		"readEditorSecret",
		"toggleEditorSecret",
		"MASK_TEXT",
		"toggleBackendUrlBtn",
		"toggleBackendKeyBtn",
		"backendLoadBtn",
		"specUrlsToggleBtn",
		"specHeadersToggleBtn",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 14 批约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage", "http://", "https://"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
	css := string(studioCSS)
	for _, want := range []string{".secret-row .btn", ".input[readonly]"} {
		if !strings.Contains(css, want) {
			t.Fatalf("样式缺少第 14 批约定 %q", want)
		}
	}
}

// TestAssetsWave15SubscriptionNodesAndSystemGroups 验证订阅节点弹窗、系统分组折叠与转换链接修正的前端契约。
func TestAssetsWave15SubscriptionNodesAndSystemGroups(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`id="nodesDialog"`,
		`id="nodesTitle"`,
		`id="nodesSubtitle"`,
		`id="nodesError"`,
		`id="nodesState"`,
		`id="nodesSummary"`,
		`id="nodesQueryForm"`,
		`id="nodesQueryInput"`,
		`id="nodesProtocolSelect"`,
		`id="nodesSourceSelect"`,
		`id="nodesQueryBtn"`,
		`id="nodesResetBtn"`,
		`id="nodesTableWrap"`,
		`id="nodesTable"`,
		`id="nodesTableBody"`,
		`id="nodesEmpty"`,
		`id="nodesPagination"`,
		`id="nodesPrevBtn"`,
		`id="nodesNextBtn"`,
		`id="nodesPageInfo"`,
		`id="systemGroupStatus"`,
		`id="systemGroupBackup"`,
		`id="systemGroupGist"`,
		`id="systemGroupAccess"`,
		"运行状态",
		"备份与恢复",
		"Gist 同步与发布",
		"访问与密钥",
		`id="systemStatus"`,
		`id="metricsList"`,
		`id="backupStatusText"`,
		`id="gistToken"`,
		`id="backendUrlInput"`,
		`id="backendKeyInput"`,
		`id="notifyPanel"`,
		`id="passkeyPanel"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 15 批标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"openNodes",
		"loadNodes",
		"renderNodes",
		"buildNodesQuery",
		"resetNodesState",
		"closeNodesDialog",
		"nodesSeq",
		"nodesQueryForm",
		"nodesQueryInput",
		"nodesProtocolSelect",
		"nodesSourceSelect",
		"nodesPrevBtn",
		"nodesNextBtn",
		"nodesPageInfo",
		"nodesTableBody",
		"nodesEmpty",
		"nodesError",
		"nodesSummary",
		"/nodes?",
		"pageSize=50",
		"page=",
		"q=",
		"protocol=",
		"source=",
		"raw",
		"filtered",
		"duplicates",
		"final",
		"protocols",
		"sources",
		"rate",
		"未知",
		"节点",
		"原始",
		"过滤移除",
		"去重移除",
		"最终",
		"backendLoadBtn",
		"publicShareOrigin",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 15 批约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage", "兼容链接", "旧版兼容", "nodesQueryInput').addEventListener('input'"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应包含 %q", forbidden)
		}
	}
	if strings.Contains(script, "兼容链接") || strings.Contains(page, "兼容链接") {
		t.Fatal("界面不应出现旧版兼容字眼")
	}
	css := string(studioCSS)
	for _, want := range []string{".nodes-table", "overflow-x: auto", ".system-group", ".kind-nav"} {
		if !strings.Contains(css, want) {
			t.Fatalf("样式缺少第 15 批约定 %q", want)
		}
	}
}

// TestAssetsWave16SubscriptionFlowAndTemplateFile 验证订阅处理流程、节点步骤效果与本地模板文件选择的前端契约。
func TestAssetsWave16SubscriptionFlowAndTemplateFile(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`id="specFlowPanel"`,
		`id="specFlowSteps"`,
		`id="specStepFilter"`,
		`id="specStepRename"`,
		`id="specStepDeduplicate"`,
		`id="specStepTemplate"`,
		`id="specStepSort"`,
		`id="specStepScript"`,
		`id="specExcludePending"`,
		`id="specTemplateFile"`,
		`id="specTemplateGoFilesBtn"`,
		`id="specTemplateFileMissing"`,
		`id="specTemplateFileHelp"`,
		`id="nodesStageSelect"`,
		`id="nodesStageHint"`,
		`id="nodesSteps"`,
		"处理流程（按执行顺序）",
		"disabledSteps",
		"使用本地文件作为配置模板",
		"查看阶段",
		"最终结果",
		"前往文件管理",
		"回滚版本",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 16 批标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"disabledSteps",
		"specStepFilter",
		"templateFileId",
		"specTemplateFile",
		"renderTemplateFileOptions",
		"syncTemplateFileField",
		"applyPendingExclude",
		"appendExcludePattern",
		"exactExcludePattern",
		"escapeRegexLiteral",
		"renderNodesSteps",
		"changeNodesStage",
		"excludeNodeToEditor",
		"pendingExclude",
		"nodesStageSelect",
		"nodesSteps",
		"stage=",
		"payload.steps",
		"排除此节点",
		"待确认",
		"未自动保存",
		"缺失文件",
		"回滚版本",
		"normalizeList(files)",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 16 批约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
	css := string(studioCSS)
	for _, want := range []string{".flow-steps", ".flow-step", ".nodes-step", ".node-exclude-btn", ".step-disabled"} {
		if !strings.Contains(css, want) {
			t.Fatalf("样式缺少第 16 批约定 %q", want)
		}
	}
}

// TestAssetsWave17RestorePreviewAliasAudit 验证本地恢复预检、设备分享短链与操作审计面板的前端契约。
func TestAssetsWave17RestorePreviewAliasAudit(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		"id=\"restorePreviewDialog\"",
		"id=\"restorePreviewScope\"",
		"id=\"restorePreviewCounts\"",
		"id=\"restorePreviewAdded\"",
		"id=\"restorePreviewChanged\"",
		"id=\"restorePreviewRemoved\"",
		"id=\"restorePreviewUnchanged\"",
		"id=\"restorePreviewSubscriptions\"",
		"id=\"restorePreviewFiles\"",
		"id=\"restorePreviewFingerprint\"",
		"id=\"restorePreviewConfirmBtn\"",
		"id=\"restorePreviewCancelBtn\"",
		"id=\"tokenAlias\"",
		"id=\"tokenShortWrap\"",
		"id=\"tokenShortValue\"",
		"id=\"tokenShortCopyBtn\"",
		"id=\"tokenShortToggleBtn\"",
		"id=\"systemGroupAudit\"",
		"id=\"auditRefreshBtn\"",
		"id=\"auditList\"",
		"id=\"auditListState\"",
		"新增",
		"变更",
		"移除",
		"未变更",
		"资源快照范围",
		"不包含组合订阅",
		"操作审计",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 17 批标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"/restore/preview",
		"restoreSeq",
		"resetRestorePreview",
		"showRestorePreview",
		"finishRestorePreview",
		"restorePreviewDialog",
		"restorePreviewAdded",
		"restorePreviewSubscriptions",
		"alias",
		"shortPath",
		"/share/s/",
		"publicShareOrigin",
		"renderTokenShort",
		"setTokenShortVisible",
		"clearTokenSensitive",
		"tokenShortValue",
		"tokenAlias",
		"loadAudit",
		"renderAudit",
		"auditActorLabel",
		"/audit",
		"systemGroupAudit",
		"auditRefreshBtn",
		"auditListState",
		"操作审计",
		"管理员",
		"自动化",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 17 批约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage", "http://", "https://"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
	css := string(studioCSS)
	for _, want := range []string{
		".restore-counts",
		".restore-count",
		".audit-item",
		".audit-head",
		".audit-meta",
		".audit-status",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("样式缺少第 17 批约定 %q", want)
		}
	}
}

// TestAssetsWave18CollectionStepsAndProcessingPreserve 验证组合编辑器的六步启停、命名模板与旧处理配置保留契约。
func TestAssetsWave18CollectionStepsAndProcessingPreserve(t *testing.T) {
	page := string(indexHTML)
	for _, want := range []string{
		`id="colFlowPanel"`,
		`id="colFlowSteps"`,
		`id="colStepFilter"`,
		`id="colStepRename"`,
		`id="colStepDeduplicate"`,
		`id="colStepTemplate"`,
		`id="colStepSort"`,
		`id="colStepScript"`,
		`id="colFlowHint"`,
		`id="colNameTemplate"`,
		"停用步骤会写入 processing.disabledSteps",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少第 18 批组合处理标记 %q", want)
		}
	}
	if strings.Contains(page, "onclick=") || strings.Contains(page, "onsubmit=") || strings.Contains(page, "style=") {
		t.Fatal("首页不应包含内联事件或内联样式")
	}
	script := string(studioJS)
	for _, want := range []string{
		"STEP_FIELD_IDS",
		"applyDisabledSteps",
		"readDisabledSteps",
		"applyDisabledSteps('colStep', processing.disabledSteps)",
		"readDisabledSteps('colStep')",
		"colNameTemplate",
		"delete processing.nameTemplate",
		"delete processing.disabledSteps",
		"state.collectionEditing.group",
		"JSON.parse(JSON.stringify(state.collectionEditing.group))",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少第 18 批组合处理约定 %q", want)
		}
	}
	for _, forbidden := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.cookie", "localStorage", "sessionStorage"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("脚本不应使用 %q", forbidden)
		}
	}
}

// TestUnifiedWorkbenchContract 验证第 26 批统一工作台契约：移除空间切换与转换管理界面，保留配置检查并改用 backend 凭据接口。
func TestUnifiedWorkbenchContract(t *testing.T) {
	page := string(indexHTML)
	script := string(studioJS)
	css := string(studioCSS)
	for _, unwanted := range []string{
		"spaceSelect", "spaceStatus", "spaceInfo", "工作空间", "主空间", "Sub-Store 独立空间",
		"data-view=\"convert\"", "viewConvert", "规则与重写转换", "convertForm", "convertOutput",
		"前往规则转换", "substoreKeyInput", "toggleSubstoreKeyBtn", "saveSubstoreKeyBtn", "rotateSubstoreKeyBtn",
		"X-Stepout-Space",
	} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("首页仍包含旧空间或转换管理标记 %q", unwanted)
		}
	}
	for _, unwanted := range []string{
		"spaceSelect", "spaceStatus", "spaceInfo", "X-Stepout-Space", "/spaces", "spaces/substore",
		"normalizeSpaces", "loadSpaces", "updateSpaceUI", "switchSpace", "currentSpaceOrigin",
		"state.space", "state.spaces", "skipSpace", "substore", "Sub-Store 独立空间", "主空间", "工作空间",
		"viewConvert", "convertForm", "convertOutput", "convertResult", "parseConvertInput",
		"buildCompatLink", "copyCompatLink", "submitConvert", "readConvertSources", "/api/convert",
		"规则与重写转换",
	} {
		if strings.Contains(script, unwanted) {
			t.Fatalf("脚本仍包含旧空间或转换管理死代码 %q", unwanted)
		}
	}
	for _, prohibited := range []string{".space-switch", ".space-status", ".auth-footer", ".text-link"} {
		if strings.Contains(css, prohibited) {
			t.Fatalf("样式仍包含已移除的旧入口 %q", prohibited)
		}
	}
	for _, want := range []string{
		"id=\"configCheckForm\"", "id=\"configCheckFormat\"", "id=\"configCheckContent\"",
		"id=\"configCheckSubmitBtn\"", "id=\"configCheckClearBtn\"", "id=\"configCheckStatus\"",
		"id=\"configCheckState\"", "id=\"configCheckIssues\"", "配置静态检查", "512 KiB",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少保留的配置静态检查标记 %q", want)
		}
	}
	for _, want := range []string{
		"id=\"backendLoadBtn\"", "id=\"backendKeyInput\"", "id=\"backendHostValue\"",
		"id=\"backendPublicOriginValue\"", "id=\"backendUrlInput\"", "id=\"toggleBackendKeyBtn\"",
		"id=\"toggleBackendUrlBtn\"", "id=\"saveBackendKeyBtn\"", "id=\"rotateBackendKeyBtn\"",
		"id=\"copyBackendKeyBtn\"", "管理独立 API 凭据",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("首页缺少 backend 独立凭据标记 %q", want)
		}
	}
	for _, want := range []string{
		"/backend", "publicOrigin", "clearBackendSensitive", "loadBackendMeta", "applyBackendPayload",
		"renderBackend", "publicShareOrigin", "validPublicOrigin", "state.backend", "rotate: true",
		"backendKeyInput", "backendHostValue", "backendPublicOriginValue",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("脚本缺少 backend 凭据契约 %q", want)
		}
	}
	if strings.Contains(script, "/spaces") || strings.Contains(script, "loadSpaces") {
		t.Fatal("会话恢复与登录流程不应再依赖 spaces 接口")
	}
	if !strings.Contains(script, "restoreSession") || !strings.Contains(script, "probeSession") {
		t.Fatal("缺少不依赖 spaces 的会话恢复探针")
	}
}

// TestBackendShareOriginValidation 验证公开分享源仅接受校验过的 publicOrigin 或可信同源，且不会使用旧 Sub-Store API 域。
func TestBackendShareOriginValidation(t *testing.T) {
	script := string(studioJS)
	for _, want := range []string{
		"function validPublicOrigin", "function publicShareOrigin", "location.origin",
		"parsed.username", "parsed.search", "state.backend.host", "return parsed.origin",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("公开分享源校验缺少约定 %q", want)
		}
	}
	for _, forbidden := range []string{"currentSpaceOrigin", "subHost", "state.spaces"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("公开分享源不应使用旧空间字段 %q", forbidden)
		}
	}
	if strings.Contains(script, "renderTokenShort") != true || !strings.Contains(script, "publicShareOrigin() + raw") {
		t.Fatal("短链接渲染应使用 publicShareOrigin 拼接")
	}
	if !strings.Contains(script, "publicShareOrigin() + state.share.path") {
		t.Fatal("普通分享链接应使用 publicShareOrigin 拼接")
	}
}

// TestOrigin28BackendShareOriginStrict 验证工作台公开分享源仅接受空值或与 location.origin 精确同源。
func TestOrigin28BackendShareOriginStrict(t *testing.T) {
	script := string(studioJS)
	for _, want := range []string{
		"parsed.origin !== location.origin",
		"return parsed.origin",
		"var legacyHost = hostOf(state.backend.host)",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("公开分享源同源收敛缺少约定 %q", want)
		}
	}
}
