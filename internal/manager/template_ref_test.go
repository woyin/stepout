package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const templateRefMarkerA = "mixed-port: 7890\nrules:\n  - MATCH,DIRECT\n"
const templateRefMarkerB = "mixed-port: 9999\nrules:\n  - MATCH,DIRECT\n"

// createLocalTemplateFile 创建本地纯文本模板文件用于引用回归测试。
func createLocalTemplateFile(t *testing.T, h *Handler, name, content string) string {
	t.Helper()
	return create(t, h, "files", Spec{Name: name, Source: "local", Content: content})
}

// subscriptionETag 读取订阅当前 ETag。
func subscriptionETag(t *testing.T, h *Handler, id string) string {
	t.Helper()
	r := request(t, h, "GET", "/manage/"+testKey+"/api/subscriptions/"+id, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("get subscription: %d %s", r.Code, r.Body.String())
	}
	return r.Header().Get("ETag")
}

// exportSubscription 导出指定目标并返回响应。
func exportSubscription(t *testing.T, h *Handler, id, target string) *httptest.ResponseRecorder {
	t.Helper()
	return request(t, h, "GET", "/manage/"+testKey+"/api/subscriptions/"+id+"/export?target="+target, nil)
}

// TestTemplateRefValidationAndLifecycle 验证引用格式、共存、类型、来源与删除保护。
func TestTemplateRefValidationAndLifecycle(t *testing.T) {
	h := newTestHandler(t, nil)
	fileID := createLocalTemplateFile(t, h, "tpl", templateRefMarkerA)
	bad := []Spec{
		{Name: "both", Source: "local", Content: stepoutClashNodes, Template: templateRefMarkerA, TemplateFileID: fileID},
		{Name: "badpath", Source: "local", Content: stepoutClashNodes, TemplateFileID: "../" + fileID},
		{Name: "missing", Source: "local", Content: stepoutClashNodes, TemplateFileID: strings.Repeat("a", 32)},
	}
	for _, spec := range bad {
		if r := request(t, h, "POST", "/manage/"+testKey+"/api/subscriptions", spec); r.Code != http.StatusBadRequest {
			t.Fatalf("invalid ref %s accepted: %d %s", spec.Name, r.Code, r.Body.String())
		}
	}
	if r := request(t, h, "POST", "/manage/"+testKey+"/api/files", Spec{Name: "nested", Source: "local", Content: "x", TemplateFileID: fileID}); r.Code != http.StatusBadRequest {
		t.Fatalf("file with template ref accepted: %d %s", r.Code, r.Body.String())
	}
	remoteID := create(t, h, "files", Spec{Name: "remote", Source: "remote", URLs: []string{"https://example.com/tpl"}})
	if r := request(t, h, "POST", "/manage/"+testKey+"/api/subscriptions", Spec{Name: "remote-ref", Source: "local", Content: stepoutClashNodes, TemplateFileID: remoteID}); r.Code != http.StatusBadRequest {
		t.Fatalf("remote template ref accepted: %d %s", r.Code, r.Body.String())
	}
}

// TestTemplateRefExportCacheShareAndPenetration 验证导出、缓存命中、分享、强刷与回滚穿透。
func TestTemplateRefExportCacheShareAndPenetration(t *testing.T) {
	h := newTestHandler(t, nil)
	fileID := createLocalTemplateFile(t, h, "tpl", templateRefMarkerA)
	subID := create(t, h, "subscriptions", Spec{Name: "sub", Source: "local", Content: stepoutClashNodes, TemplateFileID: fileID})
	first := exportSubscription(t, h, subID, "mihomo")
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), "mixed-port: 7890") {
		t.Fatalf("template export: %d %s", first.Code, first.Body.String())
	}
	etag1 := subscriptionETag(t, h, subID)
	second := exportSubscription(t, h, subID, "mihomo")
	if second.Header().Get("X-ScriptHub-Cache") != "HIT" {
		t.Fatalf("expected cache hit, got %q", second.Header().Get("X-ScriptHub-Cache"))
	}
	sharePath := issue(t, h, "subscriptions", subID)
	share := request(t, h, "GET", sharePath+"?target=mihomo", nil)
	if share.Code != http.StatusOK || !strings.Contains(share.Body.String(), "mixed-port: 7890") {
		t.Fatalf("share export: %d %s", share.Code, share.Body.String())
	}
	if r := request(t, h, "PUT", "/manage/"+testKey+"/api/files/"+fileID, Spec{Name: "tpl", Source: "local", Content: templateRefMarkerB}); r.Code != http.StatusOK {
		t.Fatalf("update template: %d %s", r.Code, r.Body.String())
	}
	etag2 := subscriptionETag(t, h, subID)
	if etag2 == etag1 {
		t.Fatalf("subscription ETag did not change after template update: %q", etag2)
	}
	updated := exportSubscription(t, h, subID, "mihomo")
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), "mixed-port: 9999") || strings.Contains(updated.Body.String(), "7890") {
		t.Fatalf("template update not penetrated cache: %d %s", updated.Code, updated.Body.String())
	}
	share2 := request(t, h, "GET", sharePath+"?target=mihomo", nil)
	if share2.Code != http.StatusOK || !strings.Contains(share2.Body.String(), "mixed-port: 9999") {
		t.Fatalf("share not penetrated: %d %s", share2.Code, share2.Body.String())
	}
	forced := request(t, h, "GET", "/manage/"+testKey+"/api/subscriptions/"+subID+"/export?target=mihomo&refresh=true", nil)
	if forced.Code != http.StatusOK || !strings.Contains(forced.Body.String(), "mixed-port: 9999") {
		t.Fatalf("force refresh mismatch: %d %s", forced.Code, forced.Body.String())
	}
	versions := versionRequest(t, h, http.MethodGet, "/manage/"+testKey+"/api/files/"+fileID+"/versions", "")
	var metas []VersionMeta
	if err := json.Unmarshal(versions.Body.Bytes(), &metas); err != nil || len(metas) < 2 {
		t.Fatalf("file versions: %v %s", err, versions.Body.String())
	}
	oldest := metas[len(metas)-1].Version
	restore := versionRequest(t, h, http.MethodPost, "/manage/"+testKey+"/api/files/"+fileID+"/versions/"+oldest+"/restore", versions.Header().Get("ETag"))
	if restore.Code != http.StatusOK {
		t.Fatalf("restore template: %d %s", restore.Code, restore.Body.String())
	}
	etag3 := subscriptionETag(t, h, subID)
	if etag3 == etag2 {
		t.Fatal("ETag did not change after template rollback")
	}
	rolled := exportSubscription(t, h, subID, "mihomo")
	if rolled.Code != http.StatusOK || !strings.Contains(rolled.Body.String(), "mixed-port: 7890") {
		t.Fatalf("template rollback not penetrated: %d %s", rolled.Code, rolled.Body.String())
	}
	other := exportSubscription(t, h, subID, "uri")
	if other.Code != http.StatusOK || other.Body.String() == "" {
		t.Fatalf("other target export: %d %s", other.Code, other.Body.String())
	}
}

// TestTemplateRefInvalidNotSilentDefault 验证引用失效时显式报错而非输出默认模板。
func TestTemplateRefInvalidNotSilentDefault(t *testing.T) {
	h := newTestHandler(t, nil)
	fileID := createLocalTemplateFile(t, h, "tpl", templateRefMarkerA)
	subID := create(t, h, "subscriptions", Spec{Name: "sub", Source: "local", Content: stepoutClashNodes, TemplateFileID: fileID})
	if err := os.Remove(h.store.path(fileID)); err != nil {
		t.Fatal(err)
	}
	r := exportSubscription(t, h, subID, "mihomo")
	if r.Code != http.StatusUnprocessableEntity || strings.Contains(r.Body.String(), "proxies:") {
		t.Fatalf("missing ref silently exported: %d %s", r.Code, r.Body.String())
	}
	file2 := createLocalTemplateFile(t, h, "tpl2", templateRefMarkerB)
	sub2 := create(t, h, "subscriptions", Spec{Name: "sub2", Source: "local", Content: stepoutClashNodes, TemplateFileID: file2})
	if u := request(t, h, "PUT", "/manage/"+testKey+"/api/files/"+file2, Spec{Name: "tpl2", Source: "remote", URLs: []string{"https://example.com/tpl"}}); u.Code != http.StatusOK {
		t.Fatalf("make file remote: %d %s", u.Code, u.Body.String())
	}
	r2 := exportSubscription(t, h, sub2, "mihomo")
	if r2.Code != http.StatusUnprocessableEntity || strings.Contains(r2.Body.String(), "proxies:") {
		t.Fatalf("remote ref silently exported: %d %s", r2.Code, r2.Body.String())
	}
}

// compatEnvelope 解析兼容接口包装响应。
type compatEnvelope struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
	Error  struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// TestTemplateRefCompatPatchAndVersions 验证兼容 PATCH 保留引用、版本差异与恢复。
func TestTemplateRefCompatPatchAndVersions(t *testing.T) {
	h := newTestHandler(t, nil)
	fileA := createLocalTemplateFile(t, h, "tplA", templateRefMarkerA)
	fileB := createLocalTemplateFile(t, h, "tplB", templateRefMarkerB)
	createDoc := map[string]any{"name": "csub", "source": "local", "content": stepoutClashNodes, "templateFileId": fileA}
	created := request(t, h, "POST", "/"+testKey+"/api/subs", createDoc)
	if created.Code != http.StatusCreated {
		t.Fatalf("compat create: %d %s", created.Code, created.Body.String())
	}
	var env compatEnvelope
	if err := json.Unmarshal(created.Body.Bytes(), &env); err != nil || env.Status != "success" {
		t.Fatalf("compat create envelope: %s", created.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(env.Data, &doc); err != nil || doc["templateFileId"] != fileA || doc["template"] != nil {
		t.Fatalf("compat doc: %s", string(env.Data))
	}
	record, err := h.store.subStoreGet("subscriptions", "csub")
	if err != nil {
		t.Fatalf("lookup compat record: %v", err)
	}
	id := record.ID
	patch := request(t, h, "PATCH", "/"+testKey+"/api/sub/csub", map[string]any{"content": stepoutClashNodes + "#p"})
	if patch.Code != http.StatusOK || !strings.Contains(patch.Body.String(), fileA) {
		t.Fatalf("compat patch lost ref: %d %s", patch.Code, patch.Body.String())
	}
	if r := request(t, h, "PATCH", "/"+testKey+"/api/sub/csub", map[string]any{"templateFileId": fileB}); r.Code != http.StatusOK {
		t.Fatalf("compat patch change ref: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "PATCH", "/"+testKey+"/api/sub/csub", map[string]any{"template": "x"}); r.Code != http.StatusBadRequest {
		t.Fatalf("compat patch coexist accepted: %d %s", r.Code, r.Body.String())
	}
	cur := request(t, h, "GET", "/manage/"+testKey+"/api/subscriptions/"+id, nil)
	if cur.Code != http.StatusOK {
		t.Fatalf("native get: %d %s", cur.Code, cur.Body.String())
	}
	versions := versionRequest(t, h, http.MethodGet, "/manage/"+testKey+"/api/subscriptions/"+id+"/versions", "")
	var metas []VersionMeta
	if err := json.Unmarshal(versions.Body.Bytes(), &metas); err != nil || len(metas) < 2 {
		t.Fatalf("subscription versions: %v %s", err, versions.Body.String())
	}
	oldVersion := metas[len(metas)-1].Version
	diff := versionRequest(t, h, http.MethodGet, "/manage/"+testKey+"/api/subscriptions/"+id+"/versions/"+oldVersion+"/diff", "")
	if diff.Code != http.StatusOK || !strings.Contains(diff.Body.String(), "模板文件") {
		t.Fatalf("diff missing template ref change: %d %s", diff.Code, diff.Body.String())
	}
	restore := versionRequest(t, h, http.MethodPost, "/manage/"+testKey+"/api/subscriptions/"+id+"/versions/"+oldVersion+"/restore", versions.Header().Get("ETag"))
	if restore.Code != http.StatusOK {
		t.Fatalf("restore subscription: %d %s", restore.Code, restore.Body.String())
	}
	exp := exportSubscription(t, h, id, "mihomo")
	if exp.Code != http.StatusOK || !strings.Contains(exp.Body.String(), "mixed-port: 7890") {
		t.Fatalf("restored template ref export: %d %s", exp.Code, exp.Body.String())
	}
}
