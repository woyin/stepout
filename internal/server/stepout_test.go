package server

import (
	"context"
	"encoding/json"
	"github.com/script-hub-org/script-hub/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const altKey = "substore-1234567890abcdefghijklmnopqrstuv"
const adminSite = "stepout.woyin.me"
const subSite = "substore.woyin.me"
const hubSite = "scripthub.woyin.me"

func openApp(t *testing.T, c *config.Config) *Server {
	t.Helper()
	c.ManagerConcurrency = 1
	c.MaxConcurrentConversions = 1
	c.SubStoreKey = altKey
	c.StudioHost = adminSite
	c.SubStoreHost = subSite
	srv := New(c)
	if srv.startupErr != nil {
		t.Fatal(srv.startupErr)
	}
	t.Cleanup(func() { srv.Shutdown(context.Background()) })
	return srv
}
func ask(t *testing.T, h http.Handler, host, method, path, key, body string, code int) string {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != code {
		t.Fatalf("%s %s %s got %d want %d: %.300s", host, method, path, w.Code, code, w.Body.String())
	}
	return w.Body.String()
}

// TestRemovedLookup 验证管理域根跳转工作台、旧页仍可打开且归属查询与旧空间接口均返回 404。
func TestRemovedLookup(t *testing.T) {
	s := openApp(t, managerConfig(t))
	ask(t, s, adminSite, "GET", "/studio/", "", "", http.StatusOK)
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = adminSite
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != "/studio/" {
		t.Fatalf("admin root redirect status=%d location=%q", w.Code, w.Header().Get("Location"))
	}
	legacyPage := httptest.NewRecorder()
	pageReq := httptest.NewRequest("GET", "/manage/"+managerTestKey+"/", nil)
	pageReq.Host = adminSite
	s.ServeHTTP(legacyPage, pageReq)
	if legacyPage.Code != http.StatusTemporaryRedirect || legacyPage.Header().Get("Location") != "/studio/" {
		t.Fatalf("legacy management page redirect status=%d location=%q", legacyPage.Code, legacyPage.Header().Get("Location"))
	}
	ask(t, s, adminSite, "POST", "/api/v1/geo-lookup", managerTestKey, `{"ip":"192.0.2.1"}`, http.StatusNotFound)
	ask(t, s, adminSite, "POST", "/api/v1/geo-lookup", altKey, `{"ip":"192.0.2.1"}`, http.StatusUnauthorized)
	ask(t, s, adminSite, "GET", "/api/v1/spaces", managerTestKey, "", http.StatusNotFound)
	ask(t, s, adminSite, "PUT", "/api/v1/spaces/substore", managerTestKey, `{"rotate":true}`, http.StatusNotFound)
}

// TestStepoutIsolatesSites 验证统一存储下管理域、旧域与 Hub 域的路由和凭据边界。
func TestStepoutIsolatesSites(t *testing.T) {
	s := openApp(t, managerConfig(t))
	ask(t, s, adminSite, "GET", "/studio/", "", "", 200)
	ask(t, s, adminSite, "GET", "/api/v1/files", "bad", "", 401)
	ask(t, s, hubSite, "GET", "/api/v1/files", managerTestKey, "", 404)
	ask(t, s, hubSite, "POST", "/"+managerTestKey+"/api/files", "", `{"name":"hub-file","source":"local","content":"hub"}`, 404)
	ask(t, s, hubSite, "GET", "/manage/"+managerTestKey+"/api/subscriptions", managerTestKey, "", 404)
	ask(t, s, hubSite, "GET", "/share/s/alias/token", "", "", 404)
	ask(t, s, hubSite, "GET", "/studio/", "", "", 404)
	// 旧 Backend 密钥只在旧域旧业务入口生效，写入结果对工作台可见。
	ask(t, s, subSite, "POST", "/"+altKey+"/api/files", "", `{"name":"same","source":"local","content":"legacy-body"}`, 201)
	ask(t, s, subSite, "GET", "/"+managerTestKey+"/api/files", "", "", 404)
	ask(t, s, subSite, "GET", "/api/v1/subscriptions", managerTestKey, "", 404)
	ask(t, s, subSite, "GET", "/studio/", "", "", 404)
	ask(t, s, adminSite, "GET", "/api/v1/files", altKey, "", 401)
	ask(t, s, adminSite, "GET", "/"+altKey+"/api/file/same", "", "", 404)
	if !strings.Contains(ask(t, s, adminSite, "GET", "/api/v1/files", managerTestKey, "", 200), "same") {
		t.Fatal("legacy compat write invisible in single store")
	}
	if got := ask(t, s, subSite, "GET", "/"+altKey+"/api/file/same", "", "", 200); got != "legacy-body" {
		t.Fatalf("legacy alias read=%q", got)
	}
}
func TestStepoutPublish(t *testing.T) {
	c := managerConfig(t)
	s := openApp(t, c)
	base := "/" + altKey + "/api/"
	spec := `{"name":"one","source":"local","content":"trojan://test@a.example:443#alpha","script":"function operator(xs){xs[0].name='renamed';return xs}","template":"rules: [MATCH,DIRECT]"}`
	ask(t, s, adminSite, "POST", "/api/v1/subscriptions", managerTestKey, spec, 201)
	ask(t, s, subSite, "POST", base+"collections", "", `{"name":"merged","subscriptions":["one"]}`, 201)
	for _, url := range []string{"/download/one/mihomo", "/download/collection/merged?target=clash"} {
		out := ask(t, s, subSite, "GET", "/"+altKey+url, "", "", 200)
		if !strings.Contains(out, "renamed") {
			t.Fatal(out)
		}
		if strings.Contains(url, "mihomo") && !strings.Contains(out, "rules:") {
			t.Fatal(out)
		}
	}
	raw := ask(t, s, subSite, "POST", base+"token", "", `{"type":"col","name":"merged","count":1}`, 200)
	var x struct{ Data struct{ Token string } }
	if json.Unmarshal([]byte(raw), &x) != nil || x.Data.Token == "" {
		t.Fatal(raw)
	}
	path := "/share/col/merged?token=" + x.Data.Token
	ask(t, s, subSite, "GET", path, "", "", 200)
	ask(t, s, subSite, "GET", path, "", "", 404)
	s.Shutdown(context.Background())
	s = openApp(t, c)
	ask(t, s, subSite, "GET", path, "", "", 404)
	ask(t, s, subSite, "GET", "/"+altKey+"/download/collection/merged", "", "", 200)
}
