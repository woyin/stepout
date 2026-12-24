package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// versionDiffViaStudio 通过工作台 /api/v1 路径发起差异预览请求，覆盖真实路由与鉴权链路。
func versionDiffViaStudio(t *testing.T, h *Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	h.Studio(rec, req)
	return rec
}

// versionDiffUpdate 使用 If-Match 更新资源并返回响应记录器。
func versionDiffUpdate(t *testing.T, h *Handler, path, ifMatch, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", ifMatch)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// versionDiffOldVersion 返回版本列表中最早（非当前）的版本号。
func versionDiffOldVersion(t *testing.T, h *Handler, base, id string) string {
	t.Helper()
	list := versionRequest(t, h, http.MethodGet, base+id+"/versions", "")
	if list.Code != 200 {
		t.Fatalf("versions: %d %s", list.Code, list.Body.String())
	}
	var metas []VersionMeta
	if err := json.Unmarshal(list.Body.Bytes(), &metas); err != nil {
		t.Fatalf("versions body: %v %s", err, list.Body.String())
	}
	if len(metas) < 2 {
		t.Fatalf("expected at least two versions: %+v", metas)
	}
	for _, meta := range metas {
		if !meta.Current {
			return meta.Version
		}
	}
	t.Fatalf("no historical version: %+v", metas)
	return ""
}

// TestVersionDiffContentStatsAndETag 验证正文差异行数统计、当前 ETag 与内容不泄漏。
func TestVersionDiffContentStatsAndETag(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/manage/" + testKey + "/api/subscriptions/"
	secret := "TOPSECRET_DIFF_ALPHA_9371"
	id := create(t, h, "subscriptions", Spec{Name: "diffsub", Source: "local", Content: "line-one\n" + secret})
	first := versionRequest(t, h, http.MethodGet, base+id, "")
	etag1 := first.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("missing initial ETag")
	}
	body := `{"name":"diffsub","source":"local","content":"line-one\n` + secret + `\nline-three"}`
	putRec := versionDiffUpdate(t, h, base+id, etag1, body)
	if putRec.Code != 200 {
		t.Fatalf("update: %d %s", putRec.Code, putRec.Body.String())
	}
	etag2 := putRec.Header().Get("ETag")
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("update ETag unchanged: %q %q", etag1, etag2)
	}
	oldVersion := versionDiffOldVersion(t, h, base, id)
	diff := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/subscriptions/"+id+"/versions/"+oldVersion+"/diff")
	if diff.Code != 200 {
		t.Fatalf("diff: %d %s", diff.Code, diff.Body.String())
	}
	if diff.Header().Get("ETag") != etag2 {
		t.Fatalf("diff ETag %q want %q", diff.Header().Get("ETag"), etag2)
	}
	var parsed VersionDiff
	if err := json.Unmarshal(diff.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("diff must be bare object: %v %s", err, diff.Body.String())
	}
	if len(parsed.ChangedFields) != 1 || parsed.ChangedFields[0] != "正文" {
		t.Fatalf("changedFields: %+v", parsed.ChangedFields)
	}
	if parsed.AddedLines != 1 || parsed.RemovedLines != 0 {
		t.Fatalf("line stats added=%d removed=%d", parsed.AddedLines, parsed.RemovedLines)
	}
	for _, leaked := range []string{secret, "line-one", "line-three", "diffsub"} {
		if strings.Contains(diff.Body.String(), leaked) {
			t.Fatalf("diff leaked sensitive value %q: %s", leaked, diff.Body.String())
		}
	}
}

// TestVersionDiffWhitelistNoSensitiveLeak 验证固定字段白名单不返回用户可控键名与敏感值。
func TestVersionDiffWhitelistNoSensitiveLeak(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/manage/" + testKey + "/api/subscriptions/"
	headerName := "X-Secret-Header-Name"
	headerValue := "HEADERVALUE_8821"
	urlToken := "TOKENVALUE_5541"
	id := create(t, h, "subscriptions", Spec{
		Name:    "remotesub",
		Source:  "remote",
		URLs:    []string{"https://example.com/secretpath?token=" + urlToken},
		Headers: map[string]string{headerName: headerValue},
	})
	first := versionRequest(t, h, http.MethodGet, base+id, "")
	etag1 := first.Header().Get("ETag")
	body := `{"name":"remotesub","source":"remote","urls":["https://example.com/other?token=NEWURLTOKEN_9911"],"headers":{"` + headerName + `":"NEW_HEADER_7731"}}`
	putRec := versionDiffUpdate(t, h, base+id, etag1, body)
	if putRec.Code != 200 {
		t.Fatalf("update: %d %s", putRec.Code, putRec.Body.String())
	}
	oldVersion := versionDiffOldVersion(t, h, base, id)
	diff := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/subscriptions/"+id+"/versions/"+oldVersion+"/diff")
	if diff.Code != 200 {
		t.Fatalf("diff: %d %s", diff.Code, diff.Body.String())
	}
	var parsed VersionDiff
	if err := json.Unmarshal(diff.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("diff body: %v %s", err, diff.Body.String())
	}
	joined := strings.Join(parsed.ChangedFields, ",")
	if !strings.Contains(joined, "订阅地址") || !strings.Contains(joined, "请求头") {
		t.Fatalf("changedFields: %+v", parsed.ChangedFields)
	}
	for _, leaked := range []string{headerName, headerValue, urlToken, "secretpath", "example.com", "NEWURLTOKEN_9911", "NEW_HEADER_7731"} {
		if strings.Contains(diff.Body.String(), leaked) {
			t.Fatalf("diff leaked sensitive value %q: %s", leaked, diff.Body.String())
		}
	}
}

// TestVersionDiffIsolationAndMethods 验证跨资源隔离、未知版本、方法限制与只读语义。
func TestVersionDiffIsolationAndMethods(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/manage/" + testKey + "/api/subscriptions/"
	id := create(t, h, "subscriptions", Spec{Name: "diffa", Source: "local", Content: "alpha"})
	other := create(t, h, "subscriptions", Spec{Name: "diffb", Source: "local", Content: "beta"})
	first := versionRequest(t, h, http.MethodGet, base+id, "")
	putRec := versionDiffUpdate(t, h, base+id, first.Header().Get("ETag"), `{"name":"diffa","source":"local","content":"alpha\nbeta"}`)
	if putRec.Code != 200 {
		t.Fatalf("update: %d %s", putRec.Code, putRec.Body.String())
	}
	oldVersion := versionDiffOldVersion(t, h, base, id)
	if r := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/subscriptions/"+other+"/versions/"+oldVersion+"/diff"); r.Code != http.StatusNotFound {
		t.Fatalf("cross resource diff: %d %s", r.Code, r.Body.String())
	}
	if r := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/subscriptions/"+id+"/versions/"+"00000000000000000000000000000000"+"/diff"); r.Code != http.StatusNotFound {
		t.Fatalf("unknown version diff: %d %s", r.Code, r.Body.String())
	}
	if r := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/subscriptions/"+id+"/versions/not-a-version/diff"); r.Code != http.StatusNotFound {
		t.Fatalf("malformed version diff: %d %s", r.Code, r.Body.String())
	}
	if r := versionDiffViaStudio(t, h, http.MethodPost, "/api/v1/subscriptions/"+id+"/versions/"+oldVersion+"/diff"); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("diff POST: %d %s", r.Code, r.Body.String())
	}
	if r := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/files/"+id+"/versions/"+oldVersion+"/diff"); r.Code != http.StatusNotFound {
		t.Fatalf("kind mismatch diff: %d %s", r.Code, r.Body.String())
	}
	still, _ := h.store.Get("subscriptions", id)
	if still.Spec.Content != "alpha\nbeta" {
		t.Fatal("diff mutated current content")
	}
	list := versionRequest(t, h, http.MethodGet, base+id+"/versions", "")
	var metas []VersionMeta
	if err := json.Unmarshal(list.Body.Bytes(), &metas); err != nil || len(metas) != 2 {
		t.Fatalf("diff changed version count: %v %+v", err, metas)
	}
}

// TestVersionDiffCompatFieldConservative 验证兼容扩展字段差异保守标明且不回显键值。
func TestVersionDiffCompatFieldConservative(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/manage/" + testKey + "/api/subscriptions/"
	id := create(t, h, "subscriptions", Spec{Name: "diffcompat", Source: "local", Content: "stable"})
	rec, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	rec.SubStore = map[string]json.RawMessage{"secretExtKey": json.RawMessage(`"secretExtValue"`)}
	rec.UpdatedAt = time.Now().UTC().Add(time.Second)
	h.store.mu.Lock()
	putErr := h.store.putWithHistory(rec, false)
	h.store.mu.Unlock()
	if putErr != nil {
		t.Fatalf("write substore: %v", putErr)
	}
	oldVersion := versionDiffOldVersion(t, h, base, id)
	diff := versionDiffViaStudio(t, h, http.MethodGet, "/api/v1/subscriptions/"+id+"/versions/"+oldVersion+"/diff")
	if diff.Code != 200 {
		t.Fatalf("diff: %d %s", diff.Code, diff.Body.String())
	}
	var parsed VersionDiff
	if err := json.Unmarshal(diff.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("diff body: %v %s", err, diff.Body.String())
	}
	if len(parsed.ChangedFields) != 1 || parsed.ChangedFields[0] != "兼容字段" {
		t.Fatalf("changedFields: %+v", parsed.ChangedFields)
	}
	if parsed.AddedLines != 0 || parsed.RemovedLines != 0 {
		t.Fatalf("line stats: %+v", parsed)
	}
	for _, leaked := range []string{"secretExtKey", "secretExtValue"} {
		if strings.Contains(diff.Body.String(), leaked) {
			t.Fatalf("diff leaked compat value %q: %s", leaked, diff.Body.String())
		}
	}
}

// TestDiffLineStats 覆盖行差异统计的线性前缀/后缀裁剪边界。
func TestDiffLineStats(t *testing.T) {
	cases := []struct {
		name           string
		oldText        string
		newText        string
		added, removed int
	}{
		{"both empty", "", "", 0, 0},
		{"identical", "a\nb", "a\nb", 0, 0},
		{"append", "a\nb", "a\nb\nc", 1, 0},
		{"prepend", "a\nb", "z\na\nb", 1, 0},
		{"middle change", "a\nb\nc", "a\nx\nc", 1, 1},
		{"reorder", "a\nb", "b\na", 2, 2},
		{"remove all", "a\nb\nc", "", 0, 3},
		{"add all", "", "a\nb\nc", 3, 0},
		{"trailing newline ignored", "a\nb\n", "a\nb", 0, 0},
	}
	for _, tc := range cases {
		added, removed := diffLineStats(tc.oldText, tc.newText)
		if added != tc.added || removed != tc.removed {
			t.Fatalf("%s: added=%d removed=%d want added=%d removed=%d", tc.name, added, removed, tc.added, tc.removed)
		}
	}
}
