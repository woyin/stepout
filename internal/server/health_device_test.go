package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// hdDo 发送带自定义主机、令牌与额外请求头的真实服务器请求。
func hdDo(t *testing.T, s *Server, method, path, bearer string, headers map[string]string, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = adminSite
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// hdIssueDevice 通过真实管理端点签发设备并解析一次性令牌。
func hdIssueDevice(t *testing.T, s *Server, bearer string, headers map[string]string, name string) (string, string) {
	t.Helper()
	rec := hdDo(t, s, http.MethodPost, "/api/v1/health-devices", bearer, headers, `{"name":"`+name+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("issue device: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ID == "" || out.Token == "" {
		t.Fatalf("decode issue: %v %s", err, rec.Body.String())
	}
	return out.ID, out.Token
}

// hdViews 解析设备健康列表响应。
func hdViews(t *testing.T, rec *httptest.ResponseRecorder) []struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Checks int    `json:"checks"`
} {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("list devices: %d %s", rec.Code, rec.Body.String())
	}
	var out []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Checks int    `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode list: %v %s", err, rec.Body.String())
	}
	return out
}

// TestHealthDeviceServerLifecycleAndSingleStore 验证单一设备存储下的签发、上报、查看、撤销与凭据隔离。
func TestHealthDeviceServerLifecycleAndSingleStore(t *testing.T) {
	s := openApp(t, managerConfig(t))
	if rec := hdDo(t, s, http.MethodGet, "/api/v1/health-devices", "", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth admin list must be 401: %d %s", rec.Code, rec.Body.String())
	}
	id, token := hdIssueDevice(t, s, managerTestKey, nil, "laptop")
	views := hdViews(t, hdDo(t, s, http.MethodGet, "/api/v1/health-devices", managerTestKey, nil, ""))
	if len(views) != 1 || views[0].ID != id || views[0].Name != "laptop" {
		t.Fatalf("unexpected single store list: %+v", views)
	}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", token, nil, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusOK {
		t.Fatalf("device report: %d %s", rec.Code, rec.Body.String())
	}
	if got := hdViews(t, hdDo(t, s, http.MethodGet, "/api/v1/health-devices", managerTestKey, nil, "")); got[0].Checks != 1 {
		t.Fatalf("checks not recorded: %+v", got)
	}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", managerTestKey, nil, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("admin bearer must not replace device token: %d %s", rec.Code, rec.Body.String())
	}
	login := hdDo(t, s, http.MethodPost, "/api/v1/auth/login", "", nil, `{"key":"`+managerTestKey+`"}`)
	if login.Code != http.StatusOK {
		t.Fatalf("login: %d %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	cookieHeader := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", "", cookieHeader, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session cookie must not replace device token: %d %s", rec.Code, rec.Body.String())
	}
	subHeaders := map[string]string{"X-Stepout-Space": "substore"}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-devices", managerTestKey, subHeaders, `{"name":"sub-device"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("space header must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", token, subHeaders, `{"ok":true,"latencyMs":5}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("space header report must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	secondID, secondToken := hdIssueDevice(t, s, managerTestKey, nil, "tablet")
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", secondToken, nil, `{"ok":true,"latencyMs":5}`); rec.Code != http.StatusOK {
		t.Fatalf("second device report: %d %s", rec.Code, rec.Body.String())
	}
	all := hdViews(t, hdDo(t, s, http.MethodGet, "/api/v1/health-devices", managerTestKey, nil, ""))
	seen := map[string]bool{}
	for _, view := range all {
		seen[view.ID] = true
	}
	if len(all) != 2 || !seen[id] || !seen[secondID] {
		t.Fatalf("single store device list mismatch: %+v", all)
	}
	if rec := hdDo(t, s, http.MethodDelete, "/api/v1/health-devices/"+id, managerTestKey, nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", token, nil, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token must fail: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", secondToken, nil, `{"ok":true,"latencyMs":5}`); rec.Code != http.StatusOK {
		t.Fatalf("unrelated device token affected: %d %s", rec.Code, rec.Body.String())
	}
}

// TestHealthDeviceServerRateLimit 验证设备上报限流返回 429 与 Retry-After。
func TestHealthDeviceServerRateLimit(t *testing.T) {
	s := openApp(t, managerConfig(t))
	_, token := hdIssueDevice(t, s, managerTestKey, nil, "phone")
	limited := false
	for i := 0; i < 25; i++ {
		rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", token, nil, `{"ok":true,"latencyMs":10}`)
		if rec.Code == http.StatusTooManyRequests {
			if rec.Header().Get("Retry-After") == "" {
				t.Fatal("missing Retry-After")
			}
			limited = true
			break
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("report %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if !limited {
		t.Fatal("expected 429 within 25 reports")
	}
}

// TestHealthDeviceServerRejectsAmbiguousAndCrossOrigin 验证歧义路径、重复头、跨域与错误方法。
func TestHealthDeviceServerRejectsAmbiguousAndCrossOrigin(t *testing.T) {
	s := openApp(t, managerConfig(t))
	_, token := hdIssueDevice(t, s, managerTestKey, nil, "box")
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-devices", managerTestKey, map[string]string{"Origin": "http://evil.example"}, `{"name":"x"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin admin must be 403: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hdDo(t, s, http.MethodGet, "/api/v1/health-devices?x=1", managerTestKey, nil, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("query string must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/v1/health-devices/", "/api/v1/health-devices/a/b", "/api/v1/health-devices/a?b=1"} {
		if rec := hdDo(t, s, http.MethodGet, path, managerTestKey, nil, ""); rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("ambiguous path %q must be rejected: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	dupAuth := httptest.NewRequest(http.MethodGet, "/api/v1/health-devices", nil)
	dupAuth.Host = adminSite
	dupAuth.Header.Add("Authorization", "Bearer "+managerTestKey)
	dupAuth.Header.Add("Authorization", "Bearer "+managerTestKey)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, dupAuth)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate authorization must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/health-report", strings.NewReader(`{"ok":true,"latencyMs":10}`))
	req.Host = adminSite
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Add("X-Stepout-Space", "substore")
	req.Header.Add("X-Stepout-Space", "substore")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate space header must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", token, map[string]string{"X-Stepout-Space": "other"}, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown space must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hdDo(t, s, http.MethodGet, "/api/v1/health-report", token, nil, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET report must be 405: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-report", "", nil, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing device token must be 401: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hdDo(t, s, http.MethodPost, "/api/v1/health-devices", "", nil, `{"name":"x"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth admin create must be 401: %d %s", rec.Code, rec.Body.String())
	}
}
