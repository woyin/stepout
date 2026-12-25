package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// stepoutShareGet 发起不带工作台上下文的分发请求，模拟公开分享访问。
func stepoutShareGet(t *testing.T, h *Handler, path, ua string) *httptest.ResponseRecorder {
	t.Helper()
	req := newShareRequest(t, path, ua)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// collectionNameCreate 通过工作台兼容入口创建组合订阅并返回名称。
func collectionNameCreate(t *testing.T, h *Handler, name string) {
	t.Helper()
	r := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/collections", map[string]any{"name": name, "subscriptions": []string{"src-enc"}})
	if r.Code != http.StatusCreated {
		t.Fatalf("create collection %q status=%d body=%s", name, r.Code, r.Body.String())
	}
}

// TestCollectionNameEscapedDownloadCheckAndShare 验证含斜杠中文组合名的下载、检查与分享。
func TestCollectionNameEscapedDownloadCheckAndShare(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "src-enc", Source: "local", Content: stepoutClashNodes})
	name := "组/合 100%+#?"
	collectionNameCreate(t, h, name)
	escaped := url.PathEscape(name)
	downloadPath := "/api/v1/download/collection/" + escaped
	check := stepoutStudioDo(t, h, http.MethodGet, downloadPath+"?target=auto&format=nodes&check=1", "", "")
	if check.Code != http.StatusOK {
		t.Fatalf("collection check status=%d body=%s", check.Code, check.Body.String())
	}
	out := exportModeDecode(t, check.Body.Bytes())
	if !out.OK || out.Target != "clash" || out.Format != "nodes" {
		t.Fatalf("collection check result unexpected: %+v", out)
	}
	profile := stepoutStudioDo(t, h, http.MethodGet, downloadPath+"?target=surge&format=profile", "", "")
	if profile.Code != http.StatusOK || !strings.Contains(profile.Body.String(), "[General]") {
		t.Fatalf("collection surge profile failed: %d %.200s", profile.Code, profile.Body.String())
	}
	bad := stepoutStudioDo(t, h, http.MethodGet, downloadPath+"?target=clash&format=profile&check=1", "", "")
	if bad.Code != http.StatusUnprocessableEntity || exportModeDecode(t, bad.Body.Bytes()).Code != "profile_unsupported" {
		t.Fatalf("collection clash profile check unexpected: %d %s", bad.Code, bad.Body.String())
	}
	list := stepoutStudioDo(t, h, http.MethodGet, "/api/v1/collection/"+escaped, "", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), name) {
		t.Fatalf("escaped collection read failed: %d %.200s", list.Code, list.Body.String())
	}
	issued := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/token", map[string]any{
		"type": "col", "name": name, "target": "surge", "format": "profile", "options": map[string]any{"mode": "none"},
	})
	if issued.Code != http.StatusOK {
		t.Fatalf("issue col token status=%d body=%s", issued.Code, issued.Body.String())
	}
	var env struct {
		Status string `json:"status"`
		Data   struct {
			Path string `json:"path"`
			ID   string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(issued.Body.Bytes(), &env); err != nil || env.Status != "success" || env.Data.Path == "" {
		t.Fatalf("decode issue: %v %s", err, issued.Body.String())
	}
	shared := stepoutShareGet(t, h, env.Data.Path, "")
	if shared.Code != http.StatusOK || !strings.Contains(shared.Body.String(), "[General]") {
		t.Fatalf("named collection share failed: %d %.200s", shared.Code, shared.Body.String())
	}
}
