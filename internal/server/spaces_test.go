package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spacesRequest 发送带主管理密钥和可选空间头的 JSON 请求。
func spacesRequest(t *testing.T, s *Server, method, path, body, space string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = adminSite
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+managerTestKey)
	if space != "" {
		req.Header.Set("X-Stepout-Space", space)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// TestStepoutSpacesGetAndRotate 验证空间查询、密钥轮换、旧密钥失效与文件持久化。
func TestStepoutSpacesGetAndRotate(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	w := spacesRequest(t, s, "GET", "/api/v1/spaces", "", "")
	if w.Code != 200 {
		t.Fatalf("get spaces status=%d body=%s", w.Code, w.Body.String())
	}
	var got struct {
		Main struct {
			Host           string `json:"host"`
			BackendURLPath string `json:"backendUrlPath"`
		} `json:"main"`
		Substore struct {
			Enabled        bool   `json:"enabled"`
			Host           string `json:"host"`
			Key            string `json:"key"`
			BackendURLPath string `json:"backendUrlPath"`
		} `json:"substore"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Main.Host != adminSite || got.Main.BackendURLPath != "/"+managerTestKey+"/api" ||
		!got.Substore.Enabled || got.Substore.Key != altKey || got.Substore.Host != subSite ||
		got.Substore.BackendURLPath != "/"+altKey+"/api" {
		t.Fatalf("unexpected spaces: %s", w.Body.String())
	}
	w = spacesRequest(t, s, "PUT", "/api/v1/spaces/substore", `{"rotate":true}`, "")
	if w.Code != 200 {
		t.Fatalf("rotate status=%d body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	rotatedKey := got.Substore.Key
	if len(rotatedKey) != 48 || rotatedKey == altKey || rotatedKey == managerTestKey {
		t.Fatalf("bad rotated key: %q", rotatedKey)
	}
	if strings.Trim(rotatedKey, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		t.Fatalf("rotated key not URL-safe: %q", rotatedKey)
	}
	info, err := os.Stat(filepath.Join(cfg.ManagerDataDir, "stepout-spaces.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("spaces file mode err=%v mode=%v", err, info)
	}
	// 旧子站密钥失效，新密钥可通过空间头访问子站接口。
	req := httptest.NewRequest("GET", "/api/v1/files", nil)
	req.Host = adminSite
	req.Header.Set("Authorization", "Bearer "+altKey)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("old key status=%d", rec.Code)
	}
	rec = spacesRequest(t, s, "GET", "/api/v1/files", "", "substore")
	if rec.Code != 200 {
		t.Fatalf("space header status=%d body=%s", rec.Code, rec.Body.String())
	}
	s.Shutdown(context.Background())
	// 重启后从文件恢复轮换后的密钥和主机。
	cfg2 := managerConfig(t)
	cfg2.CacheDir = cfg.CacheDir
	cfg2.ManagerDataDir = cfg.ManagerDataDir
	cfg2.ManagerBackendKey = managerTestKey
	cfg2.SubStoreKey = altKey
	cfg2.StudioHost = adminSite
	cfg2.SubStoreHost = subSite
	reloaded := New(cfg2)
	if reloaded.startupErr != nil {
		t.Fatalf("reload startup: %v", reloaded.startupErr)
	}
	t.Cleanup(func() { reloaded.Shutdown(context.Background()) })
	w = spacesRequest(t, reloaded, "GET", "/api/v1/spaces", "", "")
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(w.Body.String())
	}
	if got.Substore.Key != rotatedKey || got.Substore.Host != subSite {
		t.Fatalf("rotated settings not restored: %s", w.Body.String())
	}
}

// TestStepoutSpacesValidationAndDisabledHeader 验证非法密钥拒绝与未启用子站的 404。
func TestStepoutSpacesValidationAndDisabledHeader(t *testing.T) {
	cfg := managerConfig(t)
	cfg.ManagerConcurrency = 1
	cfg.MaxConcurrentConversions = 1
	cfg.SubStoreKey = ""
	cfg.StudioHost = adminSite
	cfg.SubStoreHost = subSite
	s := New(cfg)
	if s.startupErr != nil {
		t.Fatal(s.startupErr)
	}
	t.Cleanup(func() { s.Shutdown(context.Background()) })
	w := spacesRequest(t, s, "GET", "/api/v1/files", "", "substore")
	if w.Code != 404 {
		t.Fatalf("disabled substore header status=%d", w.Code)
	}
	for _, body := range []string{
		`{"key":"short"}`,
		`{"key":"` + managerTestKey + `"}`,
		`{"key":"bad key with spaces 123456789012345678901234"}`,
		`{"host":"` + adminSite + `"}`,
	} {
		w = spacesRequest(t, s, "PUT", "/api/v1/spaces/substore", body, "")
		if w.Code != 400 {
			t.Fatalf("body=%s status=%d want 400", body, w.Code)
		}
	}
}
