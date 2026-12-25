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

// origin28JSON 将对象编码为 JSON 字符串供请求体使用。
func origin28JSON(v any) (string, error) {
	raw, err := json.Marshal(v)
	return string(raw), err
}

// origin28LocalServer 启动使用本机回环管理域的统一服务端，验证本地 HTTP 同源可用。
func origin28LocalServer(t *testing.T, studioHost, legacyHost, hubHost string) *Server {
	t.Helper()
	cfg := managerConfig(t)
	cfg.ManagerConcurrency = 1
	cfg.MaxConcurrentConversions = 1
	cfg.SubStoreKey = altKey
	cfg.StudioHost = studioHost
	cfg.SubStoreHost = legacyHost
	cfg.HubHost = hubHost
	srv := New(cfg)
	if srv.startupErr != nil {
		t.Fatal(srv.startupErr)
	}
	t.Cleanup(func() { srv.Shutdown(context.Background()) })
	return srv
}

// origin28Do 发送带指定 Host、Origin 与转发头的 Backend 接口请求。
func origin28Do(t *testing.T, s *Server, host, method, body, origin string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/backend", strings.NewReader(body))
	req.Host = host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+managerTestKey)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// TestOrigin28PublicOriginStrictWorkbench 验证 publicOrigin 仅允许空值或精确可信工作台同源，并拒绝其他域与畸形值。
func TestOrigin28PublicOriginStrictWorkbench(t *testing.T) {
	cfg := managerConfig(t)
	cfg.SubStoreKey = altKey
	cfg.StudioHost = adminSite
	cfg.SubStoreHost = subSite
	cfg.HubHost = hubSite
	s := openApp(t, cfg)
	origin := "https://" + adminSite
	trusted := "https://" + adminSite

	for _, raw := range []string{trusted, trusted + "/"} {
		w := backendDo(t, s, http.MethodPut, "/api/v1/backend", managerTestKey, origin, `{"publicOrigin":"`+raw+`"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("trusted publicOrigin %q status=%d body=%s", raw, w.Code, w.Body.String())
		}
		if got := backendDecode(t, w); got.PublicOrigin != trusted {
			t.Fatalf("trusted publicOrigin normalized=%q want %q", got.PublicOrigin, trusted)
		}
	}
	badOrigins := []string{
		"https://" + hubSite,
		"https://" + subSite,
		"https://share.example",
		"http://" + adminSite,
		"https://evil@" + adminSite,
		trusted + "/path",
		trusted + "?x=1",
		trusted + "#frag",
		"ftp://" + adminSite,
		"https://" + adminSite + ":8443",
		" https://" + adminSite,
		"https://" + adminSite + "/\n",
	}
	for _, raw := range badOrigins {
		body, _ := origin28JSON(map[string]string{"publicOrigin": raw})
		if w := backendDo(t, s, http.MethodPut, "/api/v1/backend", managerTestKey, origin, body); w.Code != http.StatusBadRequest {
			t.Fatalf("bad publicOrigin %q status=%d want 400 body=%s", raw, w.Code, w.Body.String())
		}
	}
	if w := backendDo(t, s, http.MethodPut, "/api/v1/backend", managerTestKey, origin, `{"publicOrigin":""}`); w.Code != http.StatusOK {
		t.Fatalf("clear publicOrigin status=%d body=%s", w.Code, w.Body.String())
	} else if got := backendDecode(t, w); got.PublicOrigin != "" {
		t.Fatalf("cleared publicOrigin=%q want empty", got.PublicOrigin)
	}
	// 伪造转发头不能把 publicOrigin 放宽到无关域。
	forged := origin28Do(t, s, adminSite, http.MethodPut, `{"publicOrigin":"https://evil.example"}`, origin,
		map[string]string{"X-Forwarded-Host": "evil.example", "X-Forwarded-Proto": "https"})
	if forged.Code != http.StatusBadRequest {
		t.Fatalf("forged forwarded headers status=%d want 400 body=%s", forged.Code, forged.Body.String())
	}
}

// TestOrigin28PublicOriginLoopbackHTTP 验证回环管理域下允许本地 HTTP 同源并拒绝其他本地来源。
func TestOrigin28PublicOriginLoopbackHTTP(t *testing.T) {
	s := origin28LocalServer(t, "localhost:9100", "substore.localhost:9100", "hub.localhost:9100")
	origin := "http://localhost:9100"
	w := origin28Do(t, s, "localhost:9100", http.MethodPut, `{"publicOrigin":"http://localhost:9100"}`, origin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("loopback http origin status=%d body=%s", w.Code, w.Body.String())
	}
	if got := backendDecode(t, w); got.PublicOrigin != origin {
		t.Fatalf("loopback origin=%q want %q", got.PublicOrigin, origin)
	}
	for _, bad := range []string{"https://localhost:9100", "http://localhost:9101", "http://substore.localhost:9100"} {
		body, _ := origin28JSON(map[string]string{"publicOrigin": bad})
		w := origin28Do(t, s, "localhost:9100", http.MethodPut, body, origin, nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("loopback bad origin %q status=%d want 400 body=%s", bad, w.Code, w.Body.String())
		}
	}
}

// TestOrigin28BackendHostRejectsHubAndStudio 验证旧 API host 更新与启动都拒绝 Hub 域和管理域。
func TestOrigin28BackendHostRejectsHubAndStudio(t *testing.T) {
	cfg := managerConfig(t)
	cfg.HubHost = hubSite
	s := openApp(t, cfg)
	origin := "https://" + adminSite
	badHosts := []string{hubSite, adminSite, "https://" + subSite, subSite + "/path", "user@" + subSite, "evil.example:bad:port"}
	for _, host := range badHosts {
		body, _ := origin28JSON(map[string]string{"host": host})
		if w := backendDo(t, s, http.MethodPut, "/api/v1/backend", managerTestKey, origin, body); w.Code != http.StatusBadRequest {
			t.Fatalf("bad backend host %q status=%d want 400 body=%s", host, w.Code, w.Body.String())
		}
	}
	if got := backendDecode(t, backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, origin, "")); got.Host != subSite {
		t.Fatalf("failed host update changed state: %+v", got)
	}
	conflictCfg := managerConfig(t)
	conflictCfg.ManagerConcurrency = 1
	conflictCfg.MaxConcurrentConversions = 1
	conflictCfg.SubStoreKey = altKey
	conflictCfg.StudioHost = adminSite
	conflictCfg.SubStoreHost = hubSite
	conflictCfg.HubHost = hubSite
	bad := New(conflictCfg)
	if bad.startupErr == nil {
		bad.Shutdown(context.Background())
		t.Fatal("legacy host equal to hub host accepted at startup")
	}
}

// TestOrigin28SettingsValidationAndPersistence 验证合法旧配置兼容、非法 publicOrigin 回退空且失败更新不落盘。
func TestOrigin28SettingsValidationAndPersistence(t *testing.T) {
	cfg := managerConfig(t)
	if err := os.MkdirAll(cfg.ManagerDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	savedKey := "disk-backend-key-0123456789abcdefghijklmno"
	trusted := "https://" + adminSite
	valid := `{"subStoreKey":"` + savedKey + `","subStoreHost":"` + subSite + `","publicOrigin":"` + trusted + `"}`
	path := filepath.Join(cfg.ManagerDataDir, "stepout-spaces.json")
	if err := os.WriteFile(path, []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	s := openApp(t, cfg)
	got := backendDecode(t, backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, "", ""))
	if got.Key != savedKey || got.PublicOrigin != trusted {
		t.Fatalf("valid legacy config not preserved: %+v", got)
	}
	// 非法历史 publicOrigin 不阻止启动，但必须回退为空。
	invalidCfg := managerConfig(t)
	if err := os.MkdirAll(invalidCfg.ManagerDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	invalid := `{"subStoreKey":"` + savedKey + `","subStoreHost":"` + subSite + `","publicOrigin":"https://share.example"}`
	if err := os.WriteFile(filepath.Join(invalidCfg.ManagerDataDir, "stepout-spaces.json"), []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	s2 := openApp(t, invalidCfg)
	if got := backendDecode(t, backendDo(t, s2, http.MethodGet, "/api/v1/backend", managerTestKey, "", "")); got.PublicOrigin != "" {
		t.Fatalf("invalid stored publicOrigin not rejected: %+v", got)
	}
	// 校验失败不得改写内存状态或已落盘配置。
	origin := "https://" + adminSite
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stateBefore := backendDecode(t, backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, origin, ""))
	bad := backendDo(t, s, http.MethodPut, "/api/v1/backend", managerTestKey, origin,
		`{"key":"custom-backend-key-0123456789abcdefghij","host":"`+subSite+`","publicOrigin":"https://share.example"}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid mixed update status=%d want 400 body=%s", bad.Code, bad.Body.String())
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("failed update changed disk settings before=%s after=%s", before, after)
	}
	stateAfter := backendDecode(t, backendDo(t, s, http.MethodGet, "/api/v1/backend", managerTestKey, origin, ""))
	if stateBefore.Key != stateAfter.Key || stateBefore.Host != stateAfter.Host || stateBefore.PublicOrigin != stateAfter.PublicOrigin {
		t.Fatalf("failed update changed memory state before=%+v after=%+v", stateBefore, stateAfter)
	}
}
