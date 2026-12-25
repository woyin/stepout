package manager

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/cache"
)

const personalLifecycleNodes = "proxies:\n - name: one\n   type: ss\n   server: x.example\n   port: 443\n   cipher: aes-128-gcm\n   password: secret\n"

var personalLinkPathPattern = regexp.MustCompile("^/share/p/[A-Za-z0-9_-]{22}/[A-Za-z0-9_-]{43}$")

// personalTestHandler 在指定根目录构造带缓存的真实管理器实例。
func personalTestHandler(t *testing.T, root string) *Handler {
	t.Helper()
	c, err := cache.New(filepath.Join(root, "cache"), 60, 8<<20)
	if err != nil {
		t.Fatalf("cache: %v", err)
	}
	h, err := New(Config{BackendKey: testKey, DataDir: filepath.Join(root, "manager"), CacheDir: filepath.Join(root, "cache"), Cache: c, Timeout: 3 * time.Second, Concurrency: 2})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	return h
}

// personalTestCreateSource 创建本地订阅源并返回记录 ID。
func personalTestCreateSource(t *testing.T, h *Handler, name, content string) string {
	t.Helper()
	r := request(t, h, http.MethodPost, "/manage/"+testKey+"/api/subscriptions", Spec{Name: name, Source: "local", Content: content})
	if r.Code != http.StatusCreated {
		t.Fatalf("create source: %d %s", r.Code, r.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("decode source id: %s %v", r.Body.String(), err)
	}
	return out.ID
}

// personalTestCreateGroup 通过兼容 API 创建组合订阅。
func personalTestCreateGroup(t *testing.T, h *Handler, name, source string) {
	t.Helper()
	r := request(t, h, http.MethodPost, "/"+testKey+"/api/collections", map[string]any{"name": name, "subscriptions": []string{source}})
	if r.Code != http.StatusCreated {
		t.Fatalf("create group: %d %s", r.Code, r.Body.String())
	}
}

// personalTestStudioRequest 发送工作台管理请求并允许设置 Origin 头。
func personalTestStudioRequest(t *testing.T, h *Handler, method, path, contentType, body, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.Studio(rec, req)
	return rec
}

// personalTestJSONBody 将对象编码为测试用 JSON 文本。
func personalTestJSONBody(t *testing.T, body any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// personalTestIssueLink 调用个人链接管理接口并断言响应形状，返回基础路径。
func personalTestIssueLink(t *testing.T, h *Handler, body map[string]any) string {
	t.Helper()
	rec := personalTestStudioRequest(t, h, http.MethodPost, "/api/v1/personal-links", "application/json", personalTestJSONBody(t, body), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("issue personal link: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing no-store: %q", rec.Header().Get("Cache-Control"))
	}
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out) != 1 || !personalLinkPathPattern.MatchString(out["path"]) {
		t.Fatalf("invalid personal link response: %s", rec.Body.String())
	}
	return out["path"]
}

// personalTestRevokeLink 调用个人链接撤销接口并校验 200 与 ok 字段。
func personalTestRevokeLink(t *testing.T, h *Handler, body map[string]any) {
	t.Helper()
	rec := personalTestStudioRequest(t, h, http.MethodDelete, "/api/v1/personal-links", "application/json", personalTestJSONBody(t, body), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke personal link: %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]bool
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out["ok"] != true || len(out) != 1 {
		t.Fatalf("invalid revoke response: %s", rec.Body.String())
	}
}

// personalTestGet 通过公开处理器请求个人链接地址。
func personalTestGet(t *testing.T, h *Handler, path, rawQuery string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if rawQuery != "" {
		r.URL.RawQuery = rawQuery
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// personalTestExpectStatus 断言响应状态码并在失败时附带响应正文。
func personalTestExpectStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d: %s", rec.Code, want, rec.Body.String())
	}
	return
}

// TestPersonalLinksManagementContract 覆盖严格 JSON、同源鉴权与重复复制同一地址。
func TestPersonalLinksManagementContract(t *testing.T) {
	h := personalTestHandler(t, t.TempDir())
	subID := personalTestCreateSource(t, h, "src", personalLifecycleNodes)
	body := map[string]any{"type": "sub", "resource": subID}
	first := personalTestIssueLink(t, h, body)
	if second := personalTestIssueLink(t, h, body); second != first {
		t.Fatalf("repeated issue changed path: %q != %q", second, first)
	}
	personalTestCreateGroup(t, h, "combo", "src")
	colBody := map[string]any{"type": "col", "resource": "combo"}
	colFirst := personalTestIssueLink(t, h, colBody)
	if colSecond := personalTestIssueLink(t, h, colBody); colSecond != colFirst {
		t.Fatalf("repeated col issue changed path: %q != %q", colSecond, colFirst)
	}
}

// TestPersonalLinksManagementValidation 覆盖方法、同源、媒体类型与输入边界拒绝。
func TestPersonalLinksManagementValidation(t *testing.T) {
	h := personalTestHandler(t, t.TempDir())
	subID := personalTestCreateSource(t, h, "src", personalLifecycleNodes)
	valid := personalTestJSONBody(t, map[string]any{"type": "sub", "resource": subID})
	personalTestExpectStatus(t, personalTestStudioRequest(t, h, http.MethodPost, "/api/v1/personal-links", "application/json", valid, "https://evil.example"), http.StatusForbidden)
	personalTestExpectStatus(t, personalTestStudioRequest(t, h, http.MethodPost, "/api/v1/personal-links", "text/plain", valid, ""), http.StatusUnsupportedMediaType)
	personalTestExpectStatus(t, personalTestStudioRequest(t, h, http.MethodGet, "/api/v1/personal-links", "", "", ""), http.StatusMethodNotAllowed)
	badBodies := []map[string]any{
		{"type": "file", "resource": subID},
		{"type": "sub", "resource": "not-an-id"},
		{"type": "sub", "resource": strings.Repeat("f", 32)},
		{"type": "col", "resource": "missing-group"},
	}
	for _, body := range badBodies {
		rec := personalTestStudioRequest(t, h, http.MethodPost, "/api/v1/personal-links", "application/json", personalTestJSONBody(t, body), "")
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("bad body %v status: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	unknown := personalTestStudioRequest(t, h, http.MethodPost, "/api/v1/personal-links", "application/json", "{\"type\":\"sub\",\"resource\":\""+subID+"\",\"extra\":1}", "")
	personalTestExpectStatus(t, unknown, http.StatusBadRequest)
	extraDoc := personalTestStudioRequest(t, h, http.MethodPost, "/api/v1/personal-links", "application/json", valid+"{}", "")
	personalTestExpectStatus(t, extraDoc, http.StatusBadRequest)
}

// TestPersonalLinksPublicQueryAndMethodRejection 覆盖公开只读路径的参数白名单与方法限制。
func TestPersonalLinksPublicQueryAndMethodRejection(t *testing.T) {
	h := personalTestHandler(t, t.TempDir())
	subID := personalTestCreateSource(t, h, "src", personalLifecycleNodes)
	path := personalTestIssueLink(t, h, map[string]any{"type": "sub", "resource": subID})
	personalTestExpectStatus(t, personalTestGet(t, h, path, "target=clash&format=nodes"), http.StatusOK)
	badQueries := []string{"format=profile", "check=1", "refresh=true", "noCache=true", "name=x", "url=http://x", "content=x", "target=clash&target=surge", "target=bogus", "format=nodes&format=nodes", "platform=clash"}
	for _, query := range badQueries {
		rec := personalTestGet(t, h, path, query)
		if rec.Code == http.StatusOK {
			t.Fatalf("query %q accepted: %s", query, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodPost, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	personalTestExpectStatus(t, rec, http.StatusNotFound)
	personalTestExpectStatus(t, personalTestGet(t, h, path+"/extra", "format=nodes"), http.StatusNotFound)
	personalTestExpectStatus(t, personalTestGet(t, h, "/share/p/aaaaaaaaaaaaaaaaaaaaaa/"+strings.Repeat("A", 43), "format=nodes"), http.StatusNotFound)
}

// TestPersonalLinksRevokeAndReissue 覆盖显式撤销后旧地址立即失效并生成新地址。
func TestPersonalLinksRevokeAndReissue(t *testing.T) {
	h := personalTestHandler(t, t.TempDir())
	subID := personalTestCreateSource(t, h, "src", personalLifecycleNodes)
	body := map[string]any{"type": "sub", "resource": subID}
	old := personalTestIssueLink(t, h, body)
	personalTestRevokeLink(t, h, body)
	personalTestExpectStatus(t, personalTestGet(t, h, old, "format=nodes"), http.StatusNotFound)
	fresh := personalTestIssueLink(t, h, body)
	if fresh == old {
		t.Fatal("revoked personal link was reused")
	}
	personalTestExpectStatus(t, personalTestGet(t, h, fresh, "format=nodes"), http.StatusOK)
}

// TestPersonalLinksExportMatchesManagementAndCache 覆盖个人地址复用真实导出与缓存，且不消耗旧分享。
func TestPersonalLinksExportMatchesManagementAndCache(t *testing.T) {
	h := personalTestHandler(t, t.TempDir())
	subID := personalTestCreateSource(t, h, "src", personalLifecycleNodes)
	path := personalTestIssueLink(t, h, map[string]any{"type": "sub", "resource": subID})
	personalTestCreateGroup(t, h, "combo", "src")
	colPath := personalTestIssueLink(t, h, map[string]any{"type": "col", "resource": "combo"})
	managed := request(t, h, http.MethodGet, "/manage/"+testKey+"/api/subscriptions/"+subID+"/export?target=clash&format=nodes", nil)
	personal := personalTestGet(t, h, path, "target=clash&format=nodes")
	personalTestExpectStatus(t, managed, http.StatusOK)
	personalTestExpectStatus(t, personal, http.StatusOK)
	if personal.Body.String() != managed.Body.String() || !strings.Contains(personal.Body.String(), "one") {
		t.Fatalf("personal export mismatch: %q != %q", personal.Body.String(), managed.Body.String())
	}
	hit := personalTestGet(t, h, path, "target=clash&format=nodes")
	if hit.Header().Get("X-ScriptHub-Cache") != "HIT" {
		t.Fatalf("personal cache not reused: %s", hit.Header().Get("X-ScriptHub-Cache"))
	}
	defaultResp := personalTestGet(t, h, path, "")
	personalTestExpectStatus(t, defaultResp, http.StatusOK)
	if defaultResp.Body.String() != managed.Body.String() {
		t.Fatal("default personal query did not resolve auto/nodes to clash nodes")
	}
	personalCol := personalTestGet(t, h, colPath, "target=clash&format=nodes")
	personalTestExpectStatus(t, personalCol, http.StatusOK)
	if !strings.Contains(personalCol.Body.String(), "one") {
		t.Fatalf("personal collection export empty: %s", personalCol.Body.String())
	}
	sharePath := issue(t, h, "subscriptions", subID)
	personalTestExpectStatus(t, personalTestGet(t, h, sharePath, ""), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, path, "format=nodes"), http.StatusOK)
}

// TestPersonalLinksSubscriptionLifecycle 覆盖删除、兼容批量替换与同名重建隔离。
func TestPersonalLinksSubscriptionLifecycle(t *testing.T) {
	h := personalTestHandler(t, t.TempDir())
	keepID := personalTestCreateSource(t, h, "keep", personalLifecycleNodes)
	dropID := personalTestCreateSource(t, h, "drop", personalLifecycleNodes)
	keepPath := personalTestIssueLink(t, h, map[string]any{"type": "sub", "resource": keepID})
	dropPath := personalTestIssueLink(t, h, map[string]any{"type": "sub", "resource": dropID})
	personalTestExpectStatus(t, personalTestGet(t, h, keepPath, "format=nodes"), http.StatusOK)
	docs := []any{map[string]any{"name": "keep", "source": "local", "content": personalLifecycleNodes}}
	personalTestExpectStatus(t, request(t, h, http.MethodPut, "/manage/"+testKey+"/api/subs", docs), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, keepPath, "format=nodes"), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, dropPath, "format=nodes"), http.StatusNotFound)
	create(t, h, "subscriptions", Spec{Name: "drop", Source: "local", Content: personalLifecycleNodes})
	personalTestExpectStatus(t, personalTestGet(t, h, dropPath, "format=nodes"), http.StatusNotFound)
	compatID := personalTestCreateSource(t, h, "compat-drop", personalLifecycleNodes)
	compatPath := personalTestIssueLink(t, h, map[string]any{"type": "sub", "resource": compatID})
	personalTestExpectStatus(t, request(t, h, http.MethodDelete, "/"+testKey+"/api/sub/compat-drop", nil), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, compatPath, "format=nodes"), http.StatusNotFound)
}

// TestPersonalLinksCollectionLifecycle 覆盖组合改名保留、删除重建隔离与批量替换。
func TestPersonalLinksCollectionLifecycle(t *testing.T) {
	h := personalTestHandler(t, t.TempDir())
	personalTestCreateSource(t, h, "src", personalLifecycleNodes)
	personalTestCreateGroup(t, h, "combo", "src")
	personalTestCreateGroup(t, h, "other", "src")
	comboPath := personalTestIssueLink(t, h, map[string]any{"type": "col", "resource": "combo"})
	otherPath := personalTestIssueLink(t, h, map[string]any{"type": "col", "resource": "other"})
	personalTestExpectStatus(t, request(t, h, http.MethodPatch, "/"+testKey+"/api/collection/combo", map[string]any{"name": "renamed"}), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, comboPath, "format=nodes"), http.StatusOK)
	if same := personalTestIssueLink(t, h, map[string]any{"type": "col", "resource": "renamed"}); same != comboPath {
		t.Fatalf("rename changed personal link: %q != %q", same, comboPath)
	}
	personalTestExpectStatus(t, request(t, h, http.MethodDelete, "/"+testKey+"/api/collection/renamed", nil), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, comboPath, "format=nodes"), http.StatusNotFound)
	personalTestCreateGroup(t, h, "renamed", "src")
	if fresh := personalTestIssueLink(t, h, map[string]any{"type": "col", "resource": "renamed"}); fresh == comboPath {
		t.Fatal("recreated collection inherited old personal link")
	}
	personalTestExpectStatus(t, personalTestGet(t, h, comboPath, "format=nodes"), http.StatusNotFound)
	docs := []any{map[string]any{"name": "other", "subscriptions": []string{"src"}}}
	personalTestExpectStatus(t, request(t, h, http.MethodPut, "/"+testKey+"/api/collections", docs), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, otherPath, "format=nodes"), http.StatusOK)
}

// personalTestBackupBytes 生成并读取当前存储的快照字节。
func personalTestBackupBytes(t *testing.T, h *Handler) []byte {
	t.Helper()
	info, err := h.store.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	f, unpin, err := h.store.openBackup(info.Name)
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer unpin()
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	return data
}

// personalTestRestore 上传快照并执行整站恢复。
func personalTestRestore(t *testing.T, h *Handler, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/manage/"+testKey+"/api/restore", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestPersonalLinksRestoreLifecycle 覆盖整站恢复保留现存链接且不复活已删除资源链接。
func TestPersonalLinksRestoreLifecycle(t *testing.T) {
	h := personalTestHandler(t, t.TempDir())
	keepID := personalTestCreateSource(t, h, "keep", personalLifecycleNodes)
	goneID := personalTestCreateSource(t, h, "gone", personalLifecycleNodes)
	keepPath := personalTestIssueLink(t, h, map[string]any{"type": "sub", "resource": keepID})
	gonePath := personalTestIssueLink(t, h, map[string]any{"type": "sub", "resource": goneID})
	data := personalTestBackupBytes(t, h)
	personalTestExpectStatus(t, request(t, h, http.MethodDelete, "/manage/"+testKey+"/api/subscriptions/"+goneID, nil), http.StatusNoContent)
	personalTestExpectStatus(t, personalTestGet(t, h, gonePath, "format=nodes"), http.StatusNotFound)
	personalTestExpectStatus(t, personalTestRestore(t, h, data), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, keepPath, "format=nodes"), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, h, gonePath, "format=nodes"), http.StatusNotFound)
}

// TestPersonalLinksRestartAndConcurrency 覆盖重启路径不变与并发签发/撤销安全。
func TestPersonalLinksRestartAndConcurrency(t *testing.T) {
	root := t.TempDir()
	h := personalTestHandler(t, root)
	subID := personalTestCreateSource(t, h, "src", personalLifecycleNodes)
	personalTestCreateGroup(t, h, "combo", "src")
	subPath := personalTestIssueLink(t, h, map[string]any{"type": "sub", "resource": subID})
	colPath := personalTestIssueLink(t, h, map[string]any{"type": "col", "resource": "combo"})
	restarted := personalTestHandler(t, root)
	if again := personalTestIssueLink(t, restarted, map[string]any{"type": "sub", "resource": subID}); again != subPath {
		t.Fatalf("restart changed subscription link: %q != %q", again, subPath)
	}
	if againCol := personalTestIssueLink(t, restarted, map[string]any{"type": "col", "resource": "combo"}); againCol != colPath {
		t.Fatalf("restart changed collection link: %q != %q", againCol, colPath)
	}
	personalTestExpectStatus(t, personalTestGet(t, restarted, subPath, "format=nodes"), http.StatusOK)
	personalTestExpectStatus(t, personalTestGet(t, restarted, colPath, "format=nodes"), http.StatusOK)
	personalTestConcurrentIssueSame(t, restarted, subID, subPath)
	personalTestConcurrentRevoke(t, restarted, subID, subPath)
}

// TestPersonalLinksCanonicalRefreshTargets 覆盖新规范客户端目标已接入刷新目标校验。
func TestPersonalLinksCanonicalRefreshTargets(t *testing.T) {
	for _, target := range []string{"surfboard", "quantumultx", "singbox", "json", "surgemac", "v2ray"} {
		if err := validateRefreshTargets("subscriptions", []string{target}); err != nil {
			t.Fatalf("canonical refresh target %s rejected: %v", target, err)
		}
	}
	if err := validateRefreshTargets("subscriptions", []string{"bogus"}); err == nil {
		t.Fatal("invalid refresh target accepted")
	}
}

// personalTestConcurrentIssueSame 校验并发签发同一订阅返回值完全一致。
func personalTestConcurrentIssueSame(t *testing.T, h *Handler, subID, want string) {
	t.Helper()
	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := personalTestStudioRequest(t, h, http.MethodPost, "/api/v1/personal-links", "application/json", "{\"type\":\"sub\",\"resource\":\""+subID+"\"}", "")
			var out map[string]string
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out["path"] != want {
				errs <- rec.Body.String()
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatalf("concurrent issue mismatch: %s", msg)
	}
}

// personalTestConcurrentRevoke 校验撤销后并发读取全部失败且不再返回 200。
func personalTestConcurrentRevoke(t *testing.T, h *Handler, subID, path string) {
	t.Helper()
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		personalTestRevokeLink(t, h, map[string]any{"type": "sub", "resource": subID})
		close(stop)
	}()
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = personalTestGet(t, h, path, "format=nodes")
				}
			}
		}()
	}
	wg.Wait()
	personalTestExpectStatus(t, personalTestGet(t, h, path, "format=nodes"), http.StatusNotFound)
}
