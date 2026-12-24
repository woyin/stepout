package manager_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/config"
	"github.com/script-hub-org/script-hub/internal/server"
)

const configCheckServerKey = "config-check-server-key-0123456789abcdef"

// configCheckServerRequest 通过真实服务器入口发送配置检查请求。
func configCheckServerRequest(t *testing.T, srv *server.Server, method, path, bearer, origin, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// TestConfigCheckPrivateHTTPRoute 验证管理域真实路由的鉴权、同源与裸响应。
func TestConfigCheckPrivateHTTPRoute(t *testing.T) {
	root := t.TempDir()
	cfg := config.LoadConfig()
	cfg.CacheDir = filepath.Join(root, "cache")
	cfg.ManagerDataDir = filepath.Join(root, "manager")
	cfg.ManagerBackendKey = configCheckServerKey
	cfg.SubStoreKey = ""
	cfg.SubStoreHost = ""
	cfg.StudioHost = ""
	cfg.HubHost = ""
	cfg.RefreshJobs = nil
	cfg.MaxConcurrentConversions = 1
	cfg.ManagerConcurrency = 1
	cfg.ManagerMaxQueue = 4
	srv := server.New(cfg)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	validBody := `{"format":"rules","content":"DOMAIN-SUFFIX,example.com,DIRECT\nMATCH,DIRECT\n"}`
	if r := configCheckServerRequest(t, srv, http.MethodPost, "/api/v1/config-check", "", "", "application/json", validBody); r.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request must be 401: %d", r.Code)
	}
	if r := configCheckServerRequest(t, srv, http.MethodPost, "/api/v1/config-check", "bad-key", "", "application/json", validBody); r.Code != http.StatusUnauthorized {
		t.Fatalf("bad bearer must be 401: %d", r.Code)
	}
	if r := configCheckServerRequest(t, srv, http.MethodGet, "/api/v1/config-check", configCheckServerKey, "", "", ""); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET must be 405 after auth: %d", r.Code)
	}
	if r := configCheckServerRequest(t, srv, http.MethodPost, "/api/v1/config-check", configCheckServerKey, "https://evil.example", "application/json", validBody); r.Code != http.StatusForbidden {
		t.Fatalf("cross-origin request must be 403: %d", r.Code)
	}
	if r := configCheckServerRequest(t, srv, http.MethodPost, "/api/v1/config-check", configCheckServerKey, "", "text/plain", validBody); r.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("content type check failed: %d", r.Code)
	}
	r := configCheckServerRequest(t, srv, http.MethodPost, "/api/v1/config-check", configCheckServerKey, "", "application/json", validBody)
	if r.Code != http.StatusOK || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("valid request failed: %d %s", r.Code, r.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
		t.Fatalf("response must be bare JSON: %v body=%s", err, r.Body.String())
	}
	if result["valid"] != true || result["truncated"] != false || len(result) != 3 {
		t.Fatalf("unexpected bare response fields: %s", r.Body.String())
	}
	invalidBody := `{"format":"mihomo","content":"proxies:\n  - name: a\n  - name: a\n"}`
	r = configCheckServerRequest(t, srv, http.MethodPost, "/api/v1/config-check", configCheckServerKey, "", "application/json", invalidBody)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"valid":false`) {
		t.Fatalf("invalid config must return 200 invalid: %d %s", r.Code, r.Body.String())
	}
	legacy := configCheckServerRequest(t, srv, http.MethodPost, "/manage/"+configCheckServerKey+"/api/config-check", "", "", "application/json", validBody)
	if legacy.Code == http.StatusOK {
		t.Fatalf("config-check must not be exposed on legacy route: %d", legacy.Code)
	}
	oversized := `{"format":"rules","content":"` + strings.Repeat("a", 600<<10) + `"}`
	if r := configCheckServerRequest(t, srv, http.MethodPost, "/api/v1/config-check", configCheckServerKey, "", "application/json", oversized); r.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized content must be 413: %d", r.Code)
	}
}
