package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// legacyRedirectRequest 构造旧管理页请求，可选伪造 Host 与转发主机头。
func legacyRedirectRequest(t *testing.T, h *Handler, method, target, host string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	if host != "" {
		req.Host = host
		req.Header.Set("X-Forwarded-Host", host)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// assertStudioRedirect 校验固定同源重定向的状态、目标、空正文、隐私响应头与无 CORS。
func assertStudioRedirect(t *testing.T, rec *httptest.ResponseRecorder, label string) {
	t.Helper()
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "/studio/" {
		t.Fatalf("%s redirect = %d %q", label, rec.Code, rec.Header().Get("Location"))
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("%s redirect served a body: %q", label, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("%s redirect missing privacy headers", label)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("%s redirect exposed CORS header", label)
	}
}

// assertLegacyManageRedirect 验证旧 /manage/<key>/ 书签只做固定同源重定向，错误密钥与其他方法被拒绝。
func assertLegacyManageRedirect(t *testing.T, h *Handler) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		assertStudioRedirect(t, legacyRedirectRequest(t, h, method, "/manage/"+testKey+"/", ""), method)
	}
	hostile := legacyRedirectRequest(t, h, http.MethodGet, "/manage/"+testKey+"/?next=https%3A%2F%2Fevil.example&key="+testKey, "evil.example")
	assertStudioRedirect(t, hostile, "hostile-query")
	loc := hostile.Header().Get("Location")
	if strings.Contains(loc, testKey) || strings.Contains(loc, "evil") {
		t.Fatalf("legacy redirect leaked key or host: %q", loc)
	}
	wrong := legacyRedirectRequest(t, h, http.MethodGet, "/manage/not-the-key/", "")
	if wrong.Code != http.StatusNotFound || wrong.Header().Get("Location") != "" {
		t.Fatalf("wrong key legacy page = %d %q", wrong.Code, wrong.Header().Get("Location"))
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if rec := request(t, h, method, "/manage/"+testKey+"/", nil); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s legacy page = %d", method, rec.Code)
		}
	}
}

// studioPutWithMatch 通过工作台路由发送带 If-Match 的条件更新请求。
func studioPutWithMatch(t *testing.T, h *Handler, path, ifMatch, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", ifMatch)
	rec := httptest.NewRecorder()
	h.Studio(rec, req)
	return rec
}

// TestLegacyCompatStudioVersionAndAuditReuse 验证旧兼容入口与工作台共用同一资源、版本历史与审计。
func TestLegacyCompatStudioVersionAndAuditReuse(t *testing.T) {
	h := newTestHandler(t, nil)
	assertLegacyManageRedirect(t, h)
	created := request(t, h, http.MethodPost, "/"+testKey+"/api/subs", map[string]any{"name": "legacy-sub", "source": "local", "content": stepoutClashNodes})
	if created.Code != http.StatusCreated {
		t.Fatalf("legacy create sub: %d %s", created.Code, created.Body.String())
	}
	record, err := h.store.subStoreGet("subscriptions", "legacy-sub")
	if err != nil {
		t.Fatalf("lookup legacy sub: %v", err)
	}
	studioRead := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/subscriptions/"+record.ID)
	if studioRead.Code != http.StatusOK || !strings.Contains(studioRead.Body.String(), "legacy-sub") {
		t.Fatalf("studio read legacy resource: %d %s", studioRead.Code, studioRead.Body.String())
	}
	etag := studioRead.Header().Get("ETag")
	updated := studioPutWithMatch(t, h, "/api/v1/subscriptions/"+record.ID, etag, `{"name":"legacy-sub","source":"local","content":"updated-by-studio"}`)
	if updated.Code != http.StatusOK {
		t.Fatalf("studio update: %d %s", updated.Code, updated.Body.String())
	}
	versions := versionRequest(t, h, http.MethodGet, "/manage/"+testKey+"/api/subscriptions/"+record.ID+"/versions", "")
	var metas []VersionMeta
	if err := json.Unmarshal(versions.Body.Bytes(), &metas); err != nil || len(metas) < 2 || versions.Header().Get("ETag") != updated.Header().Get("ETag") {
		t.Fatalf("legacy versions after studio update: %v %s", err, versions.Body.String())
	}
	old := metas[len(metas)-1].Version
	diff := versionRequest(t, h, http.MethodGet, "/manage/"+testKey+"/api/subscriptions/"+record.ID+"/versions/"+old+"/diff", "")
	if diff.Code != http.StatusOK || !strings.Contains(diff.Body.String(), "changedFields") {
		t.Fatalf("legacy diff: %d %s", diff.Code, diff.Body.String())
	}
	audit := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/audit")
	if audit.Code != http.StatusOK || !strings.Contains(audit.Body.String(), "更新订阅") {
		t.Fatalf("audit after studio write: %d %s", audit.Code, audit.Body.String())
	}
	if strings.Contains(audit.Body.String(), "legacy-sub") || strings.Contains(audit.Body.String(), "updated-by-studio") {
		t.Fatalf("audit leaked resource name or content: %s", audit.Body.String())
	}
}

// TestStudioGrantLegacyVisibilityReuse 验证工作台签发的分享授权在旧入口与命名分享中立即可用并保持核销语义。
func TestStudioGrantLegacyVisibilityReuse(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "grant-sub", Source: "local", Content: stepoutClashNodes})
	token, id := deviceIssueToken(t, h, map[string]any{"type": "sub", "name": "grant-sub", "count": 1})
	legacyList := request(t, h, http.MethodGet, "/"+testKey+"/api/tokens", nil)
	if legacyList.Code != http.StatusOK || !strings.Contains(legacyList.Body.String(), id) || strings.Contains(legacyList.Body.String(), token) {
		t.Fatalf("legacy token list: %d %s", legacyList.Code, legacyList.Body.String())
	}
	share := "/share/sub/grant-sub?token=" + token
	if r := request(t, h, http.MethodGet, share, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "one") {
		t.Fatalf("named share after studio issue: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, http.MethodGet, share, nil); r.Code != http.StatusNotFound {
		t.Fatalf("limited token reused: %d", r.Code)
	}
	studioList := deviceListTokens(t, h)
	if len(studioList) != 1 || studioList[0]["id"] != id || studioList[0]["used"] != float64(1) {
		t.Fatalf("studio token view after legacy consumption: %+v", studioList)
	}
}
