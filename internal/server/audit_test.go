package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// auditTestItem 表示审计接口返回的单条脱敏记录。
type auditTestItem struct {
	At     string `json:"at"`
	Method string `json:"method"`
	Action string `json:"action"`
	Status int    `json:"status"`
	Actor  string `json:"actor"`
}

// auditTestResponse 表示审计接口的裸 JSON 响应。
type auditTestResponse struct {
	Items []auditTestItem `json:"items"`
}

// auditTestList 通过真实 HTTP 路由读取当前空间审计列表。
func auditTestList(t *testing.T, s *Server, key string, headers map[string]string) (auditTestResponse, string) {
	t.Helper()
	w := scopedDo(t, s, http.MethodGet, "/api/v1/audit", key, "", "", "", headers)
	if w.Code != http.StatusOK {
		t.Fatalf("audit list status=%d body=%s", w.Code, w.Body.String())
	}
	var out auditTestResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("audit list decode: %v body=%s", err, w.Body.String())
	}
	if out.Items == nil {
		t.Fatalf("audit items must be array: %s", w.Body.String())
	}
	return out, w.Body.String()
}

// auditTestCreateSubscription 通过管理 API 创建订阅并返回资源 ID。
func auditTestCreateSubscription(t *testing.T, s *Server, key, name, content string) string {
	t.Helper()
	body := `{"name":"` + name + `","source":"local","content":"` + content + `"}`
	w := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", key, "", "", body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create subscription status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("create subscription body=%s", w.Body.String())
	}
	return out.ID
}

// TestStudioAuditWriteCoverageAndRedaction 验证已鉴权写操作审计、受限令牌来源、读操作与预检排除及脱敏。
func TestStudioAuditWriteCoverageAndRedaction(t *testing.T) {
	s := openApp(t, managerConfig(t))
	before, _ := auditTestList(t, s, managerTestKey, nil)
	if len(before.Items) != 0 {
		t.Fatalf("initial audit not empty: %+v", before.Items)
	}
	id := auditTestCreateSubscription(t, s, managerTestKey, "secret-name-xyz", "secret-content-xyz")
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions", managerTestKey, "", "", "", nil); w.Code != http.StatusOK {
		t.Fatalf("list subscriptions status=%d", w.Code)
	}
	resp, raw := auditTestList(t, s, managerTestKey, nil)
	if len(resp.Items) != 1 {
		t.Fatalf("want 1 audit item, got %+v", resp.Items)
	}
	item := resp.Items[0]
	if item.Method != http.MethodPost || item.Action != "新建订阅" || item.Status != http.StatusCreated || item.Actor != "admin" {
		t.Fatalf("unexpected audit item: %+v", item)
	}
	if _, err := time.Parse(time.RFC3339, item.At); err != nil {
		t.Fatalf("at not RFC3339: %q", item.At)
	}
	for _, bad := range []string{"secret-name-xyz", "secret-content-xyz", managerTestKey, "/api/v1", "subscriptions"} {
		if strings.Contains(raw, bad) {
			t.Fatalf("audit response leaked %q: %s", bad, raw)
		}
	}

	tok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"audit-writer","kind":"subscriptions","resourceId":"`+id+`","permission":"write","days":5}`)
	get := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+id, managerTestKey, "", "", "", nil)
	if get.Code != http.StatusOK {
		t.Fatalf("get subscription status=%d", get.Code)
	}
	etag := get.Header().Get("ETag")
	put := scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+id, tok.Token, "", "",
		`{"name":"secret-name-xyz","source":"local","content":"secret-content-v2"}`,
		map[string]string{"If-Match": etag})
	if put.Code != http.StatusOK {
		t.Fatalf("automation update status=%d body=%s", put.Code, put.Body.String())
	}
	resp, _ = auditTestList(t, s, managerTestKey, nil)
	if len(resp.Items) != 2 || resp.Items[0].Method != http.MethodPut || resp.Items[0].Action != "更新订阅" ||
		resp.Items[0].Status != http.StatusOK || resp.Items[0].Actor != "automation" {
		t.Fatalf("unexpected automation audit: %+v", resp.Items)
	}

	if w := scopedDo(t, s, http.MethodGet, "/api/v1/audit", tok.Token, "", "", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("automation token audit read status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/audit", "", "", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous audit read status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/audit", managerTestKey, "", "https://evil.example", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin audit read status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/audit", managerTestKey, "", "https://"+adminSite, "", nil); w.Code != http.StatusOK {
		t.Fatalf("same-origin audit read status=%d", w.Code)
	}

	preview := scopedDo(t, s, http.MethodPost, "/api/v1/restore/preview", managerTestKey, "", "", "not-gzip",
		map[string]string{"Content-Type": "application/gzip"})
	if preview.Code != http.StatusBadRequest {
		t.Fatalf("preview invalid body status=%d body=%s", preview.Code, preview.Body.String())
	}
	if w := scopedDo(t, s, http.MethodOptions, "/api/v1/subscriptions", managerTestKey, "", "", "", nil); w.Code == http.StatusOK {
		t.Fatal("unexpected OPTIONS success")
	}
	resp, _ = auditTestList(t, s, managerTestKey, nil)
	if len(resp.Items) != 2 {
		t.Fatalf("read/preview/OPTIONS recorded: %+v", resp.Items)
	}

	del := scopedDo(t, s, http.MethodDelete, "/api/v1/subscriptions/"+id, managerTestKey, "", "", "",
		map[string]string{"Content-Type": "application/json"})
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete subscription status=%d body=%s", del.Code, del.Body.String())
	}
	resp, _ = auditTestList(t, s, managerTestKey, nil)
	if len(resp.Items) != 3 || resp.Items[0].Method != http.MethodDelete || resp.Items[0].Action != "删除订阅" ||
		resp.Items[0].Status != http.StatusNoContent {
		t.Fatalf("delete not newest or wrong action: %+v", resp.Items)
	}
}

// TestStudioAuditPersistenceRestartIsolationAndFailure 验证单一审计根、旧入口排除、0600/0700 落盘、重启载入与日志失败不影响响应。
func TestStudioAuditPersistenceRestartIsolationAndFailure(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	auditTestCreateSubscription(t, s, managerTestKey, "main-secret", "main-body-secret")
	legacyCreate := shortRequest(t, s, subSite, http.MethodPost, "/"+altKey+"/api/subs", "", `{"name":"legacy-secret","source":"local","content":"legacy-body-secret"}`)
	if legacyCreate.Code != http.StatusCreated {
		t.Fatalf("legacy compat create status=%d body=%s", legacyCreate.Code, legacyCreate.Body.String())
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/audit", altKey, "", "", "", nil); w.Code == http.StatusOK {
		t.Fatalf("legacy key must not read audit: %d", w.Code)
	}

	mainResp, _ := auditTestList(t, s, managerTestKey, nil)
	if len(mainResp.Items) != 1 || mainResp.Items[0].Action != "新建订阅" {
		t.Fatalf("single store audit polluted: %+v", mainResp.Items)
	}

	auditPath := filepath.Join(cfg.ManagerDataDir, "substore", "audit", "operations.json")
	info, err := os.Stat(auditPath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("audit file mode=%v err=%v", info, err)
	}
	dirInfo, err := os.Stat(filepath.Dir(auditPath))
	if err != nil || dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("audit dir mode=%v err=%v", dirInfo, err)
	}
	raw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"main-secret", "main-body-secret", "legacy-secret", managerTestKey, "/api/v1"} {
		if strings.Contains(string(raw), bad) {
			t.Fatalf("audit file leaked %q: %s", bad, raw)
		}
	}

	s.Shutdown(context.Background())
	s2 := openApp(t, cfg)
	restarted, _ := auditTestList(t, s2, managerTestKey, nil)
	if len(restarted.Items) != 1 || restarted.Items[0].Action != "新建订阅" || restarted.Items[0].Actor != "admin" {
		t.Fatalf("audit not reloaded after restart: %+v", restarted.Items)
	}
	if w := shortRequest(t, s2, subSite, http.MethodGet, "/"+altKey+"/api/sub/legacy-secret", "", ""); w.Code != http.StatusOK {
		t.Fatalf("legacy resource lost after restart status=%d body=%s", w.Code, w.Body.String())
	}

	cfg2 := managerConfig(t)
	s3 := openApp(t, cfg2)
	blocked := filepath.Join(cfg2.ManagerDataDir, "substore", "audit")
	if err := os.WriteFile(blocked, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := scopedDo(t, s3, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "",
		`{"name":"still-ok","source":"local","content":"body"}`, nil); w.Code != http.StatusCreated {
		t.Fatalf("write failed when audit logging fails: status=%d body=%s", w.Code, w.Body.String())
	}
	failed, _ := auditTestList(t, s3, managerTestKey, nil)
	if len(failed.Items) != 0 {
		t.Fatalf("unexpected audit items with blocked store: %+v", failed.Items)
	}
}

// TestStudioAuditRetainsLatest200 验证环形上限只保留最近 200 条并倒序返回。
func TestStudioAuditRetainsLatest200(t *testing.T) {
	s := openApp(t, managerConfig(t))
	lastID := ""
	for i := 0; i < 205; i++ {
		lastID = auditTestCreateSubscription(t, s, managerTestKey, "sub-"+strconv.Itoa(i), "body")
	}
	resp, _ := auditTestList(t, s, managerTestKey, nil)
	if len(resp.Items) != 200 {
		t.Fatalf("want 200 retained items, got %d", len(resp.Items))
	}
	del := scopedDo(t, s, http.MethodDelete, "/api/v1/subscriptions/"+lastID, managerTestKey, "", "", "",
		map[string]string{"Content-Type": "application/json"})
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", del.Code, del.Body.String())
	}
	resp, _ = auditTestList(t, s, managerTestKey, nil)
	if len(resp.Items) != 200 || resp.Items[0].Action != "删除订阅" {
		t.Fatalf("newest item not first after trim: %+v", resp.Items[0])
	}
}

// TestRestorePreviewStudioRoute 验证工作台恢复预检路由的鉴权、Origin、方法、类型与真实归档预检。
func TestRestorePreviewStudioRoute(t *testing.T) {
	s := openApp(t, managerConfig(t))
	auditTestCreateSubscription(t, s, managerTestKey, "preview-secret-name", "preview-secret-body")
	backup := scopedDo(t, s, http.MethodPost, "/api/v1/backups", managerTestKey, "", "", "{}", nil)
	if backup.Code != http.StatusCreated {
		t.Fatalf("create backup status=%d body=%s", backup.Code, backup.Body.String())
	}
	var info struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(backup.Body.Bytes(), &info); err != nil || info.Name == "" {
		t.Fatalf("backup response body=%s", backup.Body.String())
	}
	download := scopedDo(t, s, http.MethodGet, "/api/v1/backups/"+info.Name, managerTestKey, "", "", "", nil)
	if download.Code != http.StatusOK {
		t.Fatalf("download backup status=%d body=%s", download.Code, download.Body.String())
	}
	archive := download.Body.String()
	preview := scopedDo(t, s, http.MethodPost, "/api/v1/restore/preview", managerTestKey, "", "", archive,
		map[string]string{"Content-Type": "application/gzip"})
	if preview.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", preview.Code, preview.Body.String())
	}
	var pv struct {
		Subscriptions int    `json:"subscriptions"`
		Unchanged     int    `json:"unchanged"`
		Fingerprint   string `json:"fingerprint"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &pv); err != nil || pv.Subscriptions != 1 || pv.Unchanged != 1 || pv.Fingerprint == "" {
		t.Fatalf("preview body=%s err=%v", preview.Body.String(), err)
	}
	if strings.Contains(preview.Body.String(), "preview-secret") {
		t.Fatalf("preview leaked content: %s", preview.Body.String())
	}
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/restore/preview", "", "", "", archive,
		map[string]string{"Content-Type": "application/gzip"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous preview status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/restore/preview", managerTestKey, "", "https://evil.example", archive,
		map[string]string{"Content-Type": "application/gzip"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin preview status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/restore/preview", managerTestKey, "", "", "", nil); w.Code != http.StatusMethodNotAllowed ||
		w.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("preview method check status=%d allow=%q", w.Code, w.Header().Get("Allow"))
	}
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/restore/preview", managerTestKey, "", "", archive, nil); w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("preview content type status=%d", w.Code)
	}
	id := auditTestCreateSubscription(t, s, managerTestKey, "token-target", "body")
	tok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"preview-denied","kind":"subscriptions","resourceId":"`+id+`","permission":"write","days":2}`)
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/restore/preview", tok.Token, "", "", archive,
		map[string]string{"Content-Type": "application/gzip"}); w.Code != http.StatusForbidden {
		t.Fatalf("automation token preview status=%d", w.Code)
	}
	auditTestCreateSubscription(t, s, managerTestKey, "second-preview", "second-body")
	secondBackup := scopedDo(t, s, http.MethodPost, "/api/v1/backups", managerTestKey, "", "", "{}", nil)
	if secondBackup.Code != http.StatusCreated {
		t.Fatalf("second backup status=%d body=%s", secondBackup.Code, secondBackup.Body.String())
	}
	var secondInfo struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(secondBackup.Body.Bytes(), &secondInfo); err != nil || secondInfo.Name == "" {
		t.Fatalf("second backup body=%s", secondBackup.Body.String())
	}
	if secondInfo.Name == info.Name {
		t.Fatalf("second backup reused name %q", secondInfo.Name)
	}
	secondDownload := scopedDo(t, s, http.MethodGet, "/api/v1/backups/"+secondInfo.Name, managerTestKey, "", "", "", nil)
	if secondDownload.Code != http.StatusOK {
		t.Fatalf("second download status=%d", secondDownload.Code)
	}
	secondPreview := scopedDo(t, s, http.MethodPost, "/api/v1/restore/preview", managerTestKey, "", "", secondDownload.Body.String(),
		map[string]string{"Content-Type": "application/gzip"})
	if secondPreview.Code != http.StatusOK {
		t.Fatalf("second preview status=%d body=%s", secondPreview.Code, secondPreview.Body.String())
	}
	var pv2 struct {
		Subscriptions int    `json:"subscriptions"`
		Unchanged     int    `json:"unchanged"`
		Fingerprint   string `json:"fingerprint"`
	}
	if err := json.Unmarshal(secondPreview.Body.Bytes(), &pv2); err != nil || pv2.Subscriptions != 3 || pv2.Unchanged != 3 || pv2.Fingerprint == "" {
		t.Fatalf("second preview body=%s err=%v", secondPreview.Body.String(), err)
	}
	if got := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+id, managerTestKey, "", "", "", nil); got.Code != http.StatusOK {
		t.Fatalf("main resource changed after previews status=%d", got.Code)
	}
}
