package manager_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/config"
	"github.com/script-hub-org/script-hub/internal/server"
	"github.com/script-hub-org/script-hub/internal/ssrf"
)

const nodesPreviewServerKey = "nodes-preview-server-key-0123456789abcdef"
const nodesPreviewSubKey = "nodes-preview-substore-key-0123456789"

// previewNode 是节点预览响应中的展示项。
type previewNode struct {
	Index    int    `json:"index"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Source   int    `json:"source"`
	Rate     string `json:"rate"`
}

// previewResponse 是节点预览接口的裸响应结构。
type previewResponse struct {
	Raw        int           `json:"raw"`
	Filtered   int           `json:"filtered"`
	Duplicates int           `json:"duplicates"`
	Final      int           `json:"final"`
	Total      int           `json:"total"`
	Page       int           `json:"page"`
	PageSize   int           `json:"pageSize"`
	Protocols  []string      `json:"protocols"`
	Sources    []int         `json:"sources"`
	Nodes      []previewNode `json:"nodes"`
}

// nodesPreviewServer 构造启用管理域的真实服务器实例。
func nodesPreviewServer(t *testing.T) *server.Server {
	t.Helper()
	root := t.TempDir()
	cfg := config.LoadConfig()
	cfg.CacheDir = filepath.Join(root, "cache")
	cfg.ManagerDataDir = filepath.Join(root, "manager")
	cfg.ManagerBackendKey = nodesPreviewServerKey
	cfg.SubStoreKey = ""
	cfg.SubStoreHost = ""
	cfg.StudioHost = ""
	cfg.HubHost = ""
	cfg.RefreshJobs = nil
	cfg.MaxConcurrentConversions = 1
	cfg.ManagerConcurrency = 1
	cfg.ManagerMaxQueue = 4
	srv := server.New(cfg)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv
}

// nodesPreviewRequest 通过真实服务器入口发送请求。
func nodesPreviewRequest(t *testing.T, srv *server.Server, method, path, bearer, space string, headers map[string]string, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if space != "" {
		req.Header.Set("X-Stepout-Space", space)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// nodesPreviewCreate 通过管理域接口创建订阅资源并返回 ID。
func nodesPreviewCreate(t *testing.T, srv *server.Server, bearer, space string, spec map[string]any) string {
	t.Helper()
	body, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	rec := nodesPreviewRequest(t, srv, http.MethodPost, "/api/v1/subscriptions", bearer, space, nil, string(body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create subscription = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("decode created id: %v %s", err, rec.Body.String())
	}
	return out.ID
}

// nodesPreviewDecode 解析节点预览裸响应。
func nodesPreviewDecode(t *testing.T, rec *httptest.ResponseRecorder) previewResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("nodes preview status = %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing no-store: %q", rec.Header().Get("Cache-Control"))
	}
	var out previewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v %s", err, rec.Body.String())
	}
	return out
}

const previewLocalContent = `proxies:
  - {name: "US rate:2.5x", type: ss, server: a.example, port: 443, cipher: aes-128-gcm, password: secretA}
  - {name: "DE 1.5x", type: trojan, server: b.example, port: 443, password: secretB}
  - {name: "US backup", type: ss, server: a.example, port: 8443, cipher: aes-128-gcm, password: secretA}
`

// TestNodePreviewRealRouteAndPrivacy 验证真实路由鉴权、同源、白名单字段与隐私不泄露。
func TestNodePreviewRealRouteAndPrivacy(t *testing.T) {
	srv := nodesPreviewServer(t)
	id := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "preview", "source": "local", "content": previewLocalContent,
	})
	path := "/api/v1/subscriptions/" + id + "/nodes"
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, path, "", "", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d", rec.Code)
	}
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, path, "bad-key", "", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad key = %d", rec.Code)
	}
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, path, nodesPreviewServerKey, "", map[string]string{"Origin": "https://evil.example"}, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("cross origin = %d", rec.Code)
	}
	if rec := nodesPreviewRequest(t, srv, http.MethodPost, path, nodesPreviewServerKey, "", nil, "{}"); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("method = %d allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, "/manage/"+nodesPreviewServerKey+"/api/subscriptions/"+id+"/nodes", nodesPreviewServerKey, "", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("legacy route must be hidden = %d", rec.Code)
	}
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, "/api/v1/subscriptions/unknown-id/nodes", nodesPreviewServerKey, "", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown resource = %d", rec.Code)
	}
	rec := nodesPreviewRequest(t, srv, http.MethodGet, path, nodesPreviewServerKey, "", nil, "")
	out := nodesPreviewDecode(t, rec)
	if out.Raw != 3 || out.Filtered != 0 || out.Duplicates != 0 || out.Final != 3 || out.Total != 3 || out.Page != 1 || out.PageSize != 50 {
		t.Fatalf("unexpected stats: %+v", out)
	}
	if strings.Join(out.Protocols, ",") != "ss,trojan" || len(out.Sources) != 1 || out.Sources[0] != 1 {
		t.Fatalf("unexpected facets: %+v %+v", out.Protocols, out.Sources)
	}
	if len(out.Nodes) != 3 || out.Nodes[0].Index != 1 || out.Nodes[0].Name != "US rate:2.5x" || out.Nodes[0].Rate != "2.5x" || out.Nodes[1].Rate != "1.5x" || out.Nodes[2].Rate != "" {
		t.Fatalf("unexpected nodes: %+v", out.Nodes)
	}
	for _, n := range out.Nodes {
		if n.Protocol != "ss" && n.Protocol != "trojan" || n.Source != 1 {
			t.Fatalf("unexpected node metadata: %+v", n)
		}
	}
	body := rec.Body.String()
	for _, secret := range []string{"a.example", "b.example", "secretA", "secretB", "password", "cipher", "server", "uuid"} {
		if strings.Contains(body, secret) {
			t.Fatalf("response leaked %q: %s", secret, body)
		}
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil || len(raw) != 11 {
		t.Fatalf("response fields not whitelisted: %v %s", err, body)
	}
	for _, item := range raw["nodes"].([]any) {
		node := item.(map[string]any)
		if len(node) != 5 {
			t.Fatalf("node fields not whitelisted: %v", node)
		}
		for _, key := range []string{"index", "name", "protocol", "source", "rate"} {
			if _, ok := node[key]; !ok {
				t.Fatalf("missing node field %s: %v", key, node)
			}
		}
	}
	for _, query := range []string{"?page=abc", "?page=0", "?pageSize=abc", "?pageSize=0", "?unknown=1", "?page=1&page=2", "?q=" + strings.Repeat("a", 300), "?protocol=" + strings.Repeat("a", 100), "?source=abc", "?source=-1"} {
		if rec := nodesPreviewRequest(t, srv, http.MethodGet, path+query, nodesPreviewServerKey, "", nil, ""); rec.Code != http.StatusBadRequest {
			t.Fatalf("query %q = %d %s", query, rec.Code, rec.Body.String())
		}
	}
}

const previewProcessContent = `proxies:
  - {name: "US alpha", type: ss, server: a.example, port: 443, cipher: aes-128-gcm, password: p1}
  - {name: "US alpha", type: ss, server: a.example, port: 443, cipher: aes-128-gcm, password: p1}
  - {name: "DE beta", type: trojan, server: b.example, port: 443, password: p2}
  - {name: "SG gamma", type: vmess, server: c.example, port: 443, uuid: u1, cipher: auto}
  - {name: "JP drop", type: ss, server: d.example, port: 443, cipher: aes-128-gcm, password: p4}
  - {name: "US delta", type: ss, server: e.example, port: 443, cipher: aes-128-gcm, password: p5}
`

// TestNodePreviewProcessingPaginationAndConsistency 验证处理统计、筛选分页及与导出一致性。
func TestNodePreviewProcessingPaginationAndConsistency(t *testing.T) {
	srv := nodesPreviewServer(t)
	id := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "processed", "source": "local", "content": previewProcessContent,
		"processing": map[string]any{
			"include": "US|DE", "deduplicate": true, "sort": true,
			"rename": []map[string]string{{"pattern": "^US ", "replacement": "United "}},
		},
	})
	base := "/api/v1/subscriptions/" + id + "/nodes"
	_ = base
	path := "/api/v1/subscriptions/" + id + "/nodes"
	out := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path, nodesPreviewServerKey, "", nil, ""))
	if out.Raw != 6 || out.Filtered != 2 || out.Duplicates != 1 || out.Final != 3 || out.Total != 3 {
		t.Fatalf("unexpected processing stats: %+v", out)
	}
	wantNames := []string{"DE beta", "United alpha", "United delta"}
	if len(out.Nodes) != 3 {
		t.Fatalf("expected 3 nodes: %+v", out.Nodes)
	}
	for i, name := range wantNames {
		if out.Nodes[i].Name != name || out.Nodes[i].Index != i+1 {
			t.Fatalf("node %d = %+v want %s", i, out.Nodes[i], name)
		}
	}
	if strings.Join(out.Protocols, ",") != "ss,trojan" || len(out.Sources) != 1 || out.Sources[0] != 1 {
		t.Fatalf("unexpected facets: %+v %+v", out.Protocols, out.Sources)
	}
	page1 := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?page=1&pageSize=2", nodesPreviewServerKey, "", nil, ""))
	if len(page1.Nodes) != 2 || page1.Total != 3 || page1.PageSize != 2 || page1.Nodes[0].Index != 1 || page1.Nodes[1].Index != 2 {
		t.Fatalf("page1 = %+v", page1)
	}
	page2 := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?page=2&pageSize=2", nodesPreviewServerKey, "", nil, ""))
	if len(page2.Nodes) != 1 || page2.Nodes[0].Index != 3 || page2.Nodes[0].Name != "United delta" {
		t.Fatalf("page2 = %+v", page2)
	}
	page3 := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?page=3&pageSize=2", nodesPreviewServerKey, "", nil, ""))
	if page3.Nodes == nil || len(page3.Nodes) != 0 || page3.Total != 3 {
		t.Fatalf("page3 = %+v", page3)
	}
	clamped := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?pageSize=1000", nodesPreviewServerKey, "", nil, ""))
	if clamped.PageSize != 100 || len(clamped.Nodes) != 3 {
		t.Fatalf("pageSize clamp = %+v", clamped)
	}
	q := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?q=united", nodesPreviewServerKey, "", nil, ""))
	if q.Total != 2 || len(q.Nodes) != 2 || q.Nodes[0].Name != "United alpha" || q.Nodes[1].Name != "United delta" || q.Nodes[1].Index != 3 {
		t.Fatalf("q filter = %+v", q)
	}
	proto := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?protocol=trojan", nodesPreviewServerKey, "", nil, ""))
	if proto.Total != 1 || proto.Nodes[0].Name != "DE beta" {
		t.Fatalf("protocol filter = %+v", proto)
	}
	none := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?source=2", nodesPreviewServerKey, "", nil, ""))
	if none.Total != 0 || len(none.Nodes) != 0 {
		t.Fatalf("source filter = %+v", none)
	}
	export := nodesPreviewRequest(t, srv, http.MethodGet, "/manage/"+nodesPreviewServerKey+"/api/subscriptions/"+id+"/export?target=clash", nodesPreviewServerKey, "", nil, "")
	if export.Code != http.StatusOK {
		t.Fatalf("export = %d %s", export.Code, export.Body.String())
	}
	body := export.Body.String()
	i0, i1, i2 := strings.Index(body, wantNames[0]), strings.Index(body, wantNames[1]), strings.Index(body, wantNames[2])
	if i0 < 0 || i1 < 0 || i2 < 0 || !(i0 < i1 && i1 < i2) {
		t.Fatalf("export order differs from preview: %d %d %d\n%s", i0, i1, i2, body)
	}
}

// TestNodePreviewMultiSourceAndScript 验证多来源序号、脚本后可靠映射与未知归零。
func TestNodePreviewMultiSourceAndScript(t *testing.T) {
	old := ssrf.Enabled
	ssrf.Enabled = false
	t.Cleanup(func() { ssrf.Enabled = old })
	source1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "proxies:\n  - {name: s1-a, type: ss, server: a.example, port: 443, cipher: aes-128-gcm, password: p1}\n  - {name: s1-b, type: ss, server: b.example, port: 443, cipher: aes-128-gcm, password: p2}\n")
	}))
	t.Cleanup(source1.Close)
	source2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "proxies:\n  - {name: s2-a, type: trojan, server: c.example, port: 443, password: p3}\n  - {name: s2-b, type: trojan, server: d.example, port: 443, password: p4}\n")
	}))
	t.Cleanup(source2.Close)
	srv := nodesPreviewServer(t)
	id := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "multi", "source": "remote", "urls": []string{source1.URL, source2.URL},
	})
	path := "/api/v1/subscriptions/" + id + "/nodes"
	out := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path, nodesPreviewServerKey, "", nil, ""))
	if out.Raw != 4 || out.Final != 4 || out.Total != 4 {
		t.Fatalf("multi stats = %+v", out)
	}
	if strings.Join(out.Protocols, ",") != "ss,trojan" || len(out.Sources) != 2 || out.Sources[0] != 1 || out.Sources[1] != 2 {
		t.Fatalf("multi facets = %+v %+v", out.Protocols, out.Sources)
	}
	wantSources := []int{1, 1, 2, 2}
	for i, src := range wantSources {
		if out.Nodes[i].Source != src {
			t.Fatalf("node %d source = %d want %d", i, out.Nodes[i].Source, src)
		}
	}
	scriptedID := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "scripted", "source": "remote", "urls": []string{source1.URL, source2.URL},
		"script": `function operator(proxies) { proxies[0].name = "changed"; proxies.push({name:"added", type:"ss", server:"z.example", port:443, cipher:"aes-128-gcm", password:"p"}); return proxies; }`,
	})
	scripted := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, "/api/v1/subscriptions/"+scriptedID+"/nodes", nodesPreviewServerKey, "", nil, ""))
	if scripted.Final != 5 || scripted.Total != 5 {
		t.Fatalf("script final = %+v", scripted)
	}
	wantScriptSources := []int{0, 1, 2, 2, 0}
	for i, src := range wantScriptSources {
		if scripted.Nodes[i].Source != src {
			t.Fatalf("script node %d (%s) source = %d want %d", i, scripted.Nodes[i].Name, scripted.Nodes[i].Source, src)
		}
	}
	filteredID := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "filtered", "source": "remote", "urls": []string{source1.URL, source2.URL},
		"script": `function filter(proxies) { return proxies.map(p => p.type === "ss"); }`,
	})
	filtered := nodesPreviewDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, "/api/v1/subscriptions/"+filteredID+"/nodes", nodesPreviewServerKey, "", nil, ""))
	if filtered.Final != 2 || filtered.Total != 2 || filtered.Nodes[0].Source != 1 || filtered.Nodes[1].Source != 1 {
		t.Fatalf("filter script = %+v", filtered)
	}
}

// TestNodePreviewNamespaceIsolation 验证主站与子站订阅资源相互隔离。
func TestNodePreviewNamespaceIsolation(t *testing.T) {
	root := t.TempDir()
	cfg := config.LoadConfig()
	cfg.CacheDir = filepath.Join(root, "cache")
	cfg.ManagerDataDir = filepath.Join(root, "manager")
	cfg.ManagerBackendKey = nodesPreviewServerKey
	cfg.SubStoreKey = nodesPreviewSubKey
	cfg.SubStoreHost = "sub.example"
	cfg.StudioHost = ""
	cfg.HubHost = ""
	cfg.RefreshJobs = nil
	cfg.MaxConcurrentConversions = 1
	cfg.ManagerConcurrency = 1
	cfg.ManagerMaxQueue = 4
	srv := server.New(cfg)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	mainID := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{"name": "main", "source": "local", "content": previewLocalContent})
	subID := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "substore", map[string]any{"name": "sub", "source": "local", "content": previewLocalContent})
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, "/api/v1/subscriptions/"+mainID+"/nodes", nodesPreviewServerKey, "", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("main resource = %d", rec.Code)
	}
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, "/api/v1/subscriptions/"+mainID+"/nodes", nodesPreviewServerKey, "substore", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("main resource leaked to substore = %d", rec.Code)
	}
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, "/api/v1/subscriptions/"+subID+"/nodes", nodesPreviewServerKey, "substore", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("substore resource = %d", rec.Code)
	}
	if rec := nodesPreviewRequest(t, srv, http.MethodGet, "/api/v1/subscriptions/"+subID+"/nodes", nodesPreviewServerKey, "", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("substore resource leaked to main = %d", rec.Code)
	}
}
