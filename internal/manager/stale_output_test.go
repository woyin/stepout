package manager

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/types"
)

// TestStaleOutputHonorsMaxStaleSeconds 验证真实导出成品回退不会超过 maxStaleSeconds。
func TestStaleOutputHonorsMaxStaleSeconds(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 20 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{"https://source.example/stale-out": guardNodes("old")}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "stale-out", Source: "remote", URLs: []string{"https://source.example/stale-out"}, Refresh: RefreshPolicy{MaxStaleSeconds: 1}})
	start := time.Now()
	if body := guardExport(t, h, id, false); !bytes.Contains(body.Bytes(), []byte("old")) {
		t.Fatalf("initial export missing old node: %s", body.String())
	}
	time.Sleep(35 * time.Millisecond)
	h.cfg.Fetch = func(context.Context, string, map[string]string, io.Writer) error {
		return errors.New("upstream failed")
	}
	if r := request(t, h, "GET", "/manage/"+testKey+"/api/subscriptions/"+id+"/export?target=clash", nil); r.Code != 200 || r.Header().Get("X-ScriptHub-Cache") != "STALE" {
		t.Fatalf("expected bounded stale output: %d %s", r.Code, r.Body.String())
	}
	time.Sleep(time.Until(start.Add(1150 * time.Millisecond)))
	if code := guardStatus(t, h, id, false); code == 200 {
		t.Fatal("output stale retention exceeded maxStaleSeconds")
	}
}

// TestFallbackSourceDoesNotRefreshOutputExpiry 验证回退旧源再生成成品不会重置有效期。
func TestFallbackSourceDoesNotRefreshOutputExpiry(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 20 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	fm := &guardFetchMap{body: map[string]string{"https://source.example/fallback-out": guardNodes("old")}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "fallback-out", Source: "remote", URLs: []string{"https://source.example/fallback-out"}, Refresh: RefreshPolicy{MaxStaleSeconds: 1}})
	start := time.Now()
	if body := guardExport(t, h, id, false); !bytes.Contains(body.Bytes(), []byte("old")) {
		t.Fatalf("initial export missing old node: %s", body.String())
	}
	time.Sleep(35 * time.Millisecond)
	fm.set("https://source.example/fallback-out", "<html>bad gateway</html>")
	if body := guardExport(t, h, id, false); !bytes.Contains(body.Bytes(), []byte("old")) {
		t.Fatalf("fallback source export failed: %s", body.String())
	}
	rec, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	if rd, ok := h.cfg.Cache.Get(outputKey(rec, "clash")); ok {
		closeBody(rd)
		t.Fatal("fallback source regenerated fresh output cache")
	}
	time.Sleep(time.Until(start.Add(1150 * time.Millisecond)))
	if code := guardStatus(t, h, id, false); code == 200 {
		t.Fatal("fallback regeneration extended output expiry")
	}
}

// TestMultiSourceOutputUsesEarliestValidation 验证多源回退时成品按最早验证时间限制新鲜期。
func TestMultiSourceOutputUsesEarliestValidation(t *testing.T) {
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 40 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	urlA := "https://source.example/multi-a"
	urlB := "https://source.example/multi-b"
	fm := &guardFetchMap{body: map[string]string{urlA: guardNodes("alpha"), urlB: guardNodes("beta")}}
	h.cfg.Fetch = fm.fetch
	id := create(t, h, "subscriptions", Spec{Name: "multi-out", Source: "remote", URLs: []string{urlA, urlB}, Refresh: RefreshPolicy{MaxStaleSeconds: 1}})
	if body := guardExport(t, h, id, false); !bytes.Contains(body.Bytes(), []byte("alpha")) || !bytes.Contains(body.Bytes(), []byte("beta")) {
		t.Fatalf("initial multi export failed: %s", body.String())
	}
	time.Sleep(60 * time.Millisecond)
	fm.set(urlA, guardNodes("alpha2"))
	fm.set(urlB, "<html>bad gateway</html>")
	body := guardExport(t, h, id, false).String()
	if !strings.Contains(body, "alpha2") || !strings.Contains(body, "beta") || strings.Contains(body, "bad gateway") {
		t.Fatalf("multi-source fallback mismatch: %s", body)
	}
	rec, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	if rd, ok := h.cfg.Cache.Get(outputKey(rec, "clash")); ok {
		closeBody(rd)
		t.Fatal("multi-source fallback output was cached fresh")
	}
	r := request(t, h, "GET", "/manage/"+testKey+"/api/subscriptions/"+id+"/export?target=clash", nil)
	if r.Code != 200 || r.Header().Get("X-ScriptHub-Cache") == "HIT" {
		t.Fatalf("multi-source second export reused fresh output: %d %s", r.Code, r.Body.String())
	}
}

// TestForceDoesNotShareUnforcedSourceFlight 验证强刷请求不会复用未强刷源请求的旧结果。
func TestForceDoesNotShareUnforcedSourceFlight(t *testing.T) {
	h := newTestHandler(t, nil)
	url := "https://source.example/force-flight"
	var calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	h.cfg.Fetch = func(_ context.Context, _ string, _ map[string]string, w io.Writer) error {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			_, err := io.WriteString(w, guardNodes("old"))
			return err
		}
		_, err := io.WriteString(w, guardNodes("new"))
		return err
	}
	var first bytes.Buffer
	done1 := make(chan error, 1)
	go func() { done1 <- h.fetch(context.Background(), url, nil, &first) }()
	<-entered
	forceCtx := context.WithValue(context.Background(), refreshSourceKey{}, time.Now().Add(time.Minute))
	var second bytes.Buffer
	done2 := make(chan error, 1)
	go func() { done2 <- h.fetch(forceCtx, url, nil, &second) }()
	time.Sleep(20 * time.Millisecond)
	close(release)
	if err := <-done1; err != nil {
		t.Fatal(err)
	}
	if err := <-done2; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || !strings.Contains(second.String(), "new") {
		t.Fatalf("force reused unforced flight: calls=%d body=%s", calls.Load(), second.String())
	}
}

// TestMissingValidationTimeIsConservative 验证缺失源验证时间时不会延长缓存或回退寿命。
func TestMissingValidationTimeIsConservative(t *testing.T) {
	cfg := Config{CacheTTL: time.Hour, StaleTTL: time.Hour}
	fresh, stale := guardLifetimesFor(cfg, types.ResponseData{Headers: map[string]string{}}, 0)
	if fresh != 0 || stale != 0 {
		t.Fatalf("missing validation time extended lifetimes: %v %v", fresh, stale)
	}
	h := newTestHandler(t, nil)
	h.cfg.CacheTTL = 50 * time.Millisecond
	h.cfg.StaleTTL = 2 * time.Second
	url := "https://source.example/missing-validated"
	if err := h.cfg.Cache.SetLifetime(sourceKey(url, nil), types.ResponseData{Status: 200, Body: guardNodes("cached"), Headers: map[string]string{}}, time.Hour, time.Hour); err != nil {
		t.Fatal(err)
	}
	h.cfg.Fetch = func(context.Context, string, map[string]string, io.Writer) error {
		return errors.New("fail")
	}
	id := create(t, h, "subscriptions", Spec{Name: "missing", Source: "remote", URLs: []string{url}})
	if code := guardStatus(t, h, id, false); code == 200 {
		t.Fatal("missing validation time cache was served as fresh")
	}
}
