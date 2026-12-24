package manager_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/config"
	"github.com/script-hub-org/script-hub/internal/server"
)

const geoLookupServerKey = "geo-lookup-server-key-0123456789abcdef"

// newGeoLookupServer 构造隔离数据目录的真实管理服务器。
func newGeoLookupServer(t *testing.T) (*server.Server, string) {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "manager")
	cfg := config.LoadConfig()
	cfg.CacheDir = filepath.Join(root, "cache")
	cfg.ManagerDataDir = dataDir
	cfg.ManagerBackendKey = geoLookupServerKey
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
	return srv, dataDir
}

// geoLookupRequest 通过真实服务器入口发送 IP 归属查询请求。
func geoLookupRequest(t *testing.T, srv *server.Server, method, path, bearer, origin, contentType, body string) *httptest.ResponseRecorder {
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

// TestGeoLookupHTTPAuthOriginAndMissingDatabase 验证鉴权、同源、缺库提示与裸响应字段。
func TestGeoLookupHTTPAuthOriginAndMissingDatabase(t *testing.T) {
	srv, _ := newGeoLookupServer(t)
	body := `{"ip":"1.2.3.4"}`
	if r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", "", "", "application/json", body); r.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request must be 401: %d", r.Code)
	}
	if r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", "bad-key", "", "application/json", body); r.Code != http.StatusUnauthorized {
		t.Fatalf("bad bearer must be 401: %d", r.Code)
	}
	if r := geoLookupRequest(t, srv, http.MethodGet, "/api/v1/geo-lookup", geoLookupServerKey, "", "", ""); r.Code != http.StatusMethodNotAllowed || r.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET must be 405 with Allow: %d %s", r.Code, r.Header().Get("Allow"))
	}
	if r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", geoLookupServerKey, "https://evil.example", "application/json", body); r.Code != http.StatusForbidden {
		t.Fatalf("cross-origin request must be 403: %d", r.Code)
	}
	if r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", geoLookupServerKey, "", "text/plain", body); r.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("content type check failed: %d", r.Code)
	}
	r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", geoLookupServerKey, "", "application/json", body)
	if r.Code != http.StatusOK || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing database must still be 200: %d %s", r.Code, r.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
		t.Fatalf("response must be bare JSON: %v body=%s", err, r.Body.String())
	}
	for _, key := range []string{"ip", "countryCode", "country", "asn", "organization", "countryAvailable", "asnAvailable", "found"} {
		if _, ok := result[key]; !ok {
			t.Fatalf("missing response field %q: %s", key, r.Body.String())
		}
	}
	if result["ip"] != "1.2.3.4" || result["countryAvailable"] != false || result["asnAvailable"] != false || result["found"] != false {
		t.Fatalf("unexpected missing database response: %s", r.Body.String())
	}
	message, _ := result["message"].(string)
	if !strings.Contains(message, "country.mmdb") || !strings.Contains(message, "asn.mmdb") {
		t.Fatalf("missing database must explain both files: %s", r.Body.String())
	}
	legacy := geoLookupRequest(t, srv, http.MethodPost, "/manage/"+geoLookupServerKey+"/api/geo-lookup", "", "", "application/json", body)
	if legacy.Code == http.StatusOK {
		t.Fatalf("geo-lookup must not be exposed on legacy route: %d", legacy.Code)
	}
}

// TestGeoLookupHTTPInvalidInputs 验证非法 IP、未知字段、多文档与超限请求体拒绝。
func TestGeoLookupHTTPInvalidInputs(t *testing.T) {
	srv, _ := newGeoLookupServer(t)
	auth := geoLookupServerKey
	if r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", auth, "", "application/json", `{"ip":"2001:db8::1"}`); r.Code != http.StatusOK {
		t.Fatalf("literal IPv6 must be 200: %d %s", r.Code, r.Body.String())
	}
	for _, body := range []string{
		`{"ip":"example.com"}`,
		`{"ip":"1.2.3.0/24"}`,
		`{"ip":"fe80::1%eth0"}`,
		`{"ip":""}`,
		`{"ip":1234}`,
		`{"ip":"1.2.3.4","extra":1}`,
		`{"ip":"1.2.3.4"}{"ip":"1.2.3.4"}`,
		`not-json`,
	} {
		if r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", auth, "", "application/json", body); r.Code != http.StatusBadRequest {
			t.Fatalf("invalid body %q must be 400: %d %s", body, r.Code, r.Body.String())
		}
	}
	oversized := `{"ip":"` + strings.Repeat("a", 2000) + `"}`
	if r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", auth, "", "application/json", oversized); r.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized request must be 413: %d", r.Code)
	}
}

// TestGeoLookupHTTPCorruptDatabase 验证损坏或超限库文件不会中断请求且明确提示。
func TestGeoLookupHTTPCorruptDatabase(t *testing.T) {
	srv, dataDir := newGeoLookupServer(t)
	geoDir := filepath.Join(dataDir, "geo")
	if err := os.MkdirAll(geoDir, 0o700); err != nil {
		t.Fatalf("mkdir geo dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(geoDir, "country.mmdb"), []byte("not a real mmdb file"), 0o600); err != nil {
		t.Fatalf("write corrupt country db: %v", err)
	}
	if err := os.WriteFile(filepath.Join(geoDir, "asn.mmdb"), []byte("also corrupt"), 0o600); err != nil {
		t.Fatalf("write corrupt asn db: %v", err)
	}
	r := geoLookupRequest(t, srv, http.MethodPost, "/api/v1/geo-lookup", geoLookupServerKey, "", "application/json", `{"ip":"8.8.8.8"}`)
	if r.Code != http.StatusOK {
		t.Fatalf("corrupt database must still be 200: %d %s", r.Code, r.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
		t.Fatalf("response must be bare JSON: %v", err)
	}
	if result["countryAvailable"] != false || result["asnAvailable"] != false || result["found"] != false {
		t.Fatalf("corrupt databases must be marked unavailable: %s", r.Body.String())
	}
	message, _ := result["message"].(string)
	if !strings.Contains(message, "country.mmdb") || !strings.Contains(message, "asn.mmdb") {
		t.Fatalf("corrupt databases must explain both files: %s", r.Body.String())
	}
}
