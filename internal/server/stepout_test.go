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

// TestRemovedLookup 验证两个空间均不再提供归属查询，已有页面地址仍可直接打开。
func TestRemovedLookup(t *testing.T) {
	s := openApp(t, managerConfig(t))
	ask(t, s, adminSite, "GET", "/", "", "", http.StatusOK)
	ask(t, s, adminSite, "GET", "/manage/"+managerTestKey+"/", "", "", http.StatusOK)
	for _, key := range []string{managerTestKey, altKey} {
		ask(t, s, adminSite, "POST", "/api/v1/geo-lookup", key, `{"ip":"192.0.2.1"}`, http.StatusNotFound)
	}
}

func TestStepoutIsolatesSites(t *testing.T) {
	s := openApp(t, managerConfig(t))
	ask(t, s, adminSite, "GET", "/studio/", "", "", 200)
	ask(t, s, adminSite, "GET", "/api/v1/files", "bad", "", 401)
	ask(t, s, hubSite, "GET", "/api/v1/files", managerTestKey, "", 404)
	for _, pair := range [][2]string{{subSite, altKey}, {hubSite, managerTestKey}} {
		host, key := pair[0], pair[1]
		ask(t, s, host, "POST", "/"+key+"/api/files", "", `{"name":"same","source":"local","content":"`+host+`"}`, 201)
	}
	ask(t, s, subSite, "GET", "/"+managerTestKey+"/api/files", "", "", 404)
	ask(t, s, hubSite, "GET", "/"+altKey+"/api/files", "", "", 404)
	for _, pair := range [][2]string{{subSite, altKey}, {hubSite, managerTestKey}} {
		if ask(t, s, pair[0], "GET", "/"+pair[1]+"/api/file/same", "", "", 200) != pair[0] {
			t.Fatal("wrong resource")
		}
		if !strings.Contains(ask(t, s, adminSite, "GET", "/api/v1/files", pair[1], "", 200), "same") {
			t.Fatal("invisible")
		}
	}
}
func TestStepoutPublish(t *testing.T) {
	c := managerConfig(t)
	s := openApp(t, c)
	base := "/" + altKey + "/api/"
	spec := `{"name":"one","source":"local","content":"trojan://test@a.example:443#alpha","script":"function operator(xs){xs[0].name='renamed';return xs}","template":"rules: [MATCH,DIRECT]"}`
	ask(t, s, adminSite, "POST", "/api/v1/subscriptions", altKey, spec, 201)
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
