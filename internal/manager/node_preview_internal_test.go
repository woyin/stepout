package manager

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestNodePreviewQueueRejectsEarly 验证节点预览共用重任务额度并在队列饱和时提前拒绝。
func TestNodePreviewQueueRejectsEarly(t *testing.T) {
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
	path := "/api/v1/subscriptions/" + id + "/nodes"
	do := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.Studio(rec, req)
		return rec
	}
	codes := make([]int, 2)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		codes[0] = do().Code
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first preview did not start")
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		codes[1] = do().Code
	}()
	deadline := time.Now().Add(2 * time.Second)
	for h.foregroundWaiters.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if h.foregroundWaiters.Load() < 1 {
		unblock()
		wg.Wait()
		t.Fatalf("second preview did not queue: %d codes=%v", h.foregroundWaiters.Load(), codes)
	}
	full := do()
	if full.Code != http.StatusServiceUnavailable || full.Header().Get("Retry-After") != "2" {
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
		t.Fatal("queued previews did not finish")
	}
	if codes[0] != http.StatusOK || codes[1] != http.StatusOK {
		t.Fatalf("queued preview codes: %v", codes)
	}
}
