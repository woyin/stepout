package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

// scopedJSONBody 将测试对象编码为请求 JSON 正文。
func scopedJSONBody(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// scopedCreateFileWithContent 以管理密钥创建本地模板文件并返回 ID。
func scopedCreateFileWithContent(t *testing.T, s *Server, name, content string) string {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"name": name, "source": "local", "content": content})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/files", managerTestKey, "", "", body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create file status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("create file body=%s", w.Body.String())
	}
	return out.ID
}

// TestScopedTokenCannotChangeTemplateFileRef 验证自动化受限令牌不能新增或更换模板引用。
func TestScopedTokenCannotChangeTemplateFileRef(t *testing.T) {
	s := openApp(t, managerConfig(t))
	fileA := scopedCreateFileWithContent(t, s, "tplA", "mixed-port: 7890\nrules:\n  - MATCH,DIRECT\n")
	fileB := scopedCreateFileWithContent(t, s, "tplB", "mixed-port: 9999\nrules:\n  - MATCH,DIRECT\n")
	subBody := scopedJSONBody(t, map[string]any{"name": "sub", "source": "local", "content": "proxies:\n - name: one\n   type: ss\n   server: x.example\n   port: 443\n   cipher: aes-128-gcm\n   password: secret\n", "templateFileId": fileA})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "", subBody, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create subscription status=%d body=%s", w.Code, w.Body.String())
	}
	var subOut struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &subOut); err != nil || subOut.ID == "" {
		t.Fatalf("create subscription body=%s", w.Body.String())
	}
	writeTok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"writer","kind":"subscriptions","resourceId":"`+subOut.ID+`","permission":"write","days":5}`)
	w = scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+subOut.ID, writeTok.Token, "", "", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get subscription status=%d body=%s", w.Code, w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	change := scopedJSONBody(t, map[string]any{"name": "sub", "source": "local", "content": "proxies: []\n", "templateFileId": fileB})
	if w := scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+subOut.ID, writeTok.Token, "", "", change, map[string]string{"If-Match": etag}); w.Code != http.StatusForbidden {
		t.Fatalf("scoped token changed template ref status=%d body=%s", w.Code, w.Body.String())
	}
	remove := scopedJSONBody(t, map[string]any{"name": "sub", "source": "local", "content": "proxies: []\n"})
	if w := scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+subOut.ID, writeTok.Token, "", "", remove, map[string]string{"If-Match": etag}); w.Code != http.StatusForbidden {
		t.Fatalf("scoped token removed template ref status=%d body=%s", w.Code, w.Body.String())
	}
	same := scopedJSONBody(t, map[string]any{"name": "sub", "source": "local", "content": "proxies: []\n", "templateFileId": fileA})
	w = scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+subOut.ID, writeTok.Token, "", "", same, map[string]string{"If-Match": etag})
	if w.Code != http.StatusOK {
		t.Fatalf("scoped token same-ref edit status=%d body=%s", w.Code, w.Body.String())
	}
	nextETag := w.Header().Get("ETag")
	if nextETag == "" || nextETag == etag {
		t.Fatalf("same-ref edit ETag not updated: %q %q", etag, nextETag)
	}
	if w := scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+subOut.ID, managerTestKey, "", "", change, map[string]string{"If-Match": nextETag}); w.Code != http.StatusOK {
		t.Fatalf("management key change template ref status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/files/"+fileA, writeTok.Token, "", "", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("scoped token read other file status=%d body=%s", w.Code, w.Body.String())
	}
}
