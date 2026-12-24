package manager

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

const stepoutClashNodes = "proxies:\n - name: one\n   type: ss\n   server: x.example\n   port: 443\n   cipher: aes-128-gcm\n   password: secret\n - name: two\n   type: ss\n   server: y.example\n   port: 443\n   cipher: aes-128-gcm\n   password: secret\n"

const stepoutMihomoTemplate = "mixed-port: 7890\nproxies:\n  - name: old\n    type: ss\n    server: old.example\n    port: 1\n    cipher: aes-128-gcm\n    password: x\nrules:\n  - MATCH,DIRECT\n"

const stepoutSurgeTemplate = "[General]\nloglevel = notify\n[Proxy]\nold = ss, old.example, 1, encrypt-method=aes-128-gcm, password=x\n[Rule]\nFINAL,DIRECT\n"

type stepoutRoundTrip func(*http.Request) (*http.Response, error)

func (f stepoutRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func stepoutResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:        http.Header{"Content-Type": []string{"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func stepoutDo(t *testing.T, h http.Handler, method, path, contentType, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func stepoutStudioDo(t *testing.T, h *Handler, method, path, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.Studio(rec, req)
	return rec
}

func stepoutStudioJSON(t *testing.T, h *Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	text := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		text = string(b)
	}
	return stepoutStudioDo(t, h, method, path, "application/json", text)
}

func stepoutToken(t *testing.T, h *Handler, payload any) string {
	t.Helper()
	r := request(t, h, "POST", "/"+testKey+"/api/token", payload)
	if r.Code != 200 {
		t.Fatalf("issue token status=%d body=%s", r.Code, r.Body.String())
	}
	var env struct {
		Data map[string]string
	}
	if err := json.Unmarshal(r.Body.Bytes(), &env); err != nil || env.Data["token"] == "" {
		t.Fatalf("invalid token envelope: %s", r.Body.String())
	}
	return env.Data["token"]
}

func stepoutData(t *testing.T, body []byte) []byte {
	t.Helper()
	var env struct {
		Status string
		Data   json.RawMessage
	}
	if err := json.Unmarshal(body, &env); err != nil || env.Status != "success" {
		t.Fatalf("invalid envelope: %s", string(body))
	}
	return env.Data
}

func TestStepoutConfigDefaultsAndSpecValidation(t *testing.T) {
	h := newTestHandler(t, nil)
	if h.cfg.SourceMaxBytes != MaxDocumentBytes || h.cfg.SourceRetryCooldown != 30*time.Second || h.cfg.Timeout != 3*time.Second || h.cfg.CacheTTL != 24*time.Hour || h.cfg.StaleTTL != 24*time.Hour {
		t.Fatalf("unexpected defaults: %+v", h.cfg)
	}
	root := t.TempDir()
	gate := make(chan struct{}, 1)
	custom, err := New(Config{BackendKey: testKey, DataDir: filepath.Join(root, "data"), Gate: gate, StaleTTL: -1})
	if err != nil {
		t.Fatal(err)
	}
	if custom.slots != gate || custom.cfg.Concurrency != 2 || custom.cfg.SourceMaxBytes != MaxDocumentBytes || custom.cfg.Timeout != 60*time.Second || custom.cfg.CacheTTL != 24*time.Hour || custom.cfg.StaleTTL != 0 {
		t.Fatalf("unexpected customized defaults: %+v", custom.cfg)
	}
	for _, cfg := range []Config{
		{BackendKey: testKey, DataDir: filepath.Join(root, "over-source"), SourceMaxBytes: MaxDocumentBytes + 1},
		{BackendKey: testKey, DataDir: filepath.Join(root, "over-concurrency"), Concurrency: 36},
		{BackendKey: testKey, DataDir: ""},
	} {
		if _, err := New(cfg); err == nil {
			t.Fatalf("invalid config accepted: %+v", cfg)
		}
	}

	base := Spec{Name: "remote", Source: "remote", URLs: []string{"https://source.example/sub"}}
	validRefresh := base
	validRefresh.Refresh = RefreshPolicy{Enabled: true, IntervalSeconds: 60, Targets: []string{"mihomo", "surge"}}
	if err := ValidateSpec("subscriptions", validRefresh); err != nil {
		t.Fatalf("valid refresh rejected: %v", err)
	}
	badCases := []struct {
		name string
		kind string
		spec Spec
	}{
		{"duplicate-target", "subscriptions", Spec{Name: "r", Source: "remote", URLs: base.URLs, Refresh: RefreshPolicy{Targets: []string{"clash", "clash"}}}},
		{"invalid-target", "subscriptions", Spec{Name: "r", Source: "remote", URLs: base.URLs, Refresh: RefreshPolicy{Targets: []string{"nope"}}}},
		{"file-target", "files", Spec{Name: "r", Source: "remote", URLs: []string{"https://source.example/f"}, Refresh: RefreshPolicy{Targets: []string{"clash"}}}},
		{"file-invalid-target", "files", Spec{Name: "r", Source: "remote", URLs: []string{"https://source.example/f"}, Refresh: RefreshPolicy{Targets: []string{"nope"}}}},
		{"short-interval", "subscriptions", Spec{Name: "r", Source: "remote", URLs: base.URLs, Refresh: RefreshPolicy{IntervalSeconds: 59}}},
		{"long-interval", "subscriptions", Spec{Name: "r", Source: "remote", URLs: base.URLs, Refresh: RefreshPolicy{IntervalSeconds: 2592001}}},
		{"local-refresh", "subscriptions", Spec{Name: "r", Source: "local", Refresh: RefreshPolicy{Enabled: true}}},
		{"script-limit", "subscriptions", Spec{Name: "r", Source: "local", Script: strings.Repeat("x", 128<<10+1)}},
		{"template-limit", "subscriptions", Spec{Name: "r", Source: "local", Template: strings.Repeat("x", 1<<20+1)}},
		{"file-script", "files", Spec{Name: "r", Source: "local", Script: "x"}},
		{"file-template", "files", Spec{Name: "r", Source: "local", Template: "x"}},
		{"duplicate-header", "files", Spec{Name: "r", Source: "remote", URLs: []string{"https://source.example/f"}, Headers: map[string]string{"X-A": "1", "x-a": "2"}}},
		{"bad-header-name", "files", Spec{Name: "r", Source: "remote", URLs: []string{"https://source.example/f"}, Headers: map[string]string{"X A": "1"}}},
		{"empty-header-name", "files", Spec{Name: "r", Source: "remote", URLs: []string{"https://source.example/f"}, Headers: map[string]string{"": "1"}}},
		{"file-processing", "files", Spec{Name: "r", Source: "local", Processing: subscription.Options{Include: "one"}}},
		{"bad-processing", "subscriptions", Spec{Name: "r", Source: "local", Processing: subscription.Options{Include: "("}}},
	}
	tooMany := map[string]string{}
	for i := 0; i < 33; i++ {
		tooMany[fmt.Sprintf("X-H-%d", i)] = "v"
	}
	badCases = append(badCases, struct {
		name string
		kind string
		spec Spec
	}{"many-headers", "files", Spec{Name: "r", Source: "remote", URLs: []string{"https://source.example/f"}, Headers: tooMany}})
	for _, tc := range badCases {
		if err := ValidateSpec(tc.kind, tc.spec); err == nil {
			t.Fatalf("case %s accepted", tc.name)
		}
	}
	if err := ValidateSpec("files", Spec{Name: "r", Source: "remote", URLs: []string{"https://source.example/f"}}); err != nil {
		t.Fatalf("valid remote file rejected: %v", err)
	}
}

func TestStepoutStudioCompatAndInitErrors(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/manage/" + testKey + "/api"
	if r := request(t, h, "POST", base+"/files", map[string]any{"name": "f1", "source": "local", "content": "hello"}); r.Code != 201 {
		t.Fatalf("create file: %d %s", r.Code, r.Body.String())
	}
	// Studio 仅接受同源管理请求，并重写 /api/v1 命名空间。
	req := httptest.NewRequest("GET", "/api/v1/files", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	h.Studio(rec, req)
	if rec.Code != 403 {
		t.Fatalf("studio cross origin accepted: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.Studio(rec, httptest.NewRequest("GET", "/api/v1/files", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "f1") {
		t.Fatalf("studio rewrite failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.Studio(rec, httptest.NewRequest("GET", "/api/v1/gist/backup", nil))
	if rec.Code != 405 {
		t.Fatalf("studio gist method: %d", rec.Code)
	}
	rec = stepoutStudioDo(t, h, "POST", "/api/v1/gist/backup", "text/plain", "{}")
	if rec.Code != 415 {
		t.Fatalf("studio gist content type: %d", rec.Code)
	}
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/unknown", map[string]any{"token": "tok"}); r.Code != 404 {
		t.Fatalf("unknown gist action: %d", r.Code)
	}
	// 分享分发与兼容入口未命中时回落或返回 404。
	if r := request(t, h, "GET", "/share/unknown/name", nil); r.Code != 404 {
		t.Fatalf("invalid share kind: %d", r.Code)
	}
	if r := request(t, h, "GET", "/"+testKey+"/api", nil); r.Code != 404 {
		t.Fatalf("short compat path: %d", r.Code)
	}
	if r := request(t, h, "GET", "/"+testKey+"/api/unknown", nil); r.Code != 404 {
		t.Fatalf("unknown compat path: %d", r.Code)
	}
	// initStepout 打开失败路径与 gate 绑定。
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "collections"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (&Handler{}).initStepout(nil, root); err == nil {
		t.Fatal("collections open error not returned")
	}
	root2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(root2, "permissions"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (&Handler{}).initStepout(nil, root2); err == nil {
		t.Fatal("grants open error not returned")
	}
	gate := make(chan struct{}, 1)
	h2 := &Handler{}
	if err := h2.initStepout(gate, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if h2.slots != gate {
		t.Fatal("gate not bound")
	}
}

func TestStepoutRenderTemplatesScriptsAndFlow(t *testing.T) {
	h := newTestHandler(t, nil)
	subID := create(t, h, "subscriptions", Spec{
		Name:     "templated",
		Source:   "local",
		Content:  stepoutClashNodes,
		Script:   "function operator(proxies) { proxies[0].name = 'renamed'; return proxies; }",
		Template: stepoutMihomoTemplate,
	})
	for _, target := range []string{"mihomo", "surge"} {
		spec := Spec{Name: "tpl-" + target, Source: "local", Content: stepoutClashNodes, Template: stepoutSurgeTemplate}
		if target == "mihomo" {
			spec.Template = stepoutMihomoTemplate
		}
		id := create(t, h, "subscriptions", spec)
		r := request(t, h, "GET", basePath()+"/subscriptions/"+id+"/export?target="+target, nil)
		if r.Code != 200 || r.Body.Len() == 0 {
			t.Fatalf("%s template export: %d %s", target, r.Code, r.Body.String())
		}
		if target == "mihomo" && (!strings.Contains(r.Body.String(), "mixed-port: 7890") || !strings.Contains(r.Body.String(), "MATCH,DIRECT")) {
			t.Fatalf("mihomo template not preserved: %s", r.Body.String())
		}
		if target == "surge" && (!strings.Contains(r.Body.String(), "[General]") || !strings.Contains(r.Body.String(), "[Proxy]") || !strings.Contains(r.Body.String(), "FINAL,DIRECT")) {
			t.Fatalf("surge template not preserved: %s", r.Body.String())
		}
	}
	r := request(t, h, "GET", basePath()+"/subscriptions/"+subID+"/export?target=clash", nil)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "renamed") {
		t.Fatalf("script export failed: %d %s", r.Code, r.Body.String())
	}

	// 直接覆盖 render 的缓存/无缓存分支与 runScript 空脚本和错误。
	nodes, err := subscription.Parse([]byte(stepoutClashNodes))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runScript(context.Background(), "", nodes); err != nil || len(out) != len(nodes) {
		t.Fatalf("empty script: %v %v", out, err)
	}
	if _, err := runScript(context.Background(), "function operator() { return 1; }", nodes); err == nil {
		t.Fatal("invalid script result accepted")
	}
	rd, err := h.render(Record{Spec: Spec{Template: stepoutMihomoTemplate}}, nodes, "direct-key", "mihomo")
	if err != nil {
		t.Fatal(err)
	}
	if rd.Headers["Content-Type"] != "application/yaml; charset=utf-8" || rd.File == nil {
		t.Fatalf("mihomo direct render unexpected: %+v", rd.Headers)
	}
	var buf bytes.Buffer
	if err := copyBody(&buf, rd); err != nil || !strings.Contains(buf.String(), "mixed-port") {
		t.Fatalf("mihomo rendered body: %v %s", err, buf.String())
	}
	closeBody(rd)
	oldCache := h.cfg.Cache
	h.cfg.Cache = nil
	rd, err = h.render(Record{}, nodes, "nocache", "shadowrocket")
	h.cfg.Cache = oldCache
	if err != nil || rd.File != nil || rd.Body == "" || !strings.HasPrefix(rd.Headers["Content-Type"], "text/plain") {
		t.Fatalf("no-cache render: %v %+v", err, rd.Headers)
	}

	// 流量头读取：缓存命中、回退下载与错误分支。
	var conditionalCalls atomic.Int64
	flowH := newTestHandler(t, nil)
	flowH.cfg.FetchConditional = func(ctx context.Context, source string, headers map[string]string, w io.Writer) (int, http.Header, error) {
		conditionalCalls.Add(1)
		_, _ = io.WriteString(w, stepoutClashNodes)
		hd := http.Header{}
		if strings.HasSuffix(source, "/bad") {
			hd.Set("Subscription-Userinfo", "upload=x")
		} else {
			hd.Set("Subscription-Userinfo", "upload=1; download=2; total=3; expire=4102444800")
		}
		return 200, hd, nil
	}
	flowID := create(t, flowH, "subscriptions", Spec{Name: "flow-sub", Source: "remote", URLs: []string{"https://source.example/sub"}})
	export := request(t, flowH, "GET", basePath()+"/subscriptions/"+flowID+"/export?target=mihomo", nil)
	if export.Code != 200 || !strings.Contains(export.Header().Get("Subscription-Userinfo"), "upload=1") {
		t.Fatalf("flow header on export: %d %q", export.Code, export.Header().Get("Subscription-Userinfo"))
	}
	beforeFlow := conditionalCalls.Load()
	flow := request(t, flowH, "GET", "/"+testKey+"/api/sub/flow/flow-sub", nil)
	if flow.Code != 200 || !strings.Contains(flow.Body.String(), "\"upload\":1") || conditionalCalls.Load() != beforeFlow {
		t.Fatalf("flow read failed: %d %s calls=%d", flow.Code, flow.Body.String(), conditionalCalls.Load())
	}
	if r := request(t, flowH, "POST", "/"+testKey+"/api/sub/flow/flow-sub", nil); r.Code != 405 {
		t.Fatalf("flow method: %d", r.Code)
	}
	if r := request(t, flowH, "GET", "/"+testKey+"/api/sub/flow/missing", nil); r.Code != 404 {
		t.Fatalf("flow missing: %d", r.Code)
	}
	create(t, flowH, "subscriptions", Spec{Name: "flow-bad", Source: "remote", URLs: []string{"https://source.example/bad"}})
	if r := request(t, flowH, "GET", "/"+testKey+"/api/sub/flow/flow-bad", nil); r.Code != 422 {
		t.Fatalf("flow bad header: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, flowH, "GET", "/"+testKey+"/api/sub/notflow/flow-sub", nil); r.Code == 200 {
		t.Fatalf("invalid sub route unexpectedly handled: %d", r.Code)
	}
}

func basePath() string { return "/manage/" + testKey + "/api" }

func TestStepoutCollectionsCRUDAndDownload(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "src-a", Source: "local", Content: stepoutClashNodes})
	root := "/" + testKey + "/api"
	if r := request(t, h, "GET", root+"/collections", nil); r.Code != 200 || string(stepoutData(t, r.Body.Bytes())) != "[]" {
		t.Fatalf("initial collections: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "POST", root+"/collections", map[string]any{"subscriptions": []string{"src-a"}}); r.Code != 400 {
		t.Fatalf("invalid group create: %d", r.Code)
	}
	if r := request(t, h, "POST", root+"/collections", map[string]any{"name": "mix", "subscriptions": []string{"src-a"}}); r.Code != 201 {
		t.Fatalf("create group: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "POST", root+"/collections", map[string]any{"name": "mix", "subscriptions": []string{"src-a"}}); r.Code != 400 {
		t.Fatalf("duplicate group: %d", r.Code)
	}
	put := request(t, h, "PUT", root+"/collections", []any{map[string]any{"name": "mix", "subscriptions": []string{"src-a"}, "script": "function operator(proxies) { proxies[0].name = 'scripted'; return proxies; }"}})
	if put.Code != 200 {
		t.Fatalf("replace groups: %d %s", put.Code, put.Body.String())
	}
	if r := stepoutDo(t, h, "PUT", root+"/collections", "application/json", "null", nil); r.Code != 400 {
		t.Fatalf("null replace accepted: %d", r.Code)
	}
	if r := request(t, h, "PUT", root+"/collections", []any{map[string]any{"subscriptions": []string{"src-a"}}}); r.Code != 400 {
		t.Fatalf("invalid replace accepted: %d", r.Code)
	}
	if r := request(t, h, "GET", root+"/collections", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "mix") {
		t.Fatalf("list groups: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", root+"/collection/mix", nil); r.Code != 200 {
		t.Fatalf("get group: %d", r.Code)
	}
	if r := request(t, h, "GET", root+"/collection/missing", nil); r.Code != 404 {
		t.Fatalf("missing group: %d", r.Code)
	}
	if r := request(t, h, "PATCH", root+"/collection/mix", map[string]any{"subscriptions": []string{"src-a"}}); r.Code != 200 {
		t.Fatalf("patch group: %d %s", r.Code, r.Body.String())
	}
	if r := stepoutDo(t, h, "PATCH", root+"/collection/mix", "application/json", "{", nil); r.Code != 400 {
		t.Fatalf("patch invalid json: %d", r.Code)
	}
	if r := request(t, h, "PATCH", root+"/collection/missing", map[string]any{"name": "x"}); r.Code != 404 {
		t.Fatalf("patch missing group: %d", r.Code)
	}
	if r := request(t, h, "DELETE", root+"/collections", nil); r.Code != 405 {
		t.Fatalf("delete collection list: %d", r.Code)
	}
	if r := stepoutDo(t, h, "POST", root+"/collections", "application/json", "{", nil); r.Code != 400 {
		t.Fatalf("post invalid json: %d", r.Code)
	}

	download := "/" + testKey + "/download/collection/mix"
	if r := request(t, h, "GET", download+"?target=clash", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "scripted") {
		t.Fatalf("collection download: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", download+"/mihomo", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "proxies:") {
		t.Fatalf("collection path target: %d %s", r.Code, r.Body.String())
	}
	for _, target := range []string{"ClashMeta", "Stash", "V2Ray", "Loon"} {
		if r := request(t, h, "GET", download+"?target="+target, nil); r.Code != 200 {
			t.Fatalf("collection target %s: %d %s", target, r.Code, r.Body.String())
		}
	}
	ua := stepoutDo(t, h, "GET", download, "", "", map[string]string{"User-Agent": "Surge/5.0"})
	if ua.Code != 200 || !strings.Contains(ua.Body.String(), "[Proxy]") {
		t.Fatalf("collection UA target: %d %s", ua.Code, ua.Body.String())
	}
	if r := request(t, h, "GET", download+"?target=bogus", nil); r.Code != 422 {
		t.Fatalf("collection invalid target: %d", r.Code)
	}
	if r := request(t, h, "POST", download, nil); r.Code != 405 {
		t.Fatalf("collection download method: %d", r.Code)
	}
	if r := request(t, h, "GET", root+"/download/collection/missing", nil); r.Code != 404 {
		t.Fatalf("collection download missing: %d", r.Code)
	}
	if r := request(t, h, "GET", download+"/mihomo/extra", nil); r.Code != 404 {
		t.Fatalf("collection download too deep: %d", r.Code)
	}
	if r := request(t, h, "PUT", root+"/collections", []any{
		map[string]any{"name": "broken", "subscriptions": []string{"missing"}},
		map[string]any{"name": "scriptfail", "subscriptions": []string{"src-a"}, "script": "function operator(p) { throw new Error('boom'); }"},
		map[string]any{"name": "mix", "subscriptions": []string{"src-a"}},
	}); r.Code != 200 {
		t.Fatalf("replace error groups: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", "/"+testKey+"/download/collection/broken", nil); r.Code != 422 {
		t.Fatalf("missing source download: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", "/"+testKey+"/download/collection/scriptfail", nil); r.Code != 422 {
		t.Fatalf("script failure download: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "DELETE", root+"/collection/mix", nil); r.Code != 200 {
		t.Fatalf("delete group: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", root+"/collection/mix", nil); r.Code != 404 {
		t.Fatalf("deleted group still visible: %d", r.Code)
	}
}

func TestStepoutTokensNamedSharesAndGrantValidation(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "src-a", Source: "local", Content: stepoutClashNodes})
	create(t, h, "files", Spec{Name: "f1", Source: "local", Content: "file-body"})
	if r := request(t, h, "POST", "/"+testKey+"/api/collections", map[string]any{"name": "mix", "subscriptions": []string{"src-a"}}); r.Code != 201 {
		t.Fatalf("create collection: %d %s", r.Code, r.Body.String())
	}
	root := "/" + testKey + "/api"
	subToken := stepoutToken(t, h, map[string]any{"type": "sub", "name": "src-a", "count": 1})
	if r := request(t, h, "GET", root+"/tokens", nil); r.Code != 200 || strings.Contains(r.Body.String(), subToken) {
		t.Fatalf("token list leaked secret: %d %s", r.Code, r.Body.String())
	}
	subShare := "/share/sub/src-a?token=" + subToken + "&refresh=true&noCache=true"
	if r := request(t, h, "GET", subShare, nil); r.Code != 200 || !strings.Contains(r.Body.String(), "one") {
		t.Fatalf("sub named share: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", subShare, nil); r.Code != 404 {
		t.Fatalf("limited sub token reused: %d", r.Code)
	}
	colToken := stepoutToken(t, h, map[string]any{"type": "col", "name": "mix", "count": 1})
	if r := request(t, h, "GET", "/share/col/mix?token="+colToken, nil); r.Code != 200 || r.Body.Len() == 0 {
		t.Fatalf("col named share: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", "/share/col/mix?token="+colToken, nil); r.Code != 404 {
		t.Fatalf("limited col token reused: %d", r.Code)
	}
	fileToken := stepoutToken(t, h, map[string]any{"type": "file", "name": "f1", "count": 1})
	if r := request(t, h, "GET", "/share/file/f1?token="+fileToken, nil); r.Code != 200 || r.Body.String() != "file-body" {
		t.Fatalf("file named share: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", "/share/file/f1?token="+fileToken, nil); r.Code != 404 {
		t.Fatalf("limited file token reused: %d", r.Code)
	}
	explicit := stepoutToken(t, h, map[string]any{
		"payload": map[string]any{"type": "file", "name": "f1"},
		"options": map[string]any{"token": "stepout-explicit-token", "count": 0},
	})
	if explicit != "stepout-explicit-token" {
		t.Fatalf("explicit token changed: %q", explicit)
	}
	for i := 0; i < 2; i++ {
		if r := request(t, h, "GET", "/share/file/f1?token=stepout-explicit-token", nil); r.Code != 200 {
			t.Fatalf("unlimited token failed: %d", r.Code)
		}
	}
	if r := request(t, h, "DELETE", root+"/token/stepout-explicit-token", nil); r.Code != 200 {
		t.Fatalf("revoke token: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", "/share/file/f1?token=stepout-explicit-token", nil); r.Code != 404 {
		t.Fatalf("revoked token still valid: %d", r.Code)
	}
	if r := request(t, h, "DELETE", root+"/token/stepout-explicit-token", nil); r.Code != 400 {
		t.Fatalf("revoke missing token: %d", r.Code)
	}
	h1 := stepoutToken(t, h, map[string]any{"type": "file", "name": "f1", "options": map[string]any{"expiresIn": "1h"}})
	if h1 == "" {
		t.Fatal("duration token missing")
	}
	if r := request(t, h, "GET", "/share/file/f1?token="+h1, nil); r.Code != 200 {
		t.Fatalf("unexpired token rejected: %d", r.Code)
	}
	expired := stepoutToken(t, h, map[string]any{"type": "file", "name": "f1", "exp": 1000})
	if r := request(t, h, "GET", "/share/file/f1?token="+expired, nil); r.Code != 404 {
		t.Fatalf("expired token accepted: %d", r.Code)
	}
	if r := request(t, h, "GET", "/share/file/missing?token="+stepoutToken(t, h, map[string]any{"type": "file", "name": "missing"}), nil); r.Code != 404 {
		t.Fatalf("missing share target: %d", r.Code)
	}
	if r := request(t, h, "GET", "/share/sub/src-a/extra/too?token=x", nil); r.Code != 404 {
		t.Fatalf("too many named share parts: %d", r.Code)
	}
	if r := request(t, h, "POST", "/share/sub/src-a?token=x", nil); r.Code != 404 {
		t.Fatalf("non-GET named share accepted: %d", r.Code)
	}
	if r := request(t, h, "GET", "/share/sub/src-a", nil); r.Code != 404 {
		t.Fatalf("tokenless named share accepted: %d", r.Code)
	}
	// tokenAPI 未匹配方法/路径。
	if r := request(t, h, "PUT", root+"/token", map[string]any{}); r.Code != 405 {
		t.Fatalf("token method: %d", r.Code)
	}
	if r := request(t, h, "GET", root+"/token", nil); r.Code != 405 {
		t.Fatalf("token GET: %d", r.Code)
	}
	// 签发与期限校验分支。
	stepoutToken(t, h, map[string]any{"payload": map[string]any{"type": "file", "name": "f1"}, "options": map[string]any{"token": "dup-token"}})
	badRequests := []any{
		map[string]any{"type": "sub", "name": ""},
		map[string]any{"type": "bogus", "name": "x"},
		map[string]any{"type": "sub", "name": "x", "token": strings.Repeat("t", 513)},
		map[string]any{"type": "sub", "name": "x", "options": map[string]any{"expiresIn": "bad"}},
		map[string]any{"type": "sub", "name": "x", "options": map[string]any{"expiresIn": "0s"}},
		map[string]any{"type": "sub", "name": "x", "options": map[string]any{"mode": "datetime", "exp": 1000}},
		map[string]any{"type": "sub", "name": "x", "options": map[string]any{"mode": "count"}},
		map[string]any{"type": "sub", "name": "x", "options": map[string]any{"mode": "bogus"}},
		map[string]any{"type": "sub", "name": "x", "options": map[string]any{"mode": "duration", "expiresUnit": "x", "expiresValue": 1}},
		map[string]any{"type": "sub", "name": "x", "options": map[string]any{"mode": "duration", "expiresUnit": "y", "expiresValue": 1e9}},
		map[string]any{"payload": map[string]any{"type": "file", "name": "f1"}, "options": map[string]any{"token": "dup-token"}},
		map[string]any{"payload": map[string]any{"type": "file", "name": "f1"}, "options": map[string]any{"count": 1, "usedCount": 2}},
	}
	for i, body := range badRequests {
		if r := request(t, h, "POST", root+"/token", body); r.Code == 200 {
			t.Fatalf("bad token request %d accepted: %s", i, r.Body.String())
		}
	}
	for _, options := range []map[string]any{
		{"mode": "duration", "expiresUnit": "lifetime", "expiresValue": 0},
		{"mode": "duration", "expiresUnit": "d", "expiresValue": 2},
		{"mode": "count", "count": 2},
		{"mode": "datetime", "exp": time.Now().Add(time.Hour).UnixMilli()},
	} {
		if r := request(t, h, "POST", root+"/token", map[string]any{"payload": map[string]any{"type": "file", "name": "f1"}, "options": options}); r.Code != 200 {
			t.Fatalf("valid options %v rejected: %d %s", options, r.Code, r.Body.String())
		}
	}
	// 直接验证 grantInput 的路径分支和时长边界。
	for _, in := range []grantInput{
		{Type: "file", Name: "f1", Count: 1},
		{Type: "file", Name: "f1", Options: struct {
			Mode, ExpiresIn, Token string
			Count, UsedCount       int
			Exp                    int64
			ExpiresValue           float64
			ExpiresUnit            string
		}{Mode: "duration", ExpiresUnit: "h", ExpiresValue: 1}},
	} {
		if _, err := in.grant(); err != nil {
			t.Fatalf("direct grant rejected: %v", err)
		}
	}
}

func TestStepoutGistBranches(t *testing.T) {
	h := newTestHandler(t, nil)
	fileID := create(t, h, "files", Spec{Name: "gist-file", Source: "local", Content: "hello-gist"})
	subID := create(t, h, "subscriptions", Spec{Name: "gist-sub", Source: "local", Content: stepoutClashNodes})
	var mu sync.Mutex
	var lastMethod, lastPath, lastAuth string
	var status int
	var responseBody string
	oldTransport := http.DefaultTransport
	http.DefaultTransport = stepoutRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			_, _ = io.ReadAll(req.Body)
		}
		mu.Lock()
		lastMethod, lastPath, lastAuth = req.Method, req.URL.Path, req.Header.Get("Authorization")
		code, payload := status, responseBody
		mu.Unlock()
		return stepoutResponse(code, payload), nil
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	setResponse := func(code int, payload string) {
		mu.Lock()
		status, responseBody = code, payload
		mu.Unlock()
	}

	// 方法、内容类型、解码和未知动作分支。
	if r := stepoutStudioJSON(t, h, "GET", "/api/v1/gist/backup", nil); r.Code != 405 {
		t.Fatalf("gist method: %d", r.Code)
	}
	if r := stepoutStudioDo(t, h, "POST", "/api/v1/gist/backup", "text/plain", "{}"); r.Code != 415 {
		t.Fatalf("gist content type: %d", r.Code)
	}
	if r := stepoutStudioDo(t, h, "POST", "/api/v1/gist/backup", "application/json", "{"); r.Code != 400 {
		t.Fatalf("gist invalid json: %d", r.Code)
	}
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/unknown", map[string]any{"token": "tok"}); r.Code != 404 {
		t.Fatalf("gist unknown action: %d", r.Code)
	}

	// 备份成功、默认名称、更新与上传失败。
	setResponse(201, `{"id":"backupid123"}`)
	r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/backup", map[string]any{"token": "ghp_test", "name": "backup.tgz"})
	if r.Code != 200 || !strings.Contains(r.Body.String(), "backupid123") || lastMethod != "POST" || !strings.HasSuffix(lastPath, "/gists") {
		t.Fatalf("gist backup: %d %s method=%s path=%s", r.Code, r.Body.String(), lastMethod, lastPath)
	}
	h.cfg.GistToken = "ghp_config"
	setResponse(200, `{"id":"backupid123"}`)
	r = stepoutStudioJSON(t, h, "POST", "/api/v1/gist/backup", map[string]any{"id": "backupid123"})
	if r.Code != 200 || !strings.Contains(r.Body.String(), "stepout-backup.tar.gz") || lastMethod != "PATCH" || lastAuth != "Bearer ghp_config" {
		t.Fatalf("gist backup update: %d %s method=%s auth=%s", r.Code, r.Body.String(), lastMethod, lastAuth)
	}
	h.cfg.GistToken = ""
	setResponse(500, `{"message":"fail"}`)
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/backup", map[string]any{"token": "ghp_test"}); r.Code != 502 {
		t.Fatalf("gist backup upload failure: %d %s", r.Code, r.Body.String())
	}

	// 快照失败分支。
	hSnapErr := newTestHandler(t, nil)
	if err := os.WriteFile(filepath.Join(hSnapErr.store.root, "backups"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := stepoutStudioJSON(t, hSnapErr, "POST", "/api/v1/gist/backup", map[string]any{"token": "ghp_test"}); r.Code != 500 {
		t.Fatalf("gist snapshot failure: %d %s", r.Code, r.Body.String())
	}

	// 恢复成功：将被测快照以二进制封装放入模拟 Gist 响应。
	info, err := h.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	f, unpin, err := h.store.openBackup(info.Name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	unpin()
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := json.Marshal(map[string]any{
		"files": map[string]any{
			"restore.tgz": map[string]any{"content": "gistsync-binary-v1\n" + base64.StdEncoding.EncodeToString(data)},
		},
	})
	setResponse(200, string(stored))
	r = stepoutStudioJSON(t, h, "POST", "/api/v1/gist/restore", map[string]any{"token": "ghp_test", "id": "restoreid123", "name": "restore.tgz"})
	if r.Code != 200 || !strings.Contains(r.Body.String(), "restored") || lastMethod != "GET" || !strings.HasSuffix(lastPath, "/gists/restoreid123") {
		t.Fatalf("gist restore: %d %s method=%s path=%s", r.Code, r.Body.String(), lastMethod, lastPath)
	}
	setResponse(500, `{}`)
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/restore", map[string]any{"token": "ghp_test", "id": "restoreid123", "name": "restore.tgz"}); r.Code != 502 {
		t.Fatalf("gist restore download failure: %d", r.Code)
	}
	badStored, _ := json.Marshal(map[string]any{"files": map[string]any{"bad.tgz": map[string]any{"content": "not-a-tar"}}})
	setResponse(200, string(badStored))
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/restore", map[string]any{"token": "ghp_test", "id": "restoreid123", "name": "bad.tgz"}); r.Code != 400 {
		t.Fatalf("gist restore invalid archive: %d %s", r.Code, r.Body.String())
	}

	// 发布分支：目标非法、资源缺失、导出失败、成功创建/更新与上传失败。
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/publish", map[string]any{"token": "ghp_test", "kind": "subscriptions", "resourceId": subID, "target": "bogus"}); r.Code != 400 {
		t.Fatalf("publish invalid target: %d", r.Code)
	}
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/publish", map[string]any{"token": "ghp_test", "kind": "subscriptions", "resourceId": "00000000000000000000000000000000", "target": "mihomo"}); r.Code != 404 {
		t.Fatalf("publish missing resource: %d", r.Code)
	}
	badTemplateID := create(t, h, "subscriptions", Spec{Name: "bad-tpl", Source: "local", Content: stepoutClashNodes, Template: "proxies: [invalid"})
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/publish", map[string]any{"token": "ghp_test", "kind": "subscriptions", "resourceId": badTemplateID, "target": "mihomo"}); r.Code != 422 {
		t.Fatalf("publish export failure: %d %s", r.Code, r.Body.String())
	}
	setResponse(201, `{"id":"gistpub123"}`)
	r = stepoutStudioJSON(t, h, "POST", "/api/v1/gist/publish", map[string]any{"token": "ghp_test", "kind": "subscriptions", "resourceId": subID, "target": "mihomo"})
	if r.Code != 200 || !strings.Contains(r.Body.String(), "gistpub123") || lastMethod != "POST" {
		t.Fatalf("publish subscription: %d %s method=%s", r.Code, r.Body.String(), lastMethod)
	}
	setResponse(200, `{"id":"gistpub123"}`)
	r = stepoutStudioJSON(t, h, "POST", "/api/v1/gist/publish", map[string]any{"token": "ghp_test", "id": "gistpub123", "kind": "files", "resourceId": fileID, "name": "custom.txt"})
	if r.Code != 200 || !strings.Contains(r.Body.String(), "custom.txt") || lastMethod != "PATCH" {
		t.Fatalf("publish file update: %d %s method=%s", r.Code, r.Body.String(), lastMethod)
	}
	setResponse(500, `{}`)
	if r := stepoutStudioJSON(t, h, "POST", "/api/v1/gist/publish", map[string]any{"token": "ghp_test", "kind": "files", "resourceId": fileID}); r.Code != 502 {
		t.Fatalf("publish upload failure: %d", r.Code)
	}
}

func TestStepoutMaxQueueReturns503(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	started := make(chan struct{})
	var startOnce sync.Once
	h := newTestHandler(t, func(ctx context.Context, source string, headers map[string]string, w io.Writer) error {
		startOnce.Do(func() { close(started) })
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		_, err := io.WriteString(w, stepoutClashNodes)
		return err
	})
	h.cfg.MaxQueue = 1
	h.cfg.Timeout = 5 * time.Second
	h.slots = make(chan struct{}, 1)
	id := create(t, h, "subscriptions", Spec{Name: "blocked", Source: "remote", URLs: []string{"https://source.example/block"}})
	path := basePath() + "/subscriptions/" + id + "/export?target="
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, target := range []string{"clash", "shadowrocket"} {
		wg.Add(1)
		go func(idx int, target string) {
			defer wg.Done()
			codes[idx] = request(t, h, "GET", path+target, nil).Code
		}(i, target)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first export did not start")
	}
	deadline := time.Now().Add(2 * time.Second)
	for h.foregroundWaiters.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if h.foregroundWaiters.Load() < 1 {
		t.Fatalf("second request did not queue: %d", h.foregroundWaiters.Load())
	}
	full := request(t, h, "GET", path+"uri", nil)
	if full.Code != 503 || full.Header().Get("Retry-After") != "2" || !strings.Contains(full.Body.String(), "queue full") {
		unblock()
		wg.Wait()
		t.Fatalf("queue full response: %d %q %s", full.Code, full.Header().Get("Retry-After"), full.Body.String())
	}
	unblock()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("queued exports did not finish")
	}
	if codes[0] != 200 || codes[1] != 200 {
		t.Fatalf("queued export codes: %v", codes)
	}
}
