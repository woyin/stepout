package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/config"
	"github.com/script-hub-org/script-hub/internal/manager"
)

const (
	ucMainKey   = "ucmainkey1234567890abcdefghijklmnopqrst"
	ucSubKey    = "ucsubkey1234567890abcdefghijklmnopqrstu"
	ucAdminSite = "stepout.woyin.me"
	ucSubSite   = "substore.woyin.me"
	ucHubSite   = "scripthub.woyin.me"
)

type ucResource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type ucLegacySeed struct {
	subIDs     []string
	fileIDs    []string
	tokenIDs   []string
	subTokens  map[string]string
	fileTokens map[string]string
}

// ucConfig 构造与旧部署一致的独立临时配置，供升级重启复用同一数据目录。
func ucConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.LoadConfig()
	root := t.TempDir()
	cfg.CacheDir = filepath.Join(root, "cache")
	cfg.ManagerDataDir = filepath.Join(root, "manager")
	cfg.ManagerBackendKey = ucMainKey
	cfg.SubStoreKey = ucSubKey
	cfg.StudioHost = ucAdminSite
	cfg.SubStoreHost = ucSubSite
	cfg.HubHost = ucHubSite
	cfg.ManagerConcurrency = 1
	cfg.MaxConcurrentConversions = 1
	cfg.RefreshJobs = nil
	return cfg
}

// ucStartServer 启动真实 HTTP 监听，并返回可显式停止的清理函数以模拟重启。
func ucStartServer(t *testing.T, cfg *config.Config) (*httptest.Server, func()) {
	t.Helper()
	srv := New(cfg)
	if srv.startupErr != nil {
		t.Fatalf("unified server startup failed: %v", srv.startupErr)
	}
	ts := httptest.NewServer(srv)
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		ts.Close()
		_ = srv.Shutdown(context.Background())
	}
	t.Cleanup(stop)
	return ts, stop
}

// ucRequest 经真实 HTTP 发送请求，保留 Host、凭据头与可选自定义请求头。
func ucRequest(t *testing.T, ts *httptest.Server, host, method, path, bearer string, headers map[string]string, body string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request %s %s: %v", method, path, err)
	}
	req.Host = host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("request %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response %s %s: %v", method, path, err)
	}
	return resp.StatusCode, string(raw), resp.Header
}

// ucSeedLegacySubstore 用旧版管理器与真实 HTTP 合成旧格式 substore 持久目录。
func ucSeedLegacySubstore(t *testing.T, cfg *config.Config) ucLegacySeed {
	t.Helper()
	legacyDir := filepath.Join(cfg.ManagerDataDir, "substore")
	if err := os.MkdirAll(filepath.Join(cfg.ManagerDataDir, "main"), 0700); err != nil {
		t.Fatal(err)
	}
	h, err := manager.New(manager.Config{
		BackendKey: ucSubKey, DataDir: legacyDir, CacheDir: cfg.CacheDir,
		MaxBytes: cfg.ManagerMaxBytes, SourceMaxBytes: 8 << 20, Concurrency: 1, MaxQueue: 4,
		Timeout: 30 * time.Second, Version: cfg.Version,
	})
	if err != nil {
		t.Fatalf("legacy manager: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()
	seed := ucLegacySeed{subTokens: map[string]string{}, fileTokens: map[string]string{}}
	ucSeedLegacyResources(t, ts, &seed)
	ucSeedLegacyTokens(t, ts, &seed)
	return seed
}

// ucSeedLegacyResources 在旧子站接口写入 8 个订阅与 5 个文件并记录原生 ID。
func ucSeedLegacyResources(t *testing.T, ts *httptest.Server, seed *ucLegacySeed) {
	t.Helper()
	for i := 1; i <= 8; i++ {
		name := fmt.Sprintf("uc-legacy-sub-%02d", i)
		content := fmt.Sprintf("trojan://pass@host.example:443#uc-node-%d", i)
		body := fmt.Sprintf(`{"name":%q,"source":"local","content":%q}`, name, content)
		code, raw, _ := ucRequest(t, ts, ucSubSite, "POST", "/"+ucSubKey+"/api/subs", "", nil, body)
		if code != http.StatusCreated {
			t.Fatalf("seed subscription %s status=%d body=%s", name, code, raw)
		}
	}
	for i := 1; i <= 5; i++ {
		name := fmt.Sprintf("uc-legacy-file-%02d", i)
		content := fmt.Sprintf("rules for uc-file-%d: FINAL,DIRECT\n", i)
		body := fmt.Sprintf(`{"name":%q,"displayName":%q,"source":"local","content":%q,"type":"text","process":[]}`, name, name, content)
		code, raw, _ := ucRequest(t, ts, ucSubSite, "POST", "/"+ucSubKey+"/api/files", "", nil, body)
		if code != http.StatusCreated {
			t.Fatalf("seed file %s status=%d body=%s", name, code, raw)
		}
	}
	seed.subIDs = ucNativeListIDs(t, ts, ucSubSite, "/manage/"+ucSubKey+"/api/subscriptions")
	seed.fileIDs = ucNativeListIDs(t, ts, ucSubSite, "/manage/"+ucSubKey+"/api/files")
	if len(seed.subIDs) != 8 || len(seed.fileIDs) != 5 {
		t.Fatalf("legacy seed counts sub=%d file=%d", len(seed.subIDs), len(seed.fileIDs))
	}
}

// ucSeedLegacyTokens 在旧子站签发 7 个旧授权，其中一个限次令牌用于核销连续性。
func ucSeedLegacyTokens(t *testing.T, ts *httptest.Server, seed *ucLegacySeed) {
	t.Helper()
	for i := 1; i <= 6; i++ {
		name := fmt.Sprintf("uc-legacy-sub-%02d", i)
		count := 0
		if i == 6 {
			count = 1
		}
		token, id := ucSeedOneToken(t, ts, "sub", name, count)
		seed.subTokens[name] = token
		seed.tokenIDs = append(seed.tokenIDs, id)
	}
	token, id := ucSeedOneToken(t, ts, "file", "uc-legacy-file-01", 0)
	seed.fileTokens["uc-legacy-file-01"] = token
	seed.tokenIDs = append(seed.tokenIDs, id)
	if len(seed.tokenIDs) != 7 {
		t.Fatalf("legacy token count=%d", len(seed.tokenIDs))
	}
}

// ucSeedOneToken 调用旧子站签发接口并返回明文令牌与独立授权 ID。
func ucSeedOneToken(t *testing.T, ts *httptest.Server, kind, name string, count int) (string, string) {
	t.Helper()
	body := fmt.Sprintf(`{"type":%q,"name":%q,"count":%d}`, kind, name, count)
	code, raw, _ := ucRequest(t, ts, ucSubSite, "POST", "/"+ucSubKey+"/api/token", "", nil, body)
	if code != http.StatusOK {
		t.Fatalf("seed token %s/%s status=%d body=%s", kind, name, code, raw)
	}
	var out struct {
		Data struct {
			Token string `json:"token"`
			ID    string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out.Data.Token == "" || out.Data.ID == "" {
		t.Fatalf("seed token %s/%s body=%s", kind, name, raw)
	}
	return out.Data.Token, out.Data.ID
}

// ucNativeListIDs 读取原生或工作台裸数组列表并提取 ID。
func ucNativeListIDs(t *testing.T, ts *httptest.Server, host, path string, headers ...map[string]string) []string {
	t.Helper()
	var hdr map[string]string
	if len(headers) > 0 {
		hdr = headers[0]
	}
	code, raw, _ := ucRequest(t, ts, host, "GET", path, ucMainKey, hdr, "")
	if code != http.StatusOK {
		t.Fatalf("list %s %s status=%d body=%s", host, path, code, raw)
	}
	var rows []ucResource
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("list %s %s decode: %v body=%s", host, path, err, raw)
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

// ucAssertIDSet 以集合方式比较资源 ID，避免列表排序差异掩盖迁移结果。
func ucAssertIDSet(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s count got=%d want=%d", label, len(got), len(want))
	}
	seen := make(map[string]bool, len(want))
	for _, id := range want {
		seen[id] = true
	}
	for _, id := range got {
		if !seen[id] {
			t.Fatalf("%s unexpected id=%s", label, id)
		}
		delete(seen, id)
	}
	if len(seen) != 0 {
		t.Fatalf("%s missing ids=%d", label, len(seen))
	}
}

// ucWrappedListIDs 读取 Sub-Store 包装响应并提取 data 中的授权 ID。
func ucWrappedListIDs(t *testing.T, ts *httptest.Server, host, path, bearer string) []string {
	t.Helper()
	code, raw, _ := ucRequest(t, ts, host, "GET", path, bearer, nil, "")
	if code != http.StatusOK {
		t.Fatalf("wrapped list %s %s status=%d body=%s", host, path, code, raw)
	}
	var out struct {
		Status string       `json:"status"`
		Data   []ucResource `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out.Status != "success" {
		t.Fatalf("wrapped list %s %s body=%s", host, path, raw)
	}
	return ucResourceIDs(out.Data)
}

// ucCheckDefaultStudioLists 验证主管理员默认工作台直接可见旧子站资源与授权。
func ucCheckDefaultStudioLists(t *testing.T, ts *httptest.Server, seed ucLegacySeed) {
	t.Helper()
	subs := ucNativeListIDs(t, ts, ucAdminSite, "/api/v1/subscriptions")
	files := ucNativeListIDs(t, ts, ucAdminSite, "/api/v1/files")
	tokens := ucWrappedListIDs(t, ts, ucAdminSite, "/api/v1/tokens", ucMainKey)
	ucAssertIDSet(t, "default main subscriptions", subs, seed.subIDs)
	ucAssertIDSet(t, "default main files", files, seed.fileIDs)
	ucAssertIDSet(t, "default main tokens", tokens, seed.tokenIDs)
}

// ucCheckLegacyShares 验证旧分享链接、限次核销与分享凭据不具备管理权限。
func ucCheckLegacyShares(t *testing.T, ts *httptest.Server, seed ucLegacySeed) {
	t.Helper()
	code, raw, _ := ucRequest(t, ts, ucSubSite, "GET", "/share/sub/uc-legacy-sub-01?token="+url.QueryEscape(seed.subTokens["uc-legacy-sub-01"]), "", nil, "")
	if code != http.StatusOK || !strings.Contains(raw, "uc-node-1") {
		t.Fatalf("legacy sub share status=%d body=%s", code, raw)
	}
	code, raw, _ = ucRequest(t, ts, ucSubSite, "GET", "/share/file/uc-legacy-file-01?token="+url.QueryEscape(seed.fileTokens["uc-legacy-file-01"]), "", nil, "")
	if code != http.StatusOK || !strings.Contains(raw, "uc-file-1") {
		t.Fatalf("legacy file share status=%d body=%s", code, raw)
	}
	quotaPath := "/share/sub/uc-legacy-sub-06?token=" + url.QueryEscape(seed.subTokens["uc-legacy-sub-06"])
	code, _, _ = ucRequest(t, ts, ucSubSite, "GET", quotaPath, "", nil, "")
	if code != http.StatusOK {
		t.Fatalf("legacy quota share first use status=%d", code)
	}
	code, _, _ = ucRequest(t, ts, ucSubSite, "GET", quotaPath, "", nil, "")
	if code != http.StatusNotFound {
		t.Fatalf("legacy quota share second use status=%d want 404", code)
	}
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/subscriptions", seed.subTokens["uc-legacy-sub-01"], nil, "", "share token as admin bearer")
}

// ucAssertNotSuccess 断言请求未被授权为成功状态，覆盖受限场景的状态码差异。
func ucAssertNotSuccess(t *testing.T, ts *httptest.Server, host, method, path, bearer string, headers map[string]string, body, label string) {
	t.Helper()
	code, raw, _ := ucRequest(t, ts, host, method, path, bearer, headers, body)
	if code >= 200 && code < 300 {
		t.Fatalf("%s unexpectedly succeeded status=%d body=%s", label, code, raw)
	}
}

// ucCheckAuthIsolation 验证未认证、旧域、子凭据与请求头均不获得额外管理权限。
func ucCheckAuthIsolation(t *testing.T, ts *httptest.Server) {
	t.Helper()
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/subscriptions", "", nil, "", "unauthenticated main list")
	spaceHeader := map[string]string{"X-Stepout-Space": "substore"}
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/subscriptions", "", spaceHeader, "", "unauthenticated space header")
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/spaces", ucSubKey, nil, "", "sub credential spaces")
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/passkeys", ucSubKey, nil, "", "sub credential passkeys")
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/audit", ucSubKey, nil, "", "sub credential audit")
	ucAssertNotSuccess(t, ts, ucSubSite, "GET", "/api/v1/subscriptions", ucMainKey, nil, "", "legacy domain studio api")
	ucAssertNotSuccess(t, ts, ucHubSite, "GET", "/api/v1/subscriptions", ucMainKey, nil, "", "hub domain admin api")
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/manage/not-"+ucMainKey+"/api/subscriptions", "", nil, "", "unknown native key")
}

// ucIssueReadToken 通过主管理员签发只读自动化令牌。
func ucIssueReadToken(t *testing.T, ts *httptest.Server, resourceID string) string {
	t.Helper()
	body := fmt.Sprintf(`{"name":"uc-restricted","kind":"subscriptions","resourceId":%q,"permission":"read","days":1}`, resourceID)
	code, raw, _ := ucRequest(t, ts, ucAdminSite, "POST", "/api/v1/api-tokens", ucMainKey, nil, body)
	if code != http.StatusCreated {
		t.Fatalf("issue scoped token status=%d body=%s", code, raw)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out.Token == "" {
		t.Fatalf("issue scoped token body=%s", raw)
	}
	return out.Token
}

// ucCheckScopedTokenIsolation 验证受限只读令牌仅能读取指定资源，不能列举或写入。
func ucCheckScopedTokenIsolation(t *testing.T, ts *httptest.Server, allowedID, otherID string) {
	t.Helper()
	token := ucIssueReadToken(t, ts, allowedID)
	code, raw, _ := ucRequest(t, ts, ucAdminSite, "GET", "/api/v1/subscriptions/"+allowedID, token, nil, "")
	if code != http.StatusOK {
		t.Fatalf("scoped exact read status=%d body=%s", code, raw)
	}
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/subscriptions", token, nil, "", "scoped list all")
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/subscriptions/"+otherID, token, nil, "", "scoped other resource")
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/files", token, nil, "", "scoped files list")
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/api/v1/spaces", token, nil, "", "scoped spaces")
	putBody := `{"name":"forbidden","source":"local","content":"x"}`
	ucAssertNotSuccess(t, ts, ucAdminSite, "PUT", "/api/v1/subscriptions/"+allowedID, token, nil, putBody, "scoped write")
	ucAssertNotSuccess(t, ts, ucAdminSite, "DELETE", "/api/v1/subscriptions/"+allowedID, token, nil, "", "scoped delete")
}

// ucCompatSubNames 读取旧 Sub-Store 接口订阅列表中的名称集合。
func ucCompatSubNames(t *testing.T, ts *httptest.Server) map[string]bool {
	t.Helper()
	code, raw, _ := ucRequest(t, ts, ucSubSite, "GET", "/"+ucSubKey+"/api/subs", "", nil, "")
	if code != http.StatusOK {
		t.Fatalf("legacy subs list status=%d body=%s", code, raw)
	}
	var out struct {
		Status string `json:"status"`
		Data   []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out.Status != "success" {
		t.Fatalf("legacy subs list body=%s", raw)
	}
	names := make(map[string]bool, len(out.Data))
	for _, row := range out.Data {
		names[row.Name] = true
	}
	return names
}

// ucFindByName 按名称在裸数组列表中查找资源 ID。
func ucFindByName(t *testing.T, rows []ucResource, name string) string {
	t.Helper()
	for _, row := range rows {
		if row.Name == name {
			return row.ID
		}
	}
	t.Fatalf("resource %s not found", name)
	return ""
}

// ucStudioWriteOldRead 验证工作台写入对旧 Sub-Store 接口可见，并验证旧接口回写。
func ucStudioWriteOldRead(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	create := `{"name":"uc-studio-created","source":"local","content":"trojan://pass@host.example:443#uc-studio"}`
	code, raw, _ := ucRequest(t, ts, ucAdminSite, "POST", "/api/v1/subscriptions", ucMainKey, nil, create)
	if code != http.StatusCreated {
		t.Fatalf("studio create status=%d body=%s", code, raw)
	}
	var created ucResource
	if err := json.Unmarshal([]byte(raw), &created); err != nil || created.ID == "" {
		t.Fatalf("studio create body=%s", raw)
	}
	if !ucCompatSubNames(t, ts)["uc-studio-created"] {
		t.Fatal("studio created resource invisible in legacy API")
	}
	patch := `{"content":"trojan://pass@host.example:443#uc-patched-by-legacy"}`
	code, raw, _ = ucRequest(t, ts, ucSubSite, "PATCH", "/"+ucSubKey+"/api/sub/uc-studio-created", "", nil, patch)
	if code != http.StatusOK {
		t.Fatalf("legacy patch status=%d body=%s", code, raw)
	}
	code, raw, _ = ucRequest(t, ts, ucAdminSite, "GET", "/api/v1/subscriptions/"+created.ID, ucMainKey, nil, "")
	if code != http.StatusOK || !strings.Contains(raw, "uc-patched-by-legacy") {
		t.Fatalf("studio read after legacy patch status=%d body=%s", code, raw)
	}
	return created.ID
}

// ucOldWriteStudioRead 验证旧 Sub-Store 接口写入对工作台可见，且工作台更新对旧接口可见。
func ucOldWriteStudioRead(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	create := `{"name":"uc-legacy-created","source":"local","content":"trojan://pass@host.example:443#uc-legacy-created"}`
	code, raw, _ := ucRequest(t, ts, ucSubSite, "POST", "/"+ucSubKey+"/api/subs", "", nil, create)
	if code != http.StatusCreated {
		t.Fatalf("legacy create status=%d body=%s", code, raw)
	}
	rows := ucStudioList(t, ts, "/api/v1/subscriptions")
	id := ucFindByName(t, rows, "uc-legacy-created")
	if len(rows) != 10 {
		t.Fatalf("studio subscriptions after old write=%d want 10", len(rows))
	}
	ucStudioUpdateAndOldRead(t, ts, id)
	return id
}

// ucStudioList 读取工作台裸数组资源列表。
func ucStudioList(t *testing.T, ts *httptest.Server, path string) []ucResource {
	t.Helper()
	code, raw, _ := ucRequest(t, ts, ucAdminSite, "GET", path, ucMainKey, nil, "")
	if code != http.StatusOK {
		t.Fatalf("studio list %s status=%d body=%s", path, code, raw)
	}
	var rows []ucResource
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("studio list %s decode: %v body=%s", path, err, raw)
	}
	return rows
}

// ucStudioUpdateAndOldRead 通过工作台条件写入更新旧接口创建的订阅并回读旧接口。
func ucStudioUpdateAndOldRead(t *testing.T, ts *httptest.Server, id string) {
	t.Helper()
	code, raw, hdr := ucRequest(t, ts, ucAdminSite, "GET", "/api/v1/subscriptions/"+id, ucMainKey, nil, "")
	etag := hdr.Get("ETag")
	if code != http.StatusOK || etag == "" {
		t.Fatalf("studio read etag status=%d etag=%q body=%s", code, etag, raw)
	}
	update := `{"name":"uc-legacy-created","source":"local","content":"trojan://pass@host.example:443#uc-studio-updated"}`
	code, raw, _ = ucRequest(t, ts, ucAdminSite, "PUT", "/api/v1/subscriptions/"+id, ucMainKey, map[string]string{"If-Match": etag}, update)
	if code != http.StatusOK {
		t.Fatalf("studio update status=%d body=%s", code, raw)
	}
	code, raw, _ = ucRequest(t, ts, ucSubSite, "GET", "/"+ucSubKey+"/api/sub/uc-legacy-created", "", nil, "")
	if code != http.StatusOK || !strings.Contains(raw, "uc-studio-updated") {
		t.Fatalf("legacy read after studio update status=%d body=%s", code, raw)
	}
}

// ucCheckNativeSameOrigin 验证原生管理 API 同源一致且跨源被拒绝。
func ucCheckNativeSameOrigin(t *testing.T, ts *httptest.Server, seed ucLegacySeed) string {
	t.Helper()
	studioSubs := ucStudioList(t, ts, "/api/v1/subscriptions")
	origin := map[string]string{"Origin": "https://" + ucAdminSite, "X-Forwarded-Proto": "https"}
	nativeSubs := ucStudioListWithHeaders(t, ts, "/manage/"+ucMainKey+"/api/subscriptions", origin)
	ucAssertIDSet(t, "native vs studio subscriptions", ucResourceIDs(studioSubs), ucResourceIDs(nativeSubs))
	ucAssertNotSuccess(t, ts, ucAdminSite, "GET", "/manage/"+ucMainKey+"/api/subscriptions", "", map[string]string{"Origin": "https://evil.example", "X-Forwarded-Proto": "https"}, "", "cross-origin native list")
	body := `{"name":"uc-native-file","source":"local","content":"native marker"}`
	code, raw, _ := ucRequest(t, ts, ucAdminSite, "POST", "/manage/"+ucMainKey+"/api/files", "", origin, body)
	if code != http.StatusCreated {
		t.Fatalf("native create file status=%d body=%s", code, raw)
	}
	var created ucResource
	if err := json.Unmarshal([]byte(raw), &created); err != nil || created.ID == "" {
		t.Fatalf("native create file body=%s", raw)
	}
	files := ucStudioList(t, ts, "/api/v1/files")
	expectedFiles := append(append([]string{}, seed.fileIDs...), created.ID)
	ucAssertIDSet(t, "studio files after native write", ucResourceIDs(files), expectedFiles)
	nativeFiles := ucStudioListWithHeaders(t, ts, "/manage/"+ucMainKey+"/api/files", origin)
	ucAssertIDSet(t, "native files after native write", ucResourceIDs(nativeFiles), expectedFiles)
	return created.ID
}

// ucStudioListWithHeaders 携带自定义头读取裸数组列表。
func ucStudioListWithHeaders(t *testing.T, ts *httptest.Server, path string, headers map[string]string) []ucResource {
	t.Helper()
	code, raw, _ := ucRequest(t, ts, ucAdminSite, "GET", path, "", headers, "")
	if code != http.StatusOK {
		t.Fatalf("list with headers %s status=%d body=%s", path, code, raw)
	}
	var rows []ucResource
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("list with headers decode: %v body=%s", err, raw)
	}
	return rows
}

// ucResourceIDs 从资源裸数组提取 ID 列表。
func ucResourceIDs(rows []ucResource) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

// ucCheckConversionAPI 验证 ScriptHub 转换 API 与旧转换端点仍可用。
func ucCheckConversionAPI(t *testing.T, ts *httptest.Server) {
	t.Helper()
	code, raw, _ := ucRequest(t, ts, ucHubSite, "GET", "/api/convert", "", nil, "")
	if code != http.StatusOK || !strings.Contains(raw, "POST /api/convert") {
		t.Fatalf("convert help status=%d body=%s", code, raw)
	}
	payload := `{"type":"qx-rewrite","target":"surge-module","args":{"localtext":"^https?://uc-hub\\.example url reject"}}`
	code, raw, _ = ucRequest(t, ts, ucHubSite, "POST", "/api/convert", "", nil, payload)
	if code != http.StatusOK || !strings.Contains(raw, "uc-hub") || !strings.Contains(raw, "reject") {
		t.Fatalf("convert api status=%d body=%s", code, raw)
	}
	local := "^https?://uc-old\\.example url reject"
	query := strings.ReplaceAll(url.QueryEscape(local), "+", "%20")
	path := "/file/_start_/" + url.PathEscape("http://local.text") + "/_end_/?type=qx-rewrite&target=surge-module&localtext=" + query
	code, raw, _ = ucRequest(t, ts, ucHubSite, "GET", path, "", nil, "")
	if code != http.StatusOK || !strings.Contains(raw, "uc-old") || !strings.Contains(raw, "reject") {
		t.Fatalf("legacy convert endpoint status=%d body=%s", code, raw)
	}
}

// ucCheckRestartState 验证升级重启后资源、文件、授权计数与核销状态连续且不重复。
func ucCheckRestartState(t *testing.T, ts *httptest.Server, seed ucLegacySeed, extraSubs, extraFiles []string) {
	t.Helper()
	subs := ucNativeListIDs(t, ts, ucAdminSite, "/api/v1/subscriptions")
	files := ucNativeListIDs(t, ts, ucAdminSite, "/api/v1/files")
	tokens := ucWrappedListIDs(t, ts, ucAdminSite, "/api/v1/tokens", ucMainKey)
	ucAssertIDSet(t, "restart subscriptions", subs, append(append([]string{}, seed.subIDs...), extraSubs...))
	ucAssertIDSet(t, "restart files", files, append(append([]string{}, seed.fileIDs...), extraFiles...))
	ucAssertIDSet(t, "restart tokens", tokens, seed.tokenIDs)
	quotaPath := "/share/sub/uc-legacy-sub-06?token=" + url.QueryEscape(seed.subTokens["uc-legacy-sub-06"])
	code, _, _ := ucRequest(t, ts, ucSubSite, "GET", quotaPath, "", nil, "")
	if code != http.StatusNotFound {
		t.Fatalf("restart quota token reused status=%d want 404", code)
	}
	code, raw, _ := ucRequest(t, ts, ucSubSite, "GET", "/share/sub/uc-legacy-sub-01?token="+url.QueryEscape(seed.subTokens["uc-legacy-sub-01"]), "", nil, "")
	if code != http.StatusOK || !strings.Contains(raw, "uc-node-1") {
		t.Fatalf("restart legacy token status=%d body=%s", code, raw)
	}
}

// TestUnifiedArchitectureContract 端到端验证统一存储升级、双接口一致、权限隔离与转换 API。
func TestUnifiedArchitectureContract(t *testing.T) {
	cfg := ucConfig(t)
	seed := ucSeedLegacySubstore(t, cfg)
	ts, stop := ucStartServer(t, cfg)
	ucCheckDefaultStudioLists(t, ts, seed)
	ucCheckLegacyShares(t, ts, seed)
	ucCheckAuthIsolation(t, ts)
	ucCheckScopedTokenIsolation(t, ts, seed.subIDs[0], seed.subIDs[1])
	studioSubID := ucStudioWriteOldRead(t, ts)
	legacySubID := ucOldWriteStudioRead(t, ts)
	nativeFileID := ucCheckNativeSameOrigin(t, ts, seed)
	ucCheckConversionAPI(t, ts)
	stop()
	ts2, stop2 := ucStartServer(t, cfg)
	ucCheckRestartState(t, ts2, seed, []string{studioSubID, legacySubID}, []string{nativeFileID})
	stop2()
}
