package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// backendDo 发送带管理域主机、主密钥与可选请求头的 Backend 接口请求。
func backendDo(t *testing.T, s *Server, method, path, bearer, origin, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = adminSite
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if origin != "" {
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// backendDecode 解析 Backend 接口裸 JSON 响应。
func backendDecode(t *testing.T, w *httptest.ResponseRecorder) backendPayload {
	t.Helper()
	var out backendPayload
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode backend body=%s err=%v", w.Body.String(), err)
	}
	return out
}

// TestBackendGetRotateAndNoSecretLeak 验证 Backend 凭据读取、热轮换持久化、旧密钥失效与主密钥不泄露。
func TestBackendGetRotateAndNoSecretLeak(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	id := scopedCreateResource(t, s, managerTestKey, "subscriptions", "backend-sub", "trojan://pass@a.example:443#alpha")
	origin := "https://" + adminSite
	got := backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, origin, "")
	if got.Code != http.StatusOK {
		t.Fatalf("get backend status=%d body=%s", got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), managerTestKey) {
		t.Fatalf("backend response leaked main key: %s", got.Body.String())
	}
	if got.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(got.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("backend response headers wrong: %v", got.Header())
	}
	payload := backendDecode(t, got)
	if payload.Host != subSite || payload.Key != altKey || !payload.Enabled || payload.PublicOrigin != "" {
		t.Fatalf("unexpected backend payload: %+v", payload)
	}

	rotate := backendDo(t, s, http.MethodPut, "/api/v1/backend", managerTestKey, origin, `{"rotate":true}`)
	if rotate.Code != http.StatusOK {
		t.Fatalf("rotate status=%d body=%s", rotate.Code, rotate.Body.String())
	}
	if strings.Contains(rotate.Body.String(), managerTestKey) {
		t.Fatalf("rotate response leaked main key: %s", rotate.Body.String())
	}
	rotated := backendDecode(t, rotate)
	if len(rotated.Key) != 48 || rotated.Key == altKey || rotated.Key == managerTestKey || !rotated.Enabled || rotated.Host != subSite {
		t.Fatalf("bad rotated payload: %+v", rotated)
	}
	if strings.Trim(rotated.Key, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		t.Fatalf("rotated key not URL-safe: %q", rotated.Key)
	}
	info, err := os.Stat(filepath.Join(cfg.ManagerDataDir, "stepout-spaces.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("spaces file mode err=%v mode=%v", err, info)
	}
	raw, err := os.ReadFile(filepath.Join(cfg.ManagerDataDir, "stepout-spaces.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), managerTestKey) || !strings.Contains(string(raw), rotated.Key) {
		t.Fatalf("spaces file content unexpected: %s", raw)
	}
	// 旧密钥在旧域立即失效，新密钥可继续访问旧业务 API，且轮换不切换存储。
	if w := shortRequest(t, s, subSite, http.MethodGet, "/"+altKey+"/api/files", "", ""); w.Code == http.StatusOK {
		t.Fatal("old legacy key still accepted")
	}
	if w := shortRequest(t, s, subSite, http.MethodGet, "/"+rotated.Key+"/api/files", "", ""); w.Code != http.StatusOK {
		t.Fatalf("rotated key compat status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions", managerTestKey, "", "", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), id) {
		t.Fatalf("store lost after rotation status=%d body=%s", w.Code, w.Body.String())
	}
	_, cookie := sessionLogin(t, s, managerTestKey, true)
	if cookie == nil {
		t.Fatal("main session missing")
	}
	if w := sessionGet(t, s, "/api/v1/subscriptions", "", cookie); w.Code != http.StatusOK {
		t.Fatalf("main session affected by backend rotation status=%d", w.Code)
	}
	// 重启后从磁盘恢复轮换结果，响应仍不包含主密钥。
	s.Shutdown(context.Background())
	cfg2 := managerConfig(t)
	cfg2.CacheDir = cfg.CacheDir
	cfg2.ManagerDataDir = cfg.ManagerDataDir
	cfg2.ManagerBackendKey = managerTestKey
	reloaded := openApp(t, cfg2)
	after := backendDo(t, reloaded, http.MethodGet, "/api/v1/backend", managerTestKey, origin, "")
	if after.Code != http.StatusOK || strings.Contains(after.Body.String(), managerTestKey) {
		t.Fatalf("reloaded backend status=%d body=%s", after.Code, after.Body.String())
	}
	if got := backendDecode(t, after); got.Key != rotated.Key || got.Host != subSite {
		t.Fatalf("rotated settings not restored: %+v", got)
	}
	// 自定义密钥与公开分享源可显式更新并规范化。
	custom := "custom-backend-key-0123456789abcdefghij"
	trustedOrigin := "https://" + adminSite
	explicit := backendDo(t, reloaded, http.MethodPut, "/api/v1/backend", managerTestKey, origin,
		`{"key":"`+custom+`","publicOrigin":"`+trustedOrigin+`"}`)
	if explicit.Code != http.StatusOK {
		t.Fatalf("explicit update status=%d body=%s", explicit.Code, explicit.Body.String())
	}
	if got := backendDecode(t, explicit); got.Key != custom || got.PublicOrigin != trustedOrigin || got.Host != subSite {
		t.Fatalf("explicit payload mismatch: %+v", got)
	}
}

// TestBackendAuthOriginMethodAndValidation 验证 Backend 接口的鉴权、同源、方法与输入校验。
func TestBackendAuthOriginMethodAndValidation(t *testing.T) {
	s := openApp(t, managerConfig(t))
	origin := "https://" + adminSite
	if w := backendDo(t, s, http.MethodGet, "/api/v1/backend", "", origin, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth get status=%d", w.Code)
	}
	if w := backendDo(t, s, http.MethodPut, "/api/v1/backend", "", origin, `{"rotate":true}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth put status=%d", w.Code)
	}
	if w := backendDo(t, s, http.MethodGet, "/api/v1/backend", altKey, origin, ""); w.Code == http.StatusOK {
		t.Fatalf("legacy key get status=%d", w.Code)
	}
	if w := backendDo(t, s, http.MethodPut, "/api/v1/backend", altKey, origin, `{"rotate":true}`); w.Code == http.StatusOK {
		t.Fatalf("legacy key put status=%d", w.Code)
	}
	if w := backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, "https://evil.example", ""); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin get status=%d", w.Code)
	}
	if w := backendDo(t, s, http.MethodPut, "/api/v1/backend", managerTestKey, "https://evil.example", `{"rotate":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin put status=%d", w.Code)
	}
	post := backendDo(t, s, http.MethodPost, "/api/v1/backend", managerTestKey, origin, "{}")
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET, PUT" {
		t.Fatalf("post backend status=%d allow=%q", post.Code, post.Header().Get("Allow"))
	}
	if w := backendDo(t, s, http.MethodGet, "/api/v1/backend/", managerTestKey, origin, ""); w.Code != http.StatusNotFound {
		t.Fatalf("nested backend path status=%d", w.Code)
	}
	badBodies := []string{
		`{"key":"short"}`,
		`{"key":"` + managerTestKey + `"}`,
		`{"key":"bad key with spaces 123456789012345678901234"}`,
		`{"host":"` + adminSite + `"}`,
		`{"rotate":true,"key":"custom-backend-key-0123456789abcdefghij"}`,
		`{"unknown":true}`,
		`{}`,
		`{bad`,
		`{"publicOrigin":"https://share.example"}`,
		`{"publicOrigin":"https://share.example/path"}`,
		`{"publicOrigin":"ftp://share.example"}`,
		`{"publicOrigin":"https://user@share.example"}`,
		`{"publicOrigin":"https://` + hubSite + `"}`,
		`{"publicOrigin":"https://` + subSite + `"}`,
	}
	for _, body := range badBodies {
		if w := backendDo(t, s, http.MethodPut, "/api/v1/backend", managerTestKey, origin, body); w.Code != http.StatusBadRequest {
			t.Fatalf("bad body=%s status=%d want 400", body, w.Code)
		}
	}
	// 校验失败不得改变已生效的 Backend 凭据。
	if got := backendDecode(t, backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, origin, "")); got.Key != altKey || got.Host != subSite {
		t.Fatalf("failed update changed backend state: %+v", got)
	}
}

// TestBackendPublicOriginEnvFallback 验证未持久化公开分享源时回退受控环境变量并拒绝非法值。
func TestBackendPublicOriginEnvFallback(t *testing.T) {
	trusted := "https://" + adminSite
	t.Setenv(backendPublicOriginEnv, trusted)
	s := openApp(t, managerConfig(t))
	got := backendDecode(t, backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, "", ""))
	if got.PublicOrigin != trusted {
		t.Fatalf("env public origin not applied: %+v", got)
	}
	t.Setenv(backendPublicOriginEnv, "https://public.example/invalid")
	s2 := openApp(t, managerConfig(t))
	got2 := backendDecode(t, backendDo(t, s2, http.MethodGet, "/api/v1/backend", managerTestKey, "", ""))
	if got2.PublicOrigin != "" {
		t.Fatalf("invalid env public origin accepted: %+v", got2)
	}
	t.Setenv(backendPublicOriginEnv, "https://public.example")
	s3 := openApp(t, managerConfig(t))
	got3 := backendDecode(t, backendDo(t, s3, http.MethodGet, "/api/v1/backend", managerTestKey, "", ""))
	if got3.PublicOrigin != "" {
		t.Fatalf("unrelated env public origin accepted: %+v", got3)
	}
}

// TestBackendSettingsDiskOverrideAndValidation 验证旧磁盘设置优先读取且非法持久化配置拒绝启动。
func TestBackendSettingsDiskOverrideAndValidation(t *testing.T) {
	cfg := managerConfig(t)
	if err := os.MkdirAll(cfg.ManagerDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	savedKey := "disk-backend-key-0123456789abcdefghijklmno"
	trusted := "https://" + adminSite
	file := `{"subStoreKey":"` + savedKey + `","subStoreHost":"` + subSite + `","publicOrigin":"` + trusted + `"}`
	if err := os.WriteFile(filepath.Join(cfg.ManagerDataDir, "stepout-spaces.json"), []byte(file), 0600); err != nil {
		t.Fatal(err)
	}
	s := openApp(t, cfg)
	got := backendDecode(t, backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, "", ""))
	if got.Key != savedKey || got.Host != subSite || got.PublicOrigin != trusted || !got.Enabled {
		t.Fatalf("disk settings not preferred: %+v", got)
	}
	if w := shortRequest(t, s, subSite, http.MethodGet, "/"+savedKey+"/api/files", "", ""); w.Code != http.StatusOK {
		t.Fatalf("disk key compat status=%d", w.Code)
	}

	badKeyCfg := managerConfig(t)
	if err := os.MkdirAll(badKeyCfg.ManagerDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badKeyCfg.ManagerDataDir, "stepout-spaces.json"),
		[]byte(`{"subStoreKey":"short","subStoreHost":"`+subSite+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if srv := New(badKeyCfg); srv.startupErr == nil {
		srv.Shutdown(context.Background())
		t.Fatal("weak legacy key accepted at startup")
	}

	sameHostCfg := managerConfig(t)
	sameHostCfg.StudioHost = adminSite
	if err := os.MkdirAll(sameHostCfg.ManagerDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sameHostCfg.ManagerDataDir, "stepout-spaces.json"),
		[]byte(`{"subStoreKey":"`+savedKey+`","subStoreHost":"`+adminSite+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if srv := New(sameHostCfg); srv.startupErr == nil {
		srv.Shutdown(context.Background())
		t.Fatal("legacy host equal to studio host accepted at startup")
	}
}
