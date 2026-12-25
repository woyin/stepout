package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type shortIssueResult struct {
	Status string `json:"status"`
	Data   struct {
		Token     string `json:"token"`
		ID        string `json:"id"`
		ShortPath string `json:"shortPath"`
	} `json:"data"`
}

func shortRequest(t *testing.T, s *Server, host, method, path, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func shortIssue(t *testing.T, s *Server, host, key, body string, want int) shortIssueResult {
	t.Helper()
	w := shortRequest(t, s, host, http.MethodPost, "/api/v1/token", key, body)
	if w.Code != want {
		t.Fatalf("issue status=%d want=%d body=%s", w.Code, want, w.Body.String())
	}
	var out shortIssueResult
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode issue: %v body=%s", err, w.Body.String())
	}
	return out
}

func TestShortShareSingleStoreAcrossDomains(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	scopedCreateResource(t, s, managerTestKey, "files", "mfile", "main-body")
	scopedCreateResource(t, s, managerTestKey, "files", "sfile", "sub-body")
	main := shortIssue(t, s, adminSite, managerTestKey, `{"type":"file","name":"mfile","count":2,"alias":"same-alias"}`, http.StatusOK)
	if main.Status != "success" || len(main.Data.Token) < 40 || main.Data.ShortPath != "/share/s/same-alias/"+main.Data.Token {
		t.Fatalf("unexpected main issue: %+v", main)
	}
	// 单存储下别名唯一，重复签发给其他资源必须拒绝。
	dup := shortRequest(t, s, adminSite, http.MethodPost, "/api/v1/token", managerTestKey, `{"type":"file","name":"sfile","alias":"same-alias"}`)
	if dup.Code != http.StatusBadRequest {
		t.Fatalf("duplicate alias across store status=%d body=%s", dup.Code, dup.Body.String())
	}
	// 别名与令牌必须同时匹配，错误别名不消耗次数。
	if w := shortRequest(t, s, adminSite, http.MethodGet, "/share/s/wrong-alias/"+main.Data.Token, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("wrong alias status=%d", w.Code)
	}
	if w := shortRequest(t, s, adminSite, http.MethodGet, main.Data.ShortPath, "", ""); w.Code != http.StatusOK || w.Body.String() != "main-body" {
		t.Fatalf("admin short share status=%d body=%s", w.Code, w.Body.String())
	}
	// 兼容域读取同一授权并核销第二次，证明两域共享同一计数。
	if w := shortRequest(t, s, subSite, http.MethodGet, main.Data.ShortPath, "", ""); w.Code != http.StatusOK || w.Body.String() != "main-body" {
		t.Fatalf("legacy domain short share status=%d body=%s", w.Code, w.Body.String())
	}
	if w := shortRequest(t, s, adminSite, http.MethodGet, main.Data.ShortPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("exhausted admin short share status=%d", w.Code)
	}
	if w := shortRequest(t, s, subSite, http.MethodGet, main.Data.ShortPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("exhausted legacy short share status=%d", w.Code)
	}
	// 旧命名分享路由仍兼容别名签发的令牌并共享计数。
	legacy := shortIssue(t, s, adminSite, managerTestKey, `{"type":"file","name":"mfile","count":2,"alias":"legacy-alias"}`, http.StatusOK)
	legacyPath := "/share/file/mfile?token=" + legacy.Data.Token
	if w := shortRequest(t, s, adminSite, http.MethodGet, legacyPath, "", ""); w.Code != http.StatusOK || w.Body.String() != "main-body" {
		t.Fatalf("legacy share admin status=%d body=%s", w.Code, w.Body.String())
	}
	if w := shortRequest(t, s, subSite, http.MethodGet, legacyPath, "", ""); w.Code != http.StatusOK || w.Body.String() != "main-body" {
		t.Fatalf("legacy share compat domain status=%d body=%s", w.Code, w.Body.String())
	}
	if w := shortRequest(t, s, adminSite, http.MethodGet, legacyPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("legacy share exhausted status=%d", w.Code)
	}
	// 旧域兼容签发入口也支持别名，并由管理域核销同一授权。
	compat := shortRequest(t, s, subSite, http.MethodPost, "/"+altKey+"/api/token", "", `{"type":"file","name":"sfile","alias":"compat-alias","count":1}`)
	if compat.Code != http.StatusOK || !strings.Contains(compat.Body.String(), "/share/s/compat-alias/") {
		t.Fatalf("compat issue status=%d body=%s", compat.Code, compat.Body.String())
	}
	var compatOut shortIssueResult
	if err := json.Unmarshal(compat.Body.Bytes(), &compatOut); err != nil {
		t.Fatal(err)
	}
	if w := shortRequest(t, s, adminSite, http.MethodGet, compatOut.Data.ShortPath, "", ""); w.Code != http.StatusOK || w.Body.String() != "sub-body" {
		t.Fatalf("compat short share admin status=%d body=%s", w.Code, w.Body.String())
	}
	if w := shortRequest(t, s, subSite, http.MethodGet, compatOut.Data.ShortPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("compat short share legacy domain reuse status=%d", w.Code)
	}
	if w := shortRequest(t, s, subSite, http.MethodGet, "/"+altKey+"/api/file/sfile", "", ""); w.Code != http.StatusOK || w.Body.String() != "sub-body" {
		t.Fatalf("legacy alias raw file status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestShortShareValidationListAndNoLeak(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	scopedCreateResource(t, s, managerTestKey, "files", "f1", "secret-body")
	bad := []string{
		`{"type":"file","name":"f1","alias":"ab"}`,
		`{"type":"file","name":"f1","alias":"BadAlias"}`,
		`{"type":"file","name":"f1","alias":"-abc"}`,
		`{"type":"file","name":"f1","alias":"abc-"}`,
		`{"type":"file","name":"f1","alias":"a_bc"}`,
		`{"type":"file","name":"f1","alias":"` + strings.Repeat("a", 33) + `"}`,
		`{"type":"file","name":"f1","alias":"custom-combo","token":"my-custom-token"}`,
	}
	for _, body := range bad {
		shortIssue(t, s, adminSite, managerTestKey, body, http.StatusBadRequest)
	}
	issued := shortIssue(t, s, adminSite, managerTestKey, `{"type":"file","name":"f1","alias":"leak-check"}`, http.StatusOK)
	if issued.Data.Token == "" || issued.Data.ShortPath == "" {
		t.Fatalf("missing short share fields: %+v", issued)
	}
	dup := shortRequest(t, s, adminSite, http.MethodPost, "/api/v1/token", managerTestKey, `{"type":"file","name":"f1","alias":"leak-check"}`)
	if dup.Code != http.StatusBadRequest {
		t.Fatalf("duplicate alias status=%d body=%s", dup.Code, dup.Body.String())
	}
	list := shortRequest(t, s, adminSite, http.MethodGet, "/api/v1/tokens", managerTestKey, "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"alias":"leak-check"`) {
		t.Fatalf("list missing alias status=%d body=%s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), issued.Data.Token) {
		t.Fatalf("list leaked token: %s", list.Body.String())
	}
	raw, err := os.ReadFile(filepath.Join(cfg.ManagerDataDir, "substore", "permissions", "grants.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), issued.Data.Token) || !strings.Contains(string(raw), "leak-check") {
		t.Fatalf("grants persistence unexpected: %s", string(raw))
	}
	for _, path := range []string{
		"/share/s/leak-check/" + issued.Data.Token + "x",
		"/share/s/leak-check",
		"/share/s/leak-check/" + issued.Data.Token + "/extra",
	} {
		if w := shortRequest(t, s, adminSite, http.MethodGet, path, "", ""); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), issued.Data.Token) {
			t.Fatalf("bad short path %s status=%d body=%s", path, w.Code, w.Body.String())
		}
	}
	if w := shortRequest(t, s, adminSite, http.MethodPost, issued.Data.ShortPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("non-GET short share status=%d", w.Code)
	}
}

func TestShortShareLegacyPersistenceReload(t *testing.T) {
	cfg := managerConfig(t)
	dir := filepath.Join(cfg.ManagerDataDir, "substore", "permissions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("legacy-token"))
	legacy := `{"version":1,"grants":[{"kind":"file","name":"legacy","digest":"` + hex.EncodeToString(sum[:]) + `","count":0,"expires":0,"id":"legacy-id","deviceName":"old"}]}`
	if err := os.WriteFile(filepath.Join(dir, "grants.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openApp(t, cfg)
	scopedCreateResource(t, s, managerTestKey, "files", "legacy", "legacy-body")
	if w := shortRequest(t, s, adminSite, http.MethodGet, "/share/file/legacy?token=legacy-token", "", ""); w.Code != http.StatusOK || w.Body.String() != "legacy-body" {
		t.Fatalf("legacy record share status=%d body=%s", w.Code, w.Body.String())
	}
	issued := shortIssue(t, s, adminSite, managerTestKey, `{"type":"file","name":"legacy","alias":"reload-alias"}`, http.StatusOK)
	if w := shortRequest(t, s, adminSite, http.MethodGet, issued.Data.ShortPath, "", ""); w.Code != http.StatusOK {
		t.Fatalf("pre-reload short share status=%d", w.Code)
	}
	s.Shutdown(context.Background())
	s = openApp(t, cfg)
	if w := shortRequest(t, s, adminSite, http.MethodGet, issued.Data.ShortPath, "", ""); w.Code != http.StatusOK || w.Body.String() != "legacy-body" {
		t.Fatalf("post-reload short share status=%d body=%s", w.Code, w.Body.String())
	}
	list := shortRequest(t, s, adminSite, http.MethodGet, "/api/v1/tokens", managerTestKey, "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "legacy-id") || !strings.Contains(list.Body.String(), "reload-alias") {
		t.Fatalf("post-reload list status=%d body=%s", list.Code, list.Body.String())
	}
}

func TestShortShareConcurrentConsume(t *testing.T) {
	s := openApp(t, managerConfig(t))
	scopedCreateResource(t, s, managerTestKey, "files", "conc", "conc-body")
	issued := shortIssue(t, s, adminSite, managerTestKey, `{"type":"file","name":"conc","count":3,"alias":"conc-alias"}`, http.StatusOK)
	var okCount, notFound atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := shortRequest(t, s, adminSite, http.MethodGet, issued.Data.ShortPath, "", "")
			switch w.Code {
			case http.StatusOK:
				okCount.Add(1)
			case http.StatusNotFound:
				notFound.Add(1)
			}
		}()
	}
	wg.Wait()
	if okCount.Load() != 3 || notFound.Load() != 9 {
		t.Fatalf("concurrent consume ok=%d notFound=%d", okCount.Load(), notFound.Load())
	}
}

func TestShortShareTargetParamsAndNoForceRefresh(t *testing.T) {
	s := openApp(t, managerConfig(t))
	scopedCreateResource(t, s, managerTestKey, "subscriptions", "src", "trojan://test@a.example:443#alpha")
	issued := shortIssue(t, s, adminSite, managerTestKey, `{"type":"sub","name":"src","alias":"target-alias"}`, http.StatusOK)
	path := issued.Data.ShortPath + "?target=mihomo&refresh=true&noCache=true"
	first := shortRequest(t, s, adminSite, http.MethodGet, path, "", "")
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), "alpha") {
		t.Fatalf("first target share status=%d body=%s", first.Code, first.Body.String())
	}
	second := shortRequest(t, s, adminSite, http.MethodGet, path, "", "")
	if second.Code != http.StatusOK || second.Header().Get("X-ScriptHub-Cache") != "HIT" {
		t.Fatalf("refresh was not stripped status=%d cache=%s", second.Code, second.Header().Get("X-ScriptHub-Cache"))
	}
}
