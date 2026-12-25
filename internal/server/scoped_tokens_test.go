package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const scopedTokenFileForTest = "stepout-api-tokens.json"

type scopedTestToken struct {
	ID         string `json:"id"`
	Token      string `json:"token"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	ResourceID string `json:"resourceId"`
	Permission string `json:"permission"`
	ExpiresAt  string `json:"expiresAt"`
	LastUsedAt string `json:"lastUsedAt"`
	Used       bool   `json:"used"`
}

func scopedDo(t *testing.T, s *Server, method, path, bearer, cookie, origin, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = adminSite
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != "" {
		req.Header.Set("Cookie", sessionCookieName+"="+cookie)
	}
	if origin != "" {
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Origin", origin)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func scopedCreateResource(t *testing.T, s *Server, key, kind, name, content string) string {
	t.Helper()
	body := `{"name":"` + name + `","source":"local","content":"` + content + `"}`
	w := scopedDo(t, s, http.MethodPost, "/api/v1/"+kind, key, "", "", body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create resource status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("create resource body=%s", w.Body.String())
	}
	return out.ID
}

func scopedIssue(t *testing.T, s *Server, key string, headers map[string]string, body string) scopedTestToken {
	t.Helper()
	w := scopedDo(t, s, http.MethodPost, "/api/v1/api-tokens", key, "", "", body, headers)
	if w.Code != http.StatusCreated {
		t.Fatalf("issue token status=%d body=%s", w.Code, w.Body.String())
	}
	var out scopedTestToken
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" || out.Token == "" {
		t.Fatalf("issue token body=%s", w.Body.String())
	}
	return out
}

func scopedList(t *testing.T, s *Server, key string, headers map[string]string) []scopedTestToken {
	t.Helper()
	w := scopedDo(t, s, http.MethodGet, "/api/v1/api-tokens", key, "", "", "", headers)
	if w.Code != http.StatusOK {
		t.Fatalf("list tokens status=%d body=%s", w.Code, w.Body.String())
	}
	var rows []scopedTestToken
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || rows == nil {
		t.Fatalf("list tokens body=%s", w.Body.String())
	}
	return rows
}

func TestScopedTokenLifecycleAndIsolation(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	mainID := scopedCreateResource(t, s, managerTestKey, "subscriptions", "main-sub", "main-v1")
	otherID := scopedCreateResource(t, s, managerTestKey, "subscriptions", "other-sub", "other-v1")
	mainTok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"main-read","kind":"subscriptions","resourceId":"`+mainID+`","permission":"read","days":7}`)
	if mainTok.Token == mainTok.ID || len(mainTok.Token) < 40 {
		t.Fatalf("weak credential: %+v", mainTok)
	}
	rows := scopedList(t, s, managerTestKey, nil)
	if len(rows) != 1 || rows[0].ID != mainTok.ID || rows[0].Name != "main-read" || rows[0].Kind != "subscriptions" || rows[0].ResourceID != mainID || rows[0].Permission != "read" || rows[0].Used {
		t.Fatalf("unexpected main list: %+v", rows)
	}
	if _, err := time.Parse(time.RFC3339, rows[0].ExpiresAt); err != nil {
		t.Fatalf("expiresAt not RFC3339: %q", rows[0].ExpiresAt)
	}
	rawFile, err := os.ReadFile(filepath.Join(cfg.ManagerDataDir, scopedTokenFileForTest))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawFile), mainTok.Token) {
		t.Fatal("plaintext token persisted")
	}
	info, err := os.Stat(filepath.Join(cfg.ManagerDataDir, scopedTokenFileForTest))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("token file mode=%v err=%v", info, err)
	}
	dirInfo, err := os.Stat(cfg.ManagerDataDir)
	if err != nil || dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("data dir mode=%v err=%v", dirInfo, err)
	}
	w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+mainID, mainTok.Token, "", "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "main-v1") {
		t.Fatalf("token read status=%d body=%s", w.Code, w.Body.String())
	}
	rows = scopedList(t, s, managerTestKey, nil)
	if len(rows) != 1 || !rows[0].Used {
		t.Fatalf("used not recorded: %+v", rows)
	}
	if _, err := time.Parse(time.RFC3339, rows[0].LastUsedAt); err != nil {
		t.Fatalf("lastUsedAt not RFC3339: %q", rows[0].LastUsedAt)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+otherID, mainTok.Token, "", "", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("token on other resource status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/api-tokens", altKey, "", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("legacy key token list status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/api-tokens", managerTestKey, "", "", "", map[string]string{"X-Stepout-Space": "substore"}); w.Code != http.StatusBadRequest {
		t.Fatalf("space header token list status=%d body=%s", w.Code, w.Body.String())
	}
	otherTok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"other-read","kind":"subscriptions","resourceId":"`+otherID+`","permission":"read","days":3}`)
	all := scopedList(t, s, managerTestKey, nil)
	listed := map[string]bool{}
	for _, row := range all {
		listed[row.ID] = true
	}
	if len(all) != 2 || !listed[mainTok.ID] || !listed[otherTok.ID] {
		t.Fatalf("single store token list mismatch: %+v", all)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+otherID, otherTok.Token, "", "", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "other-v1") {
		t.Fatalf("other token read status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+mainID, otherTok.Token, "", "", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("other token on main resource status=%d", w.Code)
	}
	denied := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/api-tokens", ""},
		{http.MethodGet, "/api/v1/backend", ""},
		{http.MethodGet, "/api/v1/spaces", ""},
		{http.MethodGet, "/api/v1/passkeys", ""},
		{http.MethodGet, "/api/v1/audit", ""},
		{http.MethodGet, "/api/v1/subscriptions/" + mainID + "/export", ""},
		{http.MethodGet, "/api/v1/subscriptions/" + mainID + "?x=1", ""},
		{http.MethodGet, "/api/v1/sub/anything", ""},
		{http.MethodGet, "/api/v1/files/" + mainID, ""},
		{http.MethodPost, "/api/v1/subscriptions/" + mainID, `{"name":"x","source":"local","content":"y"}`},
		{http.MethodDelete, "/api/v1/subscriptions/" + mainID, ""},
	}
	for _, tc := range denied {
		if w := scopedDo(t, s, tc.method, tc.path, mainTok.Token, "", "", tc.body, nil); w.Code != http.StatusForbidden {
			t.Fatalf("denied %s %s status=%d body=%s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
	_, cookie := sessionLogin(t, s, managerTestKey, true)
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/backend", mainTok.Token, cookie.Value, "", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("scoped token downgraded to cookie status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/backend", "invalid-token", cookie.Value, "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid bearer downgraded to cookie status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions", managerTestKey, "", "", "", nil); w.Code != http.StatusOK {
		t.Fatalf("management bearer compatibility status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/spaces", managerTestKey, "", "", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("legacy spaces endpoint must be offline status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestScopedTokenConditionalWriteAndRevoke(t *testing.T) {
	s := openApp(t, managerConfig(t))
	id := scopedCreateResource(t, s, managerTestKey, "subscriptions", "write-sub", "v1")
	writeTok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"writer","kind":"subscriptions","resourceId":"`+id+`","permission":"write","days":5}`)
	readTok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"reader","kind":"subscriptions","resourceId":"`+id+`","permission":"read","days":5}`)
	w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+id, writeTok.Token, "", "", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("write token GET status=%d body=%s", w.Code, w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	body := `{"name":"write-sub","source":"local","content":"v2"}`
	if w := scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+id, readTok.Token, "", "", body, map[string]string{"If-Match": etag}); w.Code != http.StatusForbidden {
		t.Fatalf("read token PUT status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+id, writeTok.Token, "", "", body, nil); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("PUT without If-Match status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+id, writeTok.Token, "", "", body, map[string]string{"If-Match": "stale"}); w.Code != http.StatusConflict {
		t.Fatalf("PUT stale If-Match status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodPut, "/api/v1/subscriptions/"+id, writeTok.Token, "", "", body, map[string]string{"If-Match": etag}); w.Code != http.StatusOK {
		t.Fatalf("conditional PUT status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+id, readTok.Token, "", "", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "v2") {
		t.Fatalf("read after PUT status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodDelete, "/api/v1/api-tokens/"+writeTok.ID, managerTestKey, "", "https://evil.example", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin delete status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodDelete, "/api/v1/api-tokens/"+writeTok.ID, managerTestKey, "", "https://"+adminSite, "", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete token status=%d body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+id, writeTok.Token, "", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token status=%d", w.Code)
	}
	if rows := scopedList(t, s, managerTestKey, nil); len(rows) != 1 || rows[0].ID != readTok.ID {
		t.Fatalf("revoked token still listed: %+v", rows)
	}
	if w := scopedDo(t, s, http.MethodDelete, "/api/v1/api-tokens/missing", managerTestKey, "", "", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("delete missing status=%d", w.Code)
	}
}

func TestScopedTokenRestartRotationAndExpiry(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	mainID := scopedCreateResource(t, s, managerTestKey, "subscriptions", "restart-main", "m1")
	fileID := scopedCreateResource(t, s, managerTestKey, "files", "restart-file", "f1")
	mainTok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"main","kind":"subscriptions","resourceId":"`+mainID+`","permission":"read","days":10}`)
	fileTok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"file","kind":"files","resourceId":"`+fileID+`","permission":"read","days":10}`)
	s.Shutdown(context.Background())
	s2 := openApp(t, cfg)
	if w := scopedDo(t, s2, http.MethodGet, "/api/v1/subscriptions/"+mainID, mainTok.Token, "", "", "", nil); w.Code != http.StatusOK {
		t.Fatalf("main token after restart status=%d", w.Code)
	}
	if w := scopedDo(t, s2, http.MethodGet, "/api/v1/files/"+fileID, fileTok.Token, "", "", "", nil); w.Code != http.StatusOK {
		t.Fatalf("file token after restart status=%d", w.Code)
	}
	rotate := scopedDo(t, s2, http.MethodPut, "/api/v1/backend", managerTestKey, "", "", `{"rotate":true}`, nil)
	if rotate.Code != http.StatusOK {
		t.Fatalf("rotate backend status=%d body=%s", rotate.Code, rotate.Body.String())
	}
	var rotated struct {
		Key     string `json:"key"`
		Enabled bool   `json:"enabled"`
	}
	if err := json.Unmarshal(rotate.Body.Bytes(), &rotated); err != nil || !rotated.Enabled || rotated.Key == "" || rotated.Key == altKey || rotated.Key == managerTestKey {
		t.Fatalf("unexpected rotated backend body=%s", rotate.Body.String())
	}
	if w := scopedDo(t, s2, http.MethodGet, "/api/v1/files/"+fileID, fileTok.Token, "", "", "", nil); w.Code != http.StatusOK {
		t.Fatalf("file token affected by backend rotation status=%d", w.Code)
	}
	if w := scopedDo(t, s2, http.MethodGet, "/api/v1/subscriptions/"+mainID, mainTok.Token, "", "", "", nil); w.Code != http.StatusOK {
		t.Fatalf("subscription token affected by backend rotation status=%d", w.Code)
	}
	if w := scopedDo(t, s2, http.MethodGet, "/api/v1/api-tokens", rotated.Key, "", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("rotated legacy key token list status=%d", w.Code)
	}
	if w := shortRequest(t, s2, subSite, http.MethodGet, "/"+altKey+"/api/files", "", ""); w.Code == http.StatusOK {
		t.Fatal("old legacy key still accepted after rotation")
	}
	if w := shortRequest(t, s2, subSite, http.MethodGet, "/"+rotated.Key+"/api/files", "", ""); w.Code != http.StatusOK {
		t.Fatalf("rotated legacy key compat status=%d body=%s", w.Code, w.Body.String())
	}
	s2.Shutdown(context.Background())

	rotatedKey := "rotated-main-key-0123456789abcdefghijklmnop"
	cfg3 := managerConfig(t)
	cfg3.ManagerDataDir = cfg.ManagerDataDir
	cfg3.CacheDir = cfg.CacheDir
	cfg3.ManagerBackendKey = rotatedKey
	s3 := openApp(t, cfg3)
	if w := scopedDo(t, s3, http.MethodGet, "/api/v1/subscriptions/"+mainID, mainTok.Token, "", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("subscription token after main key rotation status=%d", w.Code)
	}
	if w := scopedDo(t, s3, http.MethodGet, "/api/v1/files/"+fileID, fileTok.Token, "", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("file token after main key rotation status=%d", w.Code)
	}
	s3.Shutdown(context.Background())

	// 篡改持久化文件为已过期并重启，验证过期拒绝与列表过滤。
	path := filepath.Join(cfg.ManagerDataDir, scopedTokenFileForTest)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	tokens, _ := saved["tokens"].([]any)
	for _, item := range tokens {
		rec, _ := item.(map[string]any)
		if rec != nil {
			rec["expiresAt"] = time.Now().Add(-time.Hour).Unix()
		}
	}
	raw, _ = json.Marshal(saved)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg4 := managerConfig(t)
	cfg4.ManagerDataDir = cfg.ManagerDataDir
	cfg4.CacheDir = cfg.CacheDir
	cfg4.ManagerBackendKey = managerTestKey
	s4 := openApp(t, cfg4)
	if w := scopedDo(t, s4, http.MethodGet, "/api/v1/subscriptions/"+mainID, mainTok.Token, "", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expired token status=%d", w.Code)
	}
	if rows := scopedList(t, s4, managerTestKey, nil); len(rows) != 0 {
		t.Fatalf("expired tokens listed: %+v", rows)
	}
	s4.Shutdown(context.Background())
}

func TestScopedTokenValidationAndFailClosed(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	id := scopedCreateResource(t, s, managerTestKey, "subscriptions", "valid", "x")
	bad := []string{
		`{"name":"","kind":"subscriptions","resourceId":"` + id + `","permission":"read","days":1}`,
		`{"name":"x","kind":"collections","resourceId":"` + id + `","permission":"read","days":1}`,
		`{"name":"x","kind":"subscriptions","resourceId":"` + id + `","permission":"admin","days":1}`,
		`{"name":"x","kind":"subscriptions","resourceId":"` + id + `","permission":"read","days":0}`,
		`{"name":"x","kind":"subscriptions","resourceId":"` + id + `","permission":"read","days":366}`,
		`{"name":"x","kind":"subscriptions","resourceId":"a/b","permission":"read","days":1}`,
		`{"name":"x","kind":"subscriptions","resourceId":"` + id + `","permission":"read","days":1,"extra":1}`,
		`{bad`,
	}
	for _, body := range bad {
		if w := scopedDo(t, s, http.MethodPost, "/api/v1/api-tokens", managerTestKey, "", "", body, nil); w.Code != http.StatusBadRequest {
			t.Fatalf("bad input accepted status=%d body=%s input=%s", w.Code, w.Body.String(), body)
		}
	}
	good := `{"name":"x","kind":"subscriptions","resourceId":"` + id + `","permission":"read","days":1}`
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/api-tokens", managerTestKey, "", "https://evil.example", good, nil); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin create status=%d", w.Code)
	}
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/api-tokens/x", managerTestKey, "", "", "", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("delete method status=%d", w.Code)
	}
	tok := scopedIssue(t, s, managerTestKey, nil, good)
	s.Shutdown(context.Background())

	path := filepath.Join(cfg.ManagerDataDir, scopedTokenFileForTest)
	if err := os.WriteFile(path, []byte("{corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	s2 := openApp(t, cfg)
	if w := scopedDo(t, s2, http.MethodGet, "/api/v1/api-tokens", managerTestKey, "", "", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("corrupt store list status=%d", w.Code)
	}
	if w := scopedDo(t, s2, http.MethodGet, "/api/v1/subscriptions/"+id, tok.Token, "", "", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("corrupt store auth status=%d", w.Code)
	}
	if w := scopedDo(t, s2, http.MethodPost, "/api/v1/api-tokens", managerTestKey, "", "", good, nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("corrupt store create status=%d", w.Code)
	}
}
