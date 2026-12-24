package manager

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/cache"
)

// guardManyNodes 生成指定数量且名称唯一的有效订阅节点。
func guardManyNodes(prefix string, n int) string {
	var b strings.Builder
	b.WriteString("proxies:\n")
	for i := 0; i < n; i++ {
		b.WriteString("  - {name: " + prefix + "-" + itoaGuard(i) + ", type: ss, server: node.example.com, port: 443, cipher: aes-128-gcm, password: pass}\n")
	}
	return b.String()
}

// itoaGuard 将小整数转为十进制文本，避免测试依赖格式化包。
func itoaGuard(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// guardCountNodes 统计导出正文中指定前缀的节点名称数量。
func guardCountNodes(body, prefix string) int {
	count := 0
	for i := 0; i < 64; i++ {
		if strings.Contains(body, prefix+"-"+itoaGuard(i)) {
			count++
		}
	}
	return count
}

// guardFetchDirect 直接按订阅保护上下文抓取指定资源，绕开输出缓存验证源保护。
func guardFetchDirect(t *testing.T, h *Handler, id string, force bool) (string, error) {
	t.Helper()
	rec, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if force {
		ctx = context.WithValue(ctx, refreshSourceKey{}, time.Now())
	}
	ctx = withSourceGuard(ctx, rec, force)
	var out bytes.Buffer
	err = h.fetch(ctx, rec.Spec.URLs[0], rec.Spec.Headers, &out)
	return out.String(), err
}

// TestRefreshGuardPolicyValidation 验证阈值与回退秒数的合法范围和边界。
func TestRefreshGuardPolicyValidation(t *testing.T) {
	base := Spec{Name: "policy", Source: "remote", URLs: []string{"https://source.example/p"}}
	for _, v := range []int{0, 1, 50, 99} {
		s := base
		s.Refresh = RefreshPolicy{MaxDropPercent: v}
		if err := ValidateSpec("subscriptions", s); err != nil {
			t.Fatalf("maxDropPercent=%d rejected: %v", v, err)
		}
	}
	for _, v := range []int{-1, 100, 101} {
		s := base
		s.Refresh = RefreshPolicy{MaxDropPercent: v}
		if err := ValidateSpec("subscriptions", s); !errors.Is(err, ErrInvalid) {
			t.Fatalf("maxDropPercent=%d accepted: %v", v, err)
		}
	}
	for _, v := range []int{0, 1, 2592000} {
		s := base
		s.Refresh = RefreshPolicy{MaxStaleSeconds: v}
		if err := ValidateSpec("subscriptions", s); err != nil {
			t.Fatalf("maxStaleSeconds=%d rejected: %v", v, err)
		}
	}
	for _, v := range []int{-1, 2592001} {
		s := base
		s.Refresh = RefreshPolicy{MaxStaleSeconds: v}
		if err := ValidateSpec("subscriptions", s); !errors.Is(err, ErrInvalid) {
			t.Fatalf("maxStaleSeconds=%d accepted: %v", v, err)
		}
	}
}

// TestDropGuardRejectsStrictDropAndAllowsBoundary 验证严格超过阈值才拒绝并回退，等于边界允许更新。
func TestDropGuardRejectsStrictDropAndAllowsBoundary(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 25 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{
		"https://source.example/drop":     guardManyNodes("old", 10),
		"https://source.example/boundary": guardManyNodes("edge", 10),
	}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "drop", Source: "remote", URLs: []string{"https://source.example/drop"}, Refresh: RefreshPolicy{MaxDropPercent: 50}})
	boundary := create(t, h, "subscriptions", Spec{Name: "boundary", Source: "remote", URLs: []string{"https://source.example/boundary"}, Refresh: RefreshPolicy{MaxDropPercent: 50}})
	body, err := guardFetchDirect(t, h, id, false)
	if err != nil || guardCountNodes(body, "old") != 10 {
		t.Fatalf("initial node count mismatch: %v", err)
	}
	if body, err = guardFetchDirect(t, h, boundary, false); err != nil || guardCountNodes(body, "edge") != 10 {
		t.Fatalf("boundary initial failed: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	fm.set("https://source.example/drop", guardManyNodes("bad", 4))
	body, err = guardFetchDirect(t, h, id, false)
	if err != nil || guardCountNodes(body, "old") != 10 || strings.Contains(body, "bad-") {
		t.Fatalf("60%% drop was not rejected: %v %s", err, body)
	}
	if _, err = guardFetchDirect(t, h, id, true); err == nil {
		t.Fatal("force accepted a drop beyond threshold")
	}
	fm.set("https://source.example/boundary", guardManyNodes("half", 5))
	body, err = guardFetchDirect(t, h, boundary, false)
	if err != nil || guardCountNodes(body, "half") != 5 || strings.Contains(body, "edge-") {
		t.Fatalf("50%% boundary update was rejected: %v %s", err, body)
	}
}

// TestDropGuardDisabledKeepsLegacyBehavior 验证 maxDropPercent 为 0 时仍接受骤减。
func TestDropGuardDisabledKeepsLegacyBehavior(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 25 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{"https://source.example/off": guardManyNodes("old", 10)}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "off", Source: "remote", URLs: []string{"https://source.example/off"}})
	if _, err := guardFetchDirect(t, h, id, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	fm.set("https://source.example/off", guardManyNodes("tiny", 1))
	body, err := guardFetchDirect(t, h, id, false)
	if err != nil || guardCountNodes(body, "tiny") != 1 || strings.Contains(body, "old-") {
		t.Fatalf("disabled drop guard changed old behavior: %v %s", err, body)
	}
}

// TestDropGuardMultiSourceIsPerSource 验证多源场景下仅拒绝超阈值源，其他源正常更新。
func TestDropGuardMultiSourceIsPerSource(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 25 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{
		"https://source.example/m1": guardManyNodes("a", 10),
		"https://source.example/m2": guardManyNodes("b", 10),
	}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "multi", Source: "remote", URLs: []string{"https://source.example/m1", "https://source.example/m2"}, Refresh: RefreshPolicy{MaxDropPercent: 50}})
	if guardStatus(t, h, id, false) != 200 {
		t.Fatal("initial multi export failed")
	}
	time.Sleep(40 * time.Millisecond)
	fm.set("https://source.example/m1", guardManyNodes("bad", 2))
	fm.set("https://source.example/m2", guardManyNodes("c", 6))
	body := guardExport(t, h, id, false).String()
	if guardCountNodes(body, "a") != 10 || guardCountNodes(body, "c") != 6 || strings.Contains(body, "bad-") || strings.Contains(body, "b-") {
		t.Fatalf("multi-source guard mismatch: %s", body)
	}
}

// guardConditionalState 保存可变的条件请求上游响应。
type guardConditionalState struct {
	mu   sync.Mutex
	body string
	etag string
}

// conditional 返回 304 或指定正文，用于验证 304 路径。
func (g *guardConditionalState) conditional(_ context.Context, _ string, headers map[string]string, w io.Writer) (int, http.Header, error) {
	g.mu.Lock()
	body, etag := g.body, g.etag
	g.mu.Unlock()
	if headers["If-None-Match"] == etag {
		return http.StatusNotModified, http.Header{"Etag": {etag}}, nil
	}
	_, err := io.WriteString(w, body)
	return http.StatusOK, http.Header{"Etag": {etag}, "Content-Type": {"text/plain"}}, err
}

// TestDropGuardCachedHitAnd304CannotBypass 验证共享源缓存命中和 304 均不能绕过骤减校验。
func TestDropGuardCachedHitAnd304CannotBypass(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 30 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	state := &guardConditionalState{body: guardManyNodes("old", 10), etag: "\"v1\""}
	h.cfg.FetchConditional = state.conditional
	id := create(t, h, "subscriptions", Spec{Name: "cache", Source: "remote", URLs: []string{"https://source.example/cond"}, Refresh: RefreshPolicy{MaxDropPercent: 50}})
	if body, err := guardFetchDirect(t, h, id, false); err != nil || guardCountNodes(body, "old") != 10 {
		t.Fatalf("initial cache fetch failed: %v", err)
	}
	// 另一资源强制刷新共享源缓存为 2 个节点，原资源缓存命中必须仍拒绝骤减。
	other := create(t, h, "subscriptions", Spec{Name: "other", Source: "remote", URLs: []string{"https://source.example/cond"}})
	state.mu.Lock()
	state.body = guardManyNodes("small", 2)
	state.etag = "\"v2\""
	state.mu.Unlock()
	if code := guardStatus(t, h, other, true); code != 200 {
		t.Fatalf("other force refresh failed: %d", code)
	}
	body, err := guardFetchDirect(t, h, id, false)
	if err != nil || guardCountNodes(body, "old") != 10 || strings.Contains(body, "small-") {
		t.Fatalf("cached source hit bypassed drop guard: %v %s", err, body)
	}
	// 源缓存过期后上游返回 304，旧的 2 节点正文仍必须被拒绝并回退最后有效版本。
	time.Sleep(45 * time.Millisecond)
	body, err = guardFetchDirect(t, h, id, false)
	if err != nil || guardCountNodes(body, "old") != 10 || strings.Contains(body, "small-") {
		t.Fatalf("304 path bypassed drop guard: %v %s", err, body)
	}
	if _, err = guardFetchDirect(t, h, id, true); err == nil {
		t.Fatal("force 304 accepted dropped source")
	}
}

// TestMaxStaleSecondsOnlyShortensRetention 验证 maxStaleSeconds 只能缩短而不能延长回退上限。
func TestMaxStaleSecondsOnlyShortensRetention(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 20 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{"https://source.example/stale": guardManyNodes("old", 5)}}
	h.cfg.Fetch = fm.fetch
	short := create(t, h, "subscriptions", Spec{Name: "short", Source: "remote", URLs: []string{"https://source.example/stale"}, Refresh: RefreshPolicy{MaxStaleSeconds: 1}})
	if _, err := guardFetchDirect(t, h, short, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(35 * time.Millisecond)
	fm.set("https://source.example/stale", "<html>bad</html>")
	if body, err := guardFetchDirect(t, h, short, false); err != nil || guardCountNodes(body, "old") != 5 {
		t.Fatalf("early fallback failed: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := guardFetchDirect(t, h, short, false); err == nil {
		t.Fatal("maxStaleSeconds did not shorten fallback window")
	}
	h2 := newTestHandler(t, nil)
	h2.cfg.CacheTTL = 20 * time.Millisecond
	h2.cfg.StaleTTL = 100 * time.Millisecond
	fm2 := &guardFetchMap{body: map[string]string{"https://source.example/keep": guardManyNodes("keep", 5)}}
	h2.cfg.Fetch = fm2.fetch
	keep := create(t, h2, "subscriptions", Spec{Name: "keep", Source: "remote", URLs: []string{"https://source.example/keep"}, Refresh: RefreshPolicy{MaxStaleSeconds: 300}})
	if _, err := guardFetchDirect(t, h2, keep, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(35 * time.Millisecond)
	fm2.set("https://source.example/keep", "<html>bad</html>")
	time.Sleep(120 * time.Millisecond)
	if _, err := guardFetchDirect(t, h2, keep, false); err == nil {
		t.Fatal("maxStaleSeconds extended existing stale upper bound")
	}
}

// TestDropGuardRepeatedReadsDoNotExtendExpiry 验证反复读取缓存或回退不会延长最后有效版本的过期时间。
func TestDropGuardRepeatedReadsDoNotExtendExpiry(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 100 * time.Millisecond
	h.cfg.StaleTTL = 100 * time.Millisecond
	fm := &guardFetchMap{body: map[string]string{"https://source.example/repeat": guardManyNodes("old", 5)}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "repeat", Source: "remote", URLs: []string{"https://source.example/repeat"}, Refresh: RefreshPolicy{MaxDropPercent: 50}})
	start := time.Now()
	if _, err := guardFetchDirect(t, h, id, false); err != nil {
		t.Fatal(err)
	}
	fm.set("https://source.example/repeat", "<html>bad</html>")
	for time.Since(start) < 150*time.Millisecond {
		time.Sleep(15 * time.Millisecond)
		if body, err := guardFetchDirect(t, h, id, false); err != nil || guardCountNodes(body, "old") != 5 {
			t.Fatalf("fallback expired before configured retention: %v", err)
		}
	}
	time.Sleep(time.Until(start.Add(260 * time.Millisecond)))
	if _, err := guardFetchDirect(t, h, id, false); err == nil {
		t.Fatal("repeated reads extended guard expiry")
	}
}

// TestDropGuardTimeoutAndForceKeepLastValid 验证上游超时可回退且强刷超时不覆盖最后有效版本。
func TestDropGuardTimeoutAndForceKeepLastValid(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 20 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	var mu sync.Mutex
	body := guardManyNodes("old", 5)
	block := false
	h.cfg.Fetch = func(ctx context.Context, _ string, _ map[string]string, w io.Writer) error {
		mu.Lock()
		b, blk := body, block
		mu.Unlock()
		if blk {
			<-ctx.Done()
			return ctx.Err()
		}
		_, err := io.WriteString(w, b)
		return err
	}
	id := create(t, h, "subscriptions", Spec{Name: "timeout", Source: "remote", URLs: []string{"https://source.example/timeout"}, Refresh: RefreshPolicy{MaxDropPercent: 50}})
	if _, err := guardFetchDirect(t, h, id, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(35 * time.Millisecond)
	mu.Lock()
	block = true
	mu.Unlock()
	rec, _ := h.store.Get("subscriptions", id)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	if err := h.fetch(withSourceGuard(ctx, rec, false), "https://source.example/timeout", nil, &out); err != nil || !strings.Contains(out.String(), "old-4") {
		t.Fatalf("timeout fallback failed: %v %s", err, out.String())
	}
	forceCtx, forceCancel := context.WithTimeout(context.WithValue(context.Background(), refreshSourceKey{}, time.Now()), 30*time.Millisecond)
	defer forceCancel()
	var forced bytes.Buffer
	if err := h.fetch(withSourceGuard(forceCtx, rec, true), "https://source.example/timeout", nil, &forced); err == nil {
		t.Fatal("force timeout unexpectedly succeeded")
	}
	mu.Lock()
	block = false
	body = guardManyNodes("bad", 1)
	mu.Unlock()
	out.Reset()
	if err := h.fetch(withSourceGuard(context.Background(), rec, false), "https://source.example/timeout", nil, &out); err != nil || !strings.Contains(out.String(), "old-4") {
		t.Fatalf("last valid overwritten after timeout: %v %s", err, out.String())
	}
}

// TestDropGuardIsolationAcrossNamespaces 验证共享缓存目录下不同命名空间即使资源 ID 相同也不互相污染。
func TestDropGuardIsolationAcrossNamespaces(t *testing.T) {
	root := t.TempDir()
	cacheDir := filepath.Join(root, "cache")
	c, err := cache.New(cacheDir, 60, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	cfg1 := Config{BackendKey: testKey, DataDir: filepath.Join(root, "main"), CacheDir: cacheDir, Cache: c, Timeout: 3 * time.Second, Concurrency: 2}
	h1, err := New(cfg1)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := cache.New(cacheDir, 60, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	cfg2 := Config{BackendKey: "substore-1234567890abcdefghijklmnopqrstuv", DataDir: filepath.Join(root, "substore"), CacheDir: cacheDir, Cache: c2, Timeout: 3 * time.Second, Concurrency: 2}
	h2, err := New(cfg2)
	if err != nil {
		t.Fatal(err)
	}
	h1.cfg.CacheTTL, h1.cfg.StaleTTL = 20*time.Millisecond, 2*time.Second
	h2.cfg.CacheTTL, h2.cfg.StaleTTL = 20*time.Millisecond, 2*time.Second
	url := "https://source.example/ns"
	body := guardManyNodes("old", 5)
	h1.cfg.Fetch = func(_ context.Context, _ string, _ map[string]string, w io.Writer) error {
		_, e := io.WriteString(w, body)
		return e
	}
	h2.cfg.Fetch = h1.cfg.Fetch
	spec := Spec{Name: "same", Source: "remote", URLs: []string{url}, Refresh: RefreshPolicy{MaxDropPercent: 50}}
	id := "0123456789abcdef0123456789abcdef"
	rec := Record{ID: id, Kind: "subscriptions", Spec: spec, UpdatedAt: time.Now().UTC()}
	if err := h1.store.put(rec); err != nil {
		t.Fatal(err)
	}
	if err := h2.store.put(rec); err != nil {
		t.Fatal(err)
	}
	if _, err := guardFetchDirect(t, h1, id, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(35 * time.Millisecond)
	fail := func(_ context.Context, _ string, _ map[string]string, w io.Writer) error {
		_, e := io.WriteString(w, "<html>bad</html>")
		return e
	}
	h1.cfg.Fetch, h2.cfg.Fetch = fail, fail
	if body, err := guardFetchDirect(t, h1, id, false); err != nil || guardCountNodes(body, "old") != 5 {
		t.Fatalf("main namespace lost its guard: %v", err)
	}
	if _, err := guardFetchDirect(t, h2, id, false); err == nil {
		t.Fatal("substore namespace reused main namespace guard")
	}
}
