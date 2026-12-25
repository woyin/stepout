package manager

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// shareCacheGet 通过真实 HTTP 请求旧命名分享并返回状态码、正文与响应头。
func shareCacheGet(t *testing.T, ts *httptest.Server, target string) (int, string, http.Header) {
	t.Helper()
	resp, err := ts.Client().Get(ts.URL + target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", target, err)
	}
	return resp.StatusCode, string(raw), resp.Header
}

// shareCacheAssertRepeated 重复请求旧分享，严格断言每次正文只包含期望内容。
func shareCacheAssertRepeated(t *testing.T, ts *httptest.Server, target, want, reject string, times int) {
	t.Helper()
	for i := 0; i < times; i++ {
		code, body, hdr := shareCacheGet(t, ts, target)
		if code != http.StatusOK || !strings.Contains(body, want) || strings.Contains(body, reject) {
			t.Fatalf("iter=%d status=%d cache=%q body=%s", i, code, hdr.Get("X-ScriptHub-Cache"), body)
		}
	}
}

// TestOldNamedShareCacheRefreshesAfterUpdate 验证旧命名分享在资源更新后立即返回新内容且核销语义不变。
func TestOldNamedShareCacheRefreshesAfterUpdate(t *testing.T) {
	h := newTestHandler(t, nil)
	oldContent := "trojan://pass@host.example:443#share-old"
	id := create(t, h, "subscriptions", Spec{Name: "share-cache-sub", Source: "local", Content: oldContent})
	ts := httptest.NewServer(h)
	defer ts.Close()
	token := stepoutToken(t, h, map[string]any{"type": "sub", "name": "share-cache-sub", "count": 0})
	target := "/share/sub/share-cache-sub?token=" + token
	code, body, hdr := shareCacheGet(t, ts, target)
	if code != http.StatusOK || !strings.Contains(body, "share-old") || hdr.Get("X-ScriptHub-Cache") == "HIT" {
		t.Fatalf("warm share status=%d cache=%q body=%s", code, hdr.Get("X-ScriptHub-Cache"), body)
	}
	if code, body, hdr = shareCacheGet(t, ts, target); code != http.StatusOK || !strings.Contains(body, "share-old") || hdr.Get("X-ScriptHub-Cache") != "HIT" {
		t.Fatalf("cached share status=%d cache=%q body=%s", code, hdr.Get("X-ScriptHub-Cache"), body)
	}
	oldRecord, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	updated := oldRecord.Spec
	updated.Content = "trojan://pass@host.example:443#share-new"
	if r := request(t, h, "PUT", "/manage/"+testKey+"/api/subscriptions/"+id, updated); r.Code != http.StatusOK {
		t.Fatalf("native update status=%d body=%s", r.Code, r.Body.String())
	}
	newRecord, err := h.store.Get("subscriptions", id)
	if err != nil || outputKey(oldRecord, "clash") == outputKey(newRecord, "clash") {
		t.Fatalf("revision cache key did not change err=%v", err)
	}
	code, body, hdr = shareCacheGet(t, ts, target)
	if code != http.StatusOK || !strings.Contains(body, "share-new") || strings.Contains(body, "share-old") || hdr.Get("X-ScriptHub-Cache") == "HIT" {
		t.Fatalf("post-update share status=%d cache=%q body=%s", code, hdr.Get("X-ScriptHub-Cache"), body)
	}
	if code, body, hdr = shareCacheGet(t, ts, target); code != http.StatusOK || !strings.Contains(body, "share-new") || hdr.Get("X-ScriptHub-Cache") != "HIT" {
		t.Fatalf("post-update cached share status=%d cache=%q body=%s", code, hdr.Get("X-ScriptHub-Cache"), body)
	}
	shareCacheAssertRepeated(t, ts, target, "share-new", "share-old", 20)
	third := "trojan://pass@host.example:443#share-third"
	if r := request(t, h, "PATCH", "/"+testKey+"/api/sub/share-cache-sub", map[string]any{"content": third}); r.Code != http.StatusOK {
		t.Fatalf("compat update status=%d body=%s", r.Code, r.Body.String())
	}
	shareCacheAssertRepeated(t, ts, target, "share-third", "share-new", 10)
	studioContent := "trojan://pass@host.example:443#share-studio"
	studioView := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/subscriptions/"+id)
	if studioView.Code != http.StatusOK {
		t.Fatalf("studio read status=%d body=%s", studioView.Code, studioView.Body.String())
	}
	studioBody := fmt.Sprintf(`{"name":"share-cache-sub","source":"local","content":%q}`, studioContent)
	if r := studioPutWithMatch(t, h, "/api/v1/subscriptions/"+id, studioView.Header().Get("ETag"), studioBody); r.Code != http.StatusOK {
		t.Fatalf("studio update status=%d body=%s", r.Code, r.Body.String())
	}
	shareCacheAssertRepeated(t, ts, target, "share-studio", "share-third", 10)
	quota := stepoutToken(t, h, map[string]any{"type": "sub", "name": "share-cache-sub", "count": 1})
	quotaTarget := "/share/sub/share-cache-sub?token=" + quota
	if code, body, _ = shareCacheGet(t, ts, quotaTarget); code != http.StatusOK || !strings.Contains(body, "share-studio") {
		t.Fatalf("quota share status=%d body=%s", code, body)
	}
	if code, _, _ = shareCacheGet(t, ts, quotaTarget); code != http.StatusNotFound {
		t.Fatalf("reused quota token status=%d", code)
	}
}
