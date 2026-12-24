package manager

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/cache"
)

// guardNodes 生成指定名称的有效单节点订阅文本。
func guardNodes(name string) string {
	return "proxies:\n  - {name: " + name + ", type: ss, server: node.example.com, port: 443, cipher: aes-128-gcm, password: pass}\n"
}

// guardExport 请求指定订阅的 clash 导出并返回响应正文。
func guardExport(t *testing.T, h *Handler, id string, force bool) *bytes.Buffer {
	path := "/manage/" + testKey + "/api/subscriptions/" + id + "/export?target=clash"
	if force {
		path += "&refresh=true"
	}
	rec := request(t, h, "GET", path, nil)
	return bytes.NewBuffer(append([]byte(nil), rec.Body.Bytes()...))
}

// guardFetchMap 保存按 URL 可变的远程订阅内容。
type guardFetchMap struct {
	mu   sync.Mutex
	body map[string]string
}

// set 更新指定 URL 的上游响应正文。
func (g *guardFetchMap) set(url, body string) {
	g.mu.Lock()
	g.body[url] = body
	g.mu.Unlock()
}

// fetch 返回当前 URL 的上游正文。
func (g *guardFetchMap) fetch(_ context.Context, url string, _ map[string]string, w io.Writer) error {
	g.mu.Lock()
	body := g.body[url]
	g.mu.Unlock()
	_, err := io.WriteString(w, body)
	return err
}

// guardStatus 返回订阅导出 HTTP 状态码。
func guardStatus(t *testing.T, h *Handler, id string, force bool) int {
	path := "/manage/" + testKey + "/api/subscriptions/" + id + "/export?target=clash"
	if force {
		path += "&refresh=true"
	}
	return request(t, h, "GET", path, nil).Code
}

// TestSubscriptionGuardKeepsLastValidPerSourceAndUpdatesOthers 验证坏源回退最后有效数据且其他源继续更新。
func TestSubscriptionGuardKeepsLastValidPerSourceAndUpdatesOthers(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 30 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{
		"https://source.example/a": guardNodes("alpha"),
		"https://source.example/b": guardNodes("beta"),
	}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "guarded", Source: "remote", URLs: []string{"https://source.example/a", "https://source.example/b"}})
	if body := guardExport(t, h, id, false); !bytes.Contains(body.Bytes(), []byte("alpha")) || !bytes.Contains(body.Bytes(), []byte("beta")) {
		t.Fatalf("initial export missing nodes: %s", body.String())
	}
	cases := []struct{ bad, next, want string }{
		{"<!DOCTYPE html><html><body>502 Bad Gateway</body></html>", "gamma", "gamma"},
		{"   \n\t", "delta", "delta"},
		{"not a subscription {broken", "epsilon", "epsilon"},
	}
	for _, tc := range cases {
		time.Sleep(45 * time.Millisecond)
		fm.set("https://source.example/a", tc.bad)
		fm.set("https://source.example/b", guardNodes(tc.next))
		body := guardExport(t, h, id, false)
		text := body.String()
		if !strings.Contains(text, "alpha") || !strings.Contains(text, tc.want) || strings.Contains(text, "Bad Gateway") {
			t.Fatalf("fallback failed for %q: %s", tc.bad, text)
		}
	}
	if code := guardStatus(t, h, id, true); code == 200 {
		t.Fatal("force refresh reused stale guarded source")
	}
}

// TestSubscriptionGuardIsolationRestartAndPolicy 验证跨资源版本隔离、重启持久化与回退策略。
func TestSubscriptionGuardIsolationRestartAndPolicy(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 30 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{"https://source.example/shared": guardNodes("alpha")}}
	h.cfg.Fetch = fm.fetch
	a := create(t, h, "subscriptions", Spec{Name: "a", Source: "remote", URLs: []string{"https://source.example/shared"}})
	if code := guardStatus(t, h, a, false); code != 200 {
		t.Fatalf("initial A failed: %d", code)
	}
	b := create(t, h, "subscriptions", Spec{Name: "b", Source: "remote", URLs: []string{"https://source.example/shared"}})
	time.Sleep(45 * time.Millisecond)
	fm.set("https://source.example/shared", "<html>bad gateway</html>")
	if code := guardStatus(t, h, b, false); code == 200 {
		t.Fatal("resource B reused resource A guard")
	}
	if code := guardStatus(t, h, a, false); code != 200 {
		t.Fatalf("resource A lost its guard: %d", code)
	}
	rec, _ := h.store.Get("subscriptions", a)
	rec.Spec.Name = "a2"
	if _, err := h.store.Save("subscriptions", a, rec.Spec); err != nil {
		t.Fatal(err)
	}
	time.Sleep(45 * time.Millisecond)
	if code := guardStatus(t, h, a, false); code == 200 {
		t.Fatal("new revision reused old revision guard")
	}
	// 重启后从磁盘缓存恢复最后有效数据。
	fm.set("https://source.example/shared", guardNodes("fresh"))
	h3 := newTestHandler(t, nil)
	h3.cfg.CacheTTL = 30 * time.Millisecond
	h3.cfg.StaleTTL = 2 * time.Second
	fm3 := &guardFetchMap{body: map[string]string{"https://source.example/restart": guardNodes("persist")}}
	h3.cfg.Fetch = fm3.fetch
	id3 := create(t, h3, "subscriptions", Spec{Name: "restart", Source: "remote", URLs: []string{"https://source.example/restart"}})
	if code := guardStatus(t, h3, id3, false); code != 200 {
		t.Fatalf("restart initial failed: %d", code)
	}
	time.Sleep(45 * time.Millisecond)
	fm3.set("https://source.example/restart", "<html>error</html>")
	c2, err := cache.New(h3.cfg.CacheDir, 60, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	cfg2 := h3.cfg
	cfg2.Cache = c2
	h4, err := New(cfg2)
	if err != nil {
		t.Fatal(err)
	}
	if code := guardStatus(t, h4, id3, false); code != 200 {
		t.Fatalf("guard did not survive restart: %d", code)
	}
}

// TestSubscriptionGuardRespectsDisableStaleAndExpiry 验证禁用回退和保留过期边界。
func TestSubscriptionGuardRespectsDisableStaleAndExpiry(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 25 * time.Millisecond
	h.cfg.StaleTTL = 60 * time.Millisecond
	fm := &guardFetchMap{body: map[string]string{
		"https://source.example/d": guardNodes("disable"),
		"https://source.example/e": guardNodes("expire"),
	}}
	h.cfg.Fetch = fm.fetch
	disable := create(t, h, "subscriptions", Spec{Name: "disable", Source: "remote", URLs: []string{"https://source.example/d"}, Refresh: RefreshPolicy{DisableStale: true}})
	expire := create(t, h, "subscriptions", Spec{Name: "expire", Source: "remote", URLs: []string{"https://source.example/e"}})
	if guardStatus(t, h, disable, false) != 200 || guardStatus(t, h, expire, false) != 200 {
		t.Fatal("initial policy export failed")
	}
	time.Sleep(35 * time.Millisecond)
	fm.set("https://source.example/d", "<html>bad</html>")
	fm.set("https://source.example/e", "<html>bad</html>")
	if guardStatus(t, h, disable, false) == 200 {
		t.Fatal("disableStale still used guard fallback")
	}
	time.Sleep(80 * time.Millisecond)
	if guardStatus(t, h, expire, false) == 200 {
		t.Fatal("expired guard fallback still accepted")
	}
}

// TestSubscriptionGuardConcurrentAndFilesUnaffected 验证并发回退与文本文件不受订阅保护影响。
func TestSubscriptionGuardConcurrentAndFilesUnaffected(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 30 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{
		"https://source.example/c": guardNodes("alpha"),
		"https://source.example/f": "plain text file",
	}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "conc", Source: "remote", URLs: []string{"https://source.example/c"}})
	if guardStatus(t, h, id, false) != 200 {
		t.Fatal("initial concurrent export failed")
	}
	fileID := create(t, h, "files", Spec{Name: "txt", Source: "remote", URLs: []string{"https://source.example/f"}})
	filePath := "/manage/" + testKey + "/api/files/" + fileID + "/export"
	if r := request(t, h, "GET", filePath, nil); r.Code != 200 || r.Body.String() != "plain text file" {
		t.Fatalf("file export failed: %d %s", r.Code, r.Body.String())
	}
	time.Sleep(45 * time.Millisecond)
	fm.set("https://source.example/c", "<html>bad</html>")
	fm.set("https://source.example/f", "<!DOCTYPE html><html>file text</html>")
	if r := request(t, h, "GET", filePath+"?refresh=true", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "file text") {
		t.Fatalf("file update was guarded: %d %s", r.Code, r.Body.String())
	}
	var wg sync.WaitGroup
	errs := make(chan string, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := guardExport(t, h, id, false).String()
			if !strings.Contains(body, "alpha") {
				errs <- body
			}
		}()
	}
	wg.Wait()
	close(errs)
	for bad := range errs {
		t.Fatalf("concurrent fallback failed: %s", bad)
	}
}

// TestSubscriptionGuardHonorsSourceLimit 验证超出源字节上限不会覆盖且回退受上限约束。
func TestSubscriptionGuardHonorsSourceLimit(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 30 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	h.cfg.SourceMaxBytes = int64(len(guardNodes("alpha")) + 8)
	fm := &guardFetchMap{body: map[string]string{"https://source.example/limit": guardNodes("alpha")}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "limit", Source: "remote", URLs: []string{"https://source.example/limit"}})
	if guardStatus(t, h, id, false) != 200 {
		t.Fatal("initial limit export failed")
	}
	time.Sleep(45 * time.Millisecond)
	fm.set("https://source.example/limit", guardNodes("oversized")+strings.Repeat("x", 128))
	if code := guardStatus(t, h, id, false); code != 200 {
		t.Fatalf("limit fallback failed: %d", code)
	}
	fm.set("https://source.example/limit", guardNodes("oversized")+strings.Repeat("x", 128))
	if code := guardStatus(t, h, id, true); code == 200 {
		t.Fatal("force accepted oversized source")
	}
}
