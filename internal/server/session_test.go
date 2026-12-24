package server

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sessionLogin 发起登录请求并返回响应与可选 Cookie。
func sessionLogin(t *testing.T, s *Server, key string, remember bool) (*httptest.ResponseRecorder, *http.Cookie) {
	t.Helper()
	body := `{"key":"` + key + `","remember":` + strconv.FormatBool(remember) + `}`
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(body))
	req.Host = adminSite
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	cookies := w.Result().Cookies()
	if len(cookies) == 0 {
		return w, nil
	}
	return w, cookies[0]
}

// sessionGet 携带可选 Cookie 或 Bearer 令牌访问私有 API。
func sessionGet(t *testing.T, s *Server, path, bearer string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Host = adminSite
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// TestSessionLoginRememberAndCookieAttributes 验证登录、30 天持久化与 Cookie 属性。
func TestSessionLoginRememberAndCookieAttributes(t *testing.T) {
	s := openApp(t, managerConfig(t))
	w, cookie := sessionLogin(t, s, managerTestKey, true)
	if w.Code != 200 {
		t.Fatalf("login status=%d body=%s", w.Code, w.Body.String())
	}
	var payload struct {
		OK   bool   `json:"ok"`
		Role string `json:"role"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil || !payload.OK || payload.Role != "main" {
		t.Fatalf("unexpected login body: %s", w.Body.String())
	}
	if cookie == nil || cookie.Name != sessionCookieName || cookie.Value == "" {
		t.Fatalf("missing session cookie")
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("unsafe cookie attributes: %+v", cookie)
	}
	if cookie.MaxAge != 30*86400 || cookie.Secure {
		t.Fatalf("remember cookie maxage=%d secure=%v", cookie.MaxAge, cookie.Secure)
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(strings.Split(cookie.Value, ".")[0])
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(rawPayload), "|")
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if len(parts) != 2 || parts[0] != "main" || err != nil {
		t.Fatalf("bad payload %q", rawPayload)
	}
	delta := time.Until(time.Unix(exp, 0))
	if delta < 30*24*time.Hour-time.Minute || delta > 30*24*time.Hour+time.Minute {
		t.Fatalf("unexpected expiry delta %v", delta)
	}
	if got := sessionGet(t, s, "/api/v1/spaces", "", cookie); got.Code != 200 {
		t.Fatalf("cookie auth status=%d body=%s", got.Code, got.Body.String())
	}
}

// TestSessionBrowserCookieAndHTTPS 验证会话级 Cookie 与 HTTPS Secure 属性。
func TestSessionBrowserCookieAndHTTPS(t *testing.T) {
	s := openApp(t, managerConfig(t))
	_, cookie := sessionLogin(t, s, managerTestKey, false)
	if cookie == nil || cookie.MaxAge != 0 || cookie.Secure {
		t.Fatalf("browser cookie wrong: %+v", cookie)
	}
	body := `{"key":"` + managerTestKey + `","remember":false}`
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(body))
	req.Host = adminSite
	req.TLS = &tls.ConnectionState{}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || !cookies[0].Secure {
		t.Fatalf("TLS login status=%d cookies=%+v", w.Code, cookies)
	}
	req = httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(body))
	req.Host = adminSite
	req.Header.Set("X-Forwarded-Proto", "https")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	cookies = w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || !cookies[0].Secure {
		t.Fatalf("forwarded https login status=%d cookies=%+v", w.Code, cookies)
	}
}

// TestSessionSubstoreRoleAndSeparation 验证主/子密钥角色区分与跨角色隔离。
func TestSessionSubstoreRoleAndSeparation(t *testing.T) {
	s := openApp(t, managerConfig(t))
	w, subCookie := sessionLogin(t, s, altKey, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"role":"substore"`) {
		t.Fatalf("substore login status=%d body=%s", w.Code, w.Body.String())
	}
	if got := sessionGet(t, s, "/api/v1/files", "", subCookie); got.Code != 200 {
		t.Fatalf("substore cookie status=%d body=%s", got.Code, got.Body.String())
	}
	if got := sessionGet(t, s, "/api/v1/spaces", "", subCookie); got.Code == 200 {
		t.Fatalf("substore cookie unexpectedly accessed main spaces")
	}
	_, mainCookie := sessionLogin(t, s, managerTestKey, true)
	req := httptest.NewRequest("GET", "/api/v1/files", nil)
	req.Host = adminSite
	req.Header.Set("X-Stepout-Space", "substore")
	req.AddCookie(mainCookie)
	got := httptest.NewRecorder()
	s.ServeHTTP(got, req)
	if got.Code != 200 {
		t.Fatalf("main cookie space switch status=%d", got.Code)
	}
	w, _ = sessionLogin(t, s, "wrong-key-000000000000000000000000000", true)
	if w.Code != 401 {
		t.Fatalf("wrong key status=%d", w.Code)
	}
}

// TestSessionOriginAndMethods 验证同源 Origin 校验与方法限制。
func TestSessionOriginAndMethods(t *testing.T) {
	s := openApp(t, managerConfig(t))
	body := `{"key":"` + managerTestKey + `","remember":true}`
	send := func(method, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/auth/login", strings.NewReader(body))
		req.Host = adminSite
		req.Header.Set("X-Forwarded-Proto", "https")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}
	if w := send("POST", "https://stepout.woyin.me"); w.Code != 200 {
		t.Fatalf("same origin status=%d body=%s", w.Code, w.Body.String())
	}
	if w := send("POST", "https://evil.example"); w.Code != 403 {
		t.Fatalf("cross origin status=%d", w.Code)
	}
	if w := send("POST", "http://stepout.woyin.me"); w.Code != 403 {
		t.Fatalf("scheme mismatch status=%d", w.Code)
	}
	if w := send("GET", ""); w.Code != 405 {
		t.Fatalf("login method status=%d", w.Code)
	}
}

// TestSessionTamperExpiryLogout 验证篡改、过期拒绝与退出清除。
func TestSessionTamperExpiryLogout(t *testing.T) {
	s := openApp(t, managerConfig(t))
	_, cookie := sessionLogin(t, s, managerTestKey, true)
	last := cookie.Value[len(cookie.Value)-1]
	repl := byte('A')
	if last == 'A' {
		repl = 'B'
	}
	tampered := &http.Cookie{Name: cookie.Name, Value: cookie.Value[:len(cookie.Value)-1] + string(repl)}
	if got := sessionGet(t, s, "/api/v1/spaces", "", tampered); got.Code != 401 {
		t.Fatalf("tampered cookie status=%d", got.Code)
	}
	expired := signSessionToken(managerTestKey, sessionRoleMain, time.Now().Add(-time.Minute).Unix())
	if got := sessionGet(t, s, "/api/v1/spaces", "", &http.Cookie{Name: sessionCookieName, Value: expired}); got.Code != 401 {
		t.Fatalf("expired cookie status=%d", got.Code)
	}
	req := httptest.NewRequest("POST", "/api/v1/auth/logout", nil)
	req.Host = adminSite
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 204 {
		t.Fatalf("logout status=%d", w.Code)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].MaxAge != -1 || cookies[0].Value != "" {
		t.Fatalf("logout cookie=%+v", cookies)
	}
}

// TestSessionReuseAfterRestartAndRotation 验证重启复用与密钥轮换失效。
func TestSessionReuseAfterRestartAndRotation(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	_, mainCookie := sessionLogin(t, s, managerTestKey, true)
	_, subCookie := sessionLogin(t, s, altKey, true)
	s.Shutdown(context.Background())

	cfg2 := managerConfig(t)
	cfg2.ManagerDataDir = cfg.ManagerDataDir
	cfg2.CacheDir = cfg.CacheDir
	cfg2.ManagerBackendKey = cfg.ManagerBackendKey
	s2 := openApp(t, cfg2)
	if got := sessionGet(t, s2, "/api/v1/spaces", "", mainCookie); got.Code != 200 {
		t.Fatalf("main cookie after restart status=%d", got.Code)
	}
	if got := sessionGet(t, s2, "/api/v1/files", "", subCookie); got.Code != 200 {
		t.Fatalf("substore cookie after restart status=%d", got.Code)
	}
	req := httptest.NewRequest("PUT", "/api/v1/spaces/substore", strings.NewReader(`{"rotate":true}`))
	req.Host = adminSite
	req.Header.Set("Authorization", "Bearer "+managerTestKey)
	w := httptest.NewRecorder()
	s2.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("rotate status=%d body=%s", w.Code, w.Body.String())
	}
	if got := sessionGet(t, s2, "/api/v1/files", "", subCookie); got.Code != 401 {
		t.Fatalf("rotated substore cookie status=%d", got.Code)
	}
	if got := sessionGet(t, s2, "/api/v1/spaces", "", mainCookie); got.Code != 200 {
		t.Fatalf("main cookie after substore rotation status=%d", got.Code)
	}
}

// TestSessionBearerCompatibility 验证 Authorization Bearer 优先且完全兼容。
func TestSessionBearerCompatibility(t *testing.T) {
	s := openApp(t, managerConfig(t))
	if got := sessionGet(t, s, "/api/v1/spaces", managerTestKey, nil); got.Code != 200 {
		t.Fatalf("main bearer status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/files", altKey, nil); got.Code != 200 {
		t.Fatalf("substore bearer status=%d body=%s", got.Code, got.Body.String())
	}
	_, cookie := sessionLogin(t, s, managerTestKey, true)
	req := httptest.NewRequest("GET", "/api/v1/spaces", nil)
	req.Host = adminSite
	req.Header.Set("Authorization", "Bearer bad")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatalf("invalid bearer should not fallback to cookie, status=%d", w.Code)
	}
}
