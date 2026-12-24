package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// versionRequest 发送带可选 If-Match 的管理接口请求。
func versionRequest(t *testing.T, h http.Handler, method, path, ifMatch string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestVersionAPIRestoreFlow 验证版本列表 ETag、旧 ETag 冲突、跨资源隔离和恢复后读取。
func TestVersionAPIRestoreFlow(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/manage/" + testKey + "/api/files/"
	id := create(t, h, "files", Spec{Name: "doc", Source: "local", Content: "v1"})
	other := create(t, h, "files", Spec{Name: "other", Source: "local", Content: "other"})
	first := versionRequest(t, h, http.MethodGet, base+id, "")
	if first.Code != 200 {
		t.Fatalf("initial get: %d %s", first.Code, first.Body.String())
	}
	etag1 := first.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("missing initial ETag")
	}
	putReq := httptest.NewRequest(http.MethodPut, base+id, strings.NewReader(`{"name":"doc","source":"local","content":"v2"}`))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.Header.Set("If-Match", etag1)
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, putReq)
	if putRec.Code != 200 {
		t.Fatalf("update: %d %s", putRec.Code, putRec.Body.String())
	}
	etag2 := putRec.Header().Get("ETag")
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("update ETag unchanged: %q %q", etag1, etag2)
	}
	list := versionRequest(t, h, http.MethodGet, base+id+"/versions", "")
	if list.Code != 200 {
		t.Fatalf("versions: %d %s", list.Code, list.Body.String())
	}
	if list.Header().Get("ETag") != etag2 {
		t.Fatalf("versions ETag %q want %q", list.Header().Get("ETag"), etag2)
	}
	var metas []VersionMeta
	if err := json.Unmarshal(list.Body.Bytes(), &metas); err != nil {
		t.Fatalf("versions must be bare array: %v %s", err, list.Body.String())
	}
	if len(metas) != 2 || !metas[0].Current || metas[1].Current {
		t.Fatalf("unexpected versions: %+v", metas)
	}
	if strings.Contains(list.Body.String(), "v2") || strings.Contains(list.Body.String(), "v1") {
		t.Fatalf("version metadata leaked content: %s", list.Body.String())
	}
	oldVersion := metas[1].Version
	if r := versionRequest(t, h, http.MethodPost, base+id+"/versions/"+oldVersion+"/restore", ""); r.Code != http.StatusPreconditionRequired {
		t.Fatalf("missing If-Match: %d %s", r.Code, r.Body.String())
	}
	if r := versionRequest(t, h, http.MethodPost, base+id+"/versions/"+oldVersion+"/restore", etag1); r.Code != http.StatusConflict {
		t.Fatalf("stale ETag: %d %s", r.Code, r.Body.String())
	}
	otherGet := versionRequest(t, h, http.MethodGet, base+other, "")
	if otherGet.Code != 200 || otherGet.Header().Get("ETag") == "" {
		t.Fatalf("other get: %d %s", otherGet.Code, otherGet.Body.String())
	}
	if r := versionRequest(t, h, http.MethodPost, base+other+"/versions/"+oldVersion+"/restore", otherGet.Header().Get("ETag")); r.Code != http.StatusNotFound {
		t.Fatalf("cross resource restore: %d %s", r.Code, r.Body.String())
	}
	still, _ := h.store.Get("files", id)
	if still.Spec.Content != "v2" {
		t.Fatal("failed restore changed current content")
	}
	restore := versionRequest(t, h, http.MethodPost, base+id+"/versions/"+oldVersion+"/restore", etag2)
	if restore.Code != 200 {
		t.Fatalf("restore: %d %s", restore.Code, restore.Body.String())
	}
	etag3 := restore.Header().Get("ETag")
	if etag3 == "" || etag3 == etag2 {
		t.Fatalf("restore ETag: %q", etag3)
	}
	var updated struct {
		Version string `json:"version"`
		ID      string `json:"id"`
		Spec    Spec   `json:"spec"`
	}
	if err := json.Unmarshal(restore.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.ID != id || updated.Spec.Content != "v1" || updated.Version == "" {
		t.Fatalf("restore payload: %+v", updated)
	}
	after := versionRequest(t, h, http.MethodGet, base+id, "")
	if after.Code != 200 || after.Header().Get("ETag") != etag3 || !strings.Contains(after.Body.String(), `"content":"v1"`) {
		t.Fatalf("read after restore: %d %q %s", after.Code, after.Header().Get("ETag"), after.Body.String())
	}
	afterList := versionRequest(t, h, http.MethodGet, base+id+"/versions", "")
	if afterList.Code != 200 || afterList.Header().Get("ETag") != etag3 {
		t.Fatalf("versions after restore: %d %q", afterList.Code, afterList.Header().Get("ETag"))
	}
	var afterMetas []VersionMeta
	if err := json.Unmarshal(afterList.Body.Bytes(), &afterMetas); err != nil || len(afterMetas) != 3 || !afterMetas[0].Current {
		t.Fatalf("versions after restore: %v %+v", err, afterMetas)
	}
	studioReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+id+"/versions", nil)
	studioRec := httptest.NewRecorder()
	h.Studio(studioRec, studioReq)
	if studioRec.Code != 200 || studioRec.Header().Get("ETag") != etag3 {
		t.Fatalf("studio versions: %d %q %s", studioRec.Code, studioRec.Header().Get("ETag"), studioRec.Body.String())
	}
	var studioMetas []VersionMeta
	if err := json.Unmarshal(studioRec.Body.Bytes(), &studioMetas); err != nil || len(studioMetas) != 3 {
		t.Fatalf("studio versions body: %v %s", err, studioRec.Body.String())
	}
}

// TestVersionAPISubscriptionsAndMethods 覆盖订阅版本路由与不支持方法的响应。
func TestVersionAPISubscriptionsAndMethods(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/manage/" + testKey + "/api/subscriptions/"
	id := create(t, h, "subscriptions", Spec{Name: "sub", Source: "local", Content: "body"})
	list := versionRequest(t, h, http.MethodGet, base+id+"/versions", "")
	if list.Code != 200 || list.Header().Get("ETag") == "" {
		t.Fatalf("subscription versions: %d %s", list.Code, list.Body.String())
	}
	var metas []VersionMeta
	if err := json.Unmarshal(list.Body.Bytes(), &metas); err != nil || len(metas) != 1 || !metas[0].Current {
		t.Fatalf("subscription metas: %v %+v", err, metas)
	}
	if r := versionRequest(t, h, http.MethodPost, base+id+"/versions", ""); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("versions POST: %d", r.Code)
	}
	if r := versionRequest(t, h, http.MethodGet, base+id+"/versions/"+metas[0].Version+"/restore", ""); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("restore GET: %d", r.Code)
	}
	if r := versionRequest(t, h, http.MethodGet, base+id+"/versions/unknown", ""); r.Code != http.StatusNotFound {
		t.Fatalf("unknown suffix: %d", r.Code)
	}
	restore := versionRequest(t, h, http.MethodPost, base+id+"/versions/"+metas[0].Version+"/restore", list.Header().Get("ETag"))
	if restore.Code != 200 || restore.Header().Get("ETag") == "" {
		t.Fatalf("subscription restore: %d %s", restore.Code, restore.Body.String())
	}
}

// TestTokenAPICompat 验证拆分后的令牌接口保持原有路径、方法与响应。
func TestTokenAPICompat(t *testing.T) {
	h := newTestHandler(t, nil)
	post := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/token", map[string]any{"type": "file", "name": "doc", "count": 2})
	if post.Code != 200 || !strings.Contains(post.Body.String(), `"status":"success"`) {
		t.Fatalf("issue token: %d %s", post.Code, post.Body.String())
	}
	var issued struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(post.Body.Bytes(), &issued); err != nil || issued.Data.ID == "" {
		t.Fatalf("issue payload: %v %s", err, post.Body.String())
	}
	list := stepoutStudioJSON(t, h, http.MethodGet, "/api/v1/tokens", nil)
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"status":"success"`) {
		t.Fatalf("list tokens: %d %s", list.Code, list.Body.String())
	}
	if r := stepoutStudioJSON(t, h, http.MethodDelete, "/api/v1/tokens/"+issued.Data.ID, nil); r.Code != 200 {
		t.Fatalf("revoke by id: %d %s", r.Code, r.Body.String())
	}
	if r := stepoutStudioJSON(t, h, http.MethodGet, "/api/v1/token", nil); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("token GET: %d", r.Code)
	}
}
