package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/manager"
)

// isoSeedManager 在指定业务目录用独立管理器写入一个订阅资源，用于构造旧部署数据。
func isoSeedManager(t *testing.T, cfgDir, dataDir, key, name, content string) {
	t.Helper()
	h, err := manager.New(manager.Config{
		BackendKey: key, DataDir: dataDir, CacheDir: filepath.Join(cfgDir, "seed-cache"),
		MaxBytes: 32 << 20, SourceMaxBytes: 8 << 20, Concurrency: 1, MaxQueue: 4,
		Timeout: 30 * time.Second, Version: "test",
	})
	if err != nil {
		t.Fatalf("seed manager init: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()
	body := `{"name":"` + name + `","source":"local","content":"` + content + `"}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/manage/"+key+"/api/subscriptions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("seed manager create status=%d", resp.StatusCode)
	}
}

// isoActiveDocs 统计目录中非隐藏资源 JSON 文件数量。
func isoActiveDocs(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") && strings.HasSuffix(entry.Name(), ".json") {
			count++
		}
	}
	return count
}

// TestStoreLayoutMainOnlyLegacyDeployment 验证仅旧 main 目录有数据时不静默丢弃并原地复用。
func TestStoreLayoutMainOnlyLegacyDeployment(t *testing.T) {
	cfg := managerConfig(t)
	isoSeedManager(t, cfg.ManagerDataDir, filepath.Join(cfg.ManagerDataDir, "main"), managerTestKey,
		"legacy-main-sub", "trojan://pass@a.example:443#legacy-main")
	s := openApp(t, cfg)
	w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions", managerTestKey, "", "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "legacy-main-sub") {
		t.Fatalf("main-only legacy data not served status=%d body=%s", w.Code, w.Body.String())
	}
	if got := isoActiveDocs(t, filepath.Join(cfg.ManagerDataDir, "main")); got != 1 {
		t.Fatalf("main-only legacy docs changed=%d want 1", got)
	}
	if got := isoActiveDocs(t, filepath.Join(cfg.ManagerDataDir, "substore")); got != 0 {
		t.Fatalf("main-only deployment unexpectedly created substore docs=%d", got)
	}
}

// TestStoreLayoutBothRootsConflictRefusesStartup 验证两侧均有业务数据时明确报错且不覆盖任一目录。
func TestStoreLayoutBothRootsConflictRefusesStartup(t *testing.T) {
	cfg := managerConfig(t)
	isoSeedManager(t, cfg.ManagerDataDir, filepath.Join(cfg.ManagerDataDir, "main"), managerTestKey,
		"conflict-main", "trojan://pass@a.example:443#main")
	isoSeedManager(t, cfg.ManagerDataDir, filepath.Join(cfg.ManagerDataDir, "substore"), managerTestKey,
		"conflict-sub", "trojan://pass@a.example:443#sub")
	mainDocs := isoActiveDocs(t, filepath.Join(cfg.ManagerDataDir, "main"))
	subDocs := isoActiveDocs(t, filepath.Join(cfg.ManagerDataDir, "substore"))
	if mainDocs == 0 || subDocs == 0 {
		t.Fatalf("seed precedence wrong main=%d sub=%d", mainDocs, subDocs)
	}
	srv := New(cfg)
	if srv.startupErr == nil || !strings.Contains(srv.startupErr.Error(), "multiple management roots") {
		srv.Shutdown(context.Background())
		t.Fatalf("conflicting roots startup err=%v", srv.startupErr)
	}
	if got := isoActiveDocs(t, filepath.Join(cfg.ManagerDataDir, "main")); got != mainDocs {
		t.Fatalf("main docs overwritten after conflict: %d want %d", got, mainDocs)
	}
	if got := isoActiveDocs(t, filepath.Join(cfg.ManagerDataDir, "substore")); got != subDocs {
		t.Fatalf("substore docs overwritten after conflict: %d want %d", got, subDocs)
	}
}

// TestStoreLayoutReusesSubstoreAndKeepsRootAuthFiles 验证在线布局复用 substore 且根层认证文件保留。
func TestStoreLayoutReusesSubstoreAndKeepsRootAuthFiles(t *testing.T) {
	cfg := managerConfig(t)
	if err := os.MkdirAll(cfg.ManagerDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	sessions := `{"version":1,"sessions":[]}`
	tokens := `{"version":1,"tokens":[]}`
	if err := os.WriteFile(filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json"), []byte(sessions), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.ManagerDataDir, "stepout-api-tokens.json"), []byte(tokens), 0600); err != nil {
		t.Fatal(err)
	}
	// 模拟线上空 main 目录（空扩展占位与运行状态不应被判为业务数据）。
	if err := os.MkdirAll(filepath.Join(cfg.ManagerDataDir, "main", "extras"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.ManagerDataDir, "main", "extras", "subextras.json"),
		[]byte(`{"artifacts":[],"settings":{},"archives":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cfg.ManagerDataDir, "main", "permissions"), 0700); err != nil {
		t.Fatal(err)
	}
	isoSeedManager(t, cfg.ManagerDataDir, filepath.Join(cfg.ManagerDataDir, "substore"), managerTestKey,
		"reuse-sub", "trojan://pass@a.example:443#reuse")
	s := openApp(t, cfg)
	w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions", managerTestKey, "", "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "reuse-sub") {
		t.Fatalf("substore data not served status=%d body=%s", w.Code, w.Body.String())
	}
	if got := isoActiveDocs(t, filepath.Join(cfg.ManagerDataDir, "substore")); got != 1 {
		t.Fatalf("substore docs changed=%d want 1", got)
	}
	if got := isoActiveDocs(t, filepath.Join(cfg.ManagerDataDir, "main")); got != 0 {
		t.Fatalf("main unexpectedly gained docs=%d", got)
	}
	raw, err := os.ReadFile(filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json"))
	if err != nil || !strings.Contains(string(raw), `"version":1`) {
		t.Fatalf("root session store replaced or removed err=%v raw=%s", err, raw)
	}
	rawTokens, err := os.ReadFile(filepath.Join(cfg.ManagerDataDir, "stepout-api-tokens.json"))
	if err != nil || !strings.Contains(string(rawTokens), `"version":1`) {
		t.Fatalf("root token store replaced or removed err=%v raw=%s", err, rawTokens)
	}
}

// isoRawAsk 发送保留原始百分号编码路径与重复查询参数的请求。
func isoRawAsk(t *testing.T, s *Server, host, method, rawTarget, bearer, body string) *httptest.ResponseRecorder {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+host+rawTarget, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build raw request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// TestLegacyAliasPreservesEncodedPathAndQuery 验证旧密钥兼容转交保留原始编码路径、重复查询与体内容。
func TestLegacyAliasPreservesEncodedPathAndQuery(t *testing.T) {
	cfg := managerConfig(t)
	cfg.HubHost = hubSite
	s := openApp(t, cfg)
	subBody := `{"name":"legacy sub","source":"local","content":"trojan://pass@a.example:443#alpha"}`
	if w := shortRequest(t, s, subSite, http.MethodPost, "/"+altKey+"/api/subs", "", subBody); w.Code != http.StatusCreated {
		t.Fatalf("legacy encoded sub create status=%d body=%s", w.Code, w.Body.String())
	}
	fileBody := `{"name":"legacy file","source":"local","content":"encoded-body"}`
	if w := shortRequest(t, s, subSite, http.MethodPost, "/"+altKey+"/api/files", "", fileBody); w.Code != http.StatusCreated {
		t.Fatalf("legacy encoded file create status=%d body=%s", w.Code, w.Body.String())
	}
	got := isoRawAsk(t, s, subSite, http.MethodGet, "/"+altKey+"/api/file/legacy%20file", "", "")
	if got.Code != http.StatusOK || got.Body.String() != "encoded-body" {
		t.Fatalf("encoded file path status=%d body=%s", got.Code, got.Body.String())
	}
	download := isoRawAsk(t, s, subSite, http.MethodGet, "/"+altKey+"/download/legacy%20sub?target=mihomo&target=surge", "", "")
	if download.Code != http.StatusOK || !strings.Contains(download.Body.String(), "proxies:") || strings.Contains(download.Body.String(), "[Proxy]") {
		t.Fatalf("encoded download query status=%d body=%s", download.Code, download.Body.String())
	}
	reject := isoRawAsk(t, s, subSite, http.MethodGet, "/"+altKey+"/download/legacy%20sub?source=evil", "", "")
	if reject.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reserved query param not preserved status=%d body=%s", reject.Code, reject.Body.String())
	}
	root := isoRawAsk(t, s, subSite, http.MethodGet, "/"+altKey+"/", "", "")
	if root.Code != http.StatusNotFound || strings.Contains(root.Body.String(), managerTestKey) {
		t.Fatalf("legacy key root status=%d body=%s", root.Code, root.Body.String())
	}
	manage := isoRawAsk(t, s, subSite, http.MethodGet, "/manage/"+altKey+"/api/subscriptions", "", "")
	if manage.Code != http.StatusNotFound || strings.Contains(manage.Body.String(), managerTestKey) {
		t.Fatalf("legacy host native path status=%d body=%s", manage.Code, manage.Body.String())
	}
}

// TestHostRoutingBoundaries 验证管理域、旧域、Hub 域与未知域的精确路由边界。
func TestHostRoutingBoundaries(t *testing.T) {
	cfg := managerConfig(t)
	cfg.HubHost = hubSite
	s := openApp(t, cfg)
	root := isoRawAsk(t, s, adminSite, http.MethodGet, "/", "", "")
	if root.Code != http.StatusTemporaryRedirect || root.Header().Get("Location") != "/studio/" {
		t.Fatalf("studio root redirect status=%d location=%q", root.Code, root.Header().Get("Location"))
	}
	if w := isoRawAsk(t, s, adminSite, http.MethodPost, "/", "", ""); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("studio root POST status=%d", w.Code)
	}
	if w := isoRawAsk(t, s, adminSite, http.MethodGet, "/studio", "", ""); w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != "/studio/" {
		t.Fatalf("studio redirect status=%d location=%q", w.Code, w.Header().Get("Location"))
	}
	if w := isoRawAsk(t, s, "unknown.example", http.MethodGet, "/", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown host root status=%d", w.Code)
	}
	if w := isoRawAsk(t, s, "unknown.example", http.MethodGet, "/formats", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown host formats status=%d", w.Code)
	}
	if w := isoRawAsk(t, s, "unknown.example", http.MethodGet, "/healthz", "", ""); w.Code != http.StatusOK {
		t.Fatalf("healthz must stay global status=%d", w.Code)
	}
	hubAllowed := []string{"/", "/api/convert", "/formats", "/version"}
	for _, path := range hubAllowed {
		if w := isoRawAsk(t, s, hubSite, http.MethodGet, path, "", ""); w.Code != http.StatusOK {
			t.Fatalf("hub allowed %s status=%d", path, w.Code)
		}
	}
	hubBlocked := []string{"/manage/" + managerTestKey + "/api/subscriptions", "/share/file/x?token=y",
		"/api/v1/subscriptions", "/studio/", "/" + managerTestKey, "/" + managerTestKey + "/api/files", "/" + altKey + "/api/files"}
	for _, path := range hubBlocked {
		if w := isoRawAsk(t, s, hubSite, http.MethodGet, path, managerTestKey, ""); w.Code != http.StatusNotFound {
			t.Fatalf("hub blocked %s status=%d", path, w.Code)
		}
	}
	legacyBlocked := []string{"/", "/studio/", "/api/v1/subscriptions", "/api/convert", "/formats",
		"/manage/" + altKey + "/api/subscriptions", "/manage/" + managerTestKey + "/api/subscriptions",
		"/" + managerTestKey + "/api/files"}
	for _, path := range legacyBlocked {
		if w := isoRawAsk(t, s, subSite, http.MethodGet, path, managerTestKey, ""); w.Code != http.StatusNotFound {
			t.Fatalf("legacy host blocked %s status=%d", path, w.Code)
		}
	}
	if w := isoRawAsk(t, s, subSite, http.MethodGet, "/share/file/missing?token=x", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("legacy share missing status=%d", w.Code)
	}
	if w := isoRawAsk(t, s, subSite, http.MethodGet, "/"+altKey+"/api/files", "", ""); w.Code != http.StatusOK {
		t.Fatalf("legacy compat files status=%d", w.Code)
	}
}

// TestLegacyKeyIsolationMatrix 验证旧 Backend 密钥无法越过工作台、私有 API、Passkey 与原生管理边界。
func TestLegacyKeyIsolationMatrix(t *testing.T) {
	cfg := managerConfig(t)
	cfg.HubHost = hubSite
	s := openApp(t, cfg)
	cases := []struct {
		method, path, bearer string
	}{
		{http.MethodGet, "/api/v1/subscriptions", altKey},
		{http.MethodGet, "/api/v1/files", altKey},
		{http.MethodGet, "/api/v1/backend", altKey},
		{http.MethodGet, "/api/v1/tokens", altKey},
		{http.MethodGet, "/api/v1/audit", altKey},
		{http.MethodGet, "/api/v1/passkeys", altKey},
		{http.MethodPost, "/api/v1/api-tokens", altKey},
	}
	for _, tc := range cases {
		if w := isoRawAsk(t, s, adminSite, tc.method, tc.path, tc.bearer, ""); w.Code >= 200 && w.Code < 300 {
			t.Fatalf("legacy key escaped %s %s status=%d body=%s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
	login := isoRawAsk(t, s, adminSite, http.MethodPost, "/api/v1/auth/login", "", `{"key":"`+altKey+`"}`)
	if login.Code != http.StatusUnauthorized {
		t.Fatalf("legacy key login status=%d", login.Code)
	}
	nativeLegacy := isoRawAsk(t, s, adminSite, http.MethodGet, "/manage/"+altKey+"/api/subscriptions", "", "")
	if nativeLegacy.Code != http.StatusNotFound || strings.Contains(nativeLegacy.Body.String(), managerTestKey) {
		t.Fatalf("legacy native path status=%d body=%s", nativeLegacy.Code, nativeLegacy.Body.String())
	}
	scopedCreateResource(t, s, managerTestKey, "files", "share-target", "body")
	token := shortIssue(t, s, adminSite, managerTestKey, `{"type":"file","name":"share-target","count":1}`, http.StatusOK)
	if w := isoRawAsk(t, s, adminSite, http.MethodGet, "/api/v1/subscriptions", token.Data.Token, ""); w.Code >= 200 && w.Code < 300 {
		t.Fatalf("share token escaped as bearer status=%d", w.Code)
	}
}
