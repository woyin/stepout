package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/cache"
)

// dhHandler 在指定根目录创建管理器，用于验证设备健康存储的持久化与隔离。
func dhHandler(t *testing.T, root string) *Handler {
	t.Helper()
	c, err := cache.New(filepath.Join(root, "cache"), 60, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{
		BackendKey:  testKey,
		DataDir:     filepath.Join(root, "data"),
		CacheDir:    filepath.Join(root, "cache"),
		Cache:       c,
		Timeout:     3 * time.Second,
		Concurrency: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// dhCall 直接调用设备健康处理器并返回原始响应。
func dhCall(t *testing.T, h *Handler, method, path, bearer, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.DeviceHealth(rec, req)
	return rec
}

// dhIssue 通过管理端签发设备并返回 id 与一次性明文令牌。
func dhIssue(t *testing.T, h *Handler, name string) (string, string) {
	t.Helper()
	rec := dhCall(t, h, http.MethodPost, "/api/v1/health-devices", "", `{"name":"`+name+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("issue device: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode issue: %v %s", err, rec.Body.String())
	}
	if out.ID == "" || out.Token == "" {
		t.Fatalf("missing id or token: %s", rec.Body.String())
	}
	return out.ID, out.Token
}

// dhDayView 是测试中使用的按天统计响应结构。
type dhDayView struct {
	Day       string `json:"day"`
	Checks    int    `json:"checks"`
	Successes int    `json:"successes"`
	MedianMs  int    `json:"medianMs"`
}

// dhView 是测试中使用的设备健康列表响应结构。
type dhView struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	LastSeenAt string      `json:"lastSeenAt"`
	Checks     int         `json:"checks"`
	Successes  int         `json:"successes"`
	MedianMs   int         `json:"medianMs"`
	History    []dhDayView `json:"history"`
}

// dhList 读取管理端设备健康列表裸数组。
func dhList(t *testing.T, h *Handler) []dhView {
	t.Helper()
	rec := dhCall(t, h, http.MethodGet, "/api/v1/health-devices", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list devices: %d %s", rec.Code, rec.Body.String())
	}
	var out []dhView
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode list: %v %s", err, rec.Body.String())
	}
	return out
}

// dhForget 清除注册表缓存，模拟进程重启后重新从磁盘载入。
func dhForget(t *testing.T, dir string) {
	t.Helper()
	deviceHealthRegistry.mu.Lock()
	delete(deviceHealthRegistry.items, dir)
	deviceHealthRegistry.mu.Unlock()
}

// TestDeviceHealthLifecyclePersistRestartAndRevoke 验证签发、上报统计、持久化重启与撤销。
func TestDeviceHealthLifecyclePersistRestartAndRevoke(t *testing.T) {
	root := t.TempDir()
	h := dhHandler(t, root)
	id, token := dhIssue(t, h, "laptop")

	list := dhList(t, h)
	if len(list) != 1 || list[0].ID != id || list[0].Name != "laptop" {
		t.Fatalf("unexpected list after issue: %+v", list)
	}
	if list[0].LastSeenAt != "" || list[0].Checks != 0 || len(list[0].History) != deviceHealthMaxDays {
		t.Fatalf("unexpected initial view: %+v", list[0])
	}

	for _, body := range []string{
		`{"ok":true,"latencyMs":120}`,
		`{"ok":false,"latencyMs":300}`,
		`{"ok":true,"latencyMs":60}`,
	} {
		rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("report %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}

	v := dhList(t, h)[0]
	if v.Checks != 3 || v.Successes != 2 || v.MedianMs != 120 {
		t.Fatalf("unexpected totals: %+v", v)
	}
	if _, err := time.Parse(time.RFC3339, v.LastSeenAt); err != nil {
		t.Fatalf("lastSeenAt not RFC3339: %q", v.LastSeenAt)
	}
	today := time.Now().UTC().Format("2006-01-02")
	last := v.History[len(v.History)-1]
	if last.Day != today || last.Checks != 3 || last.Successes != 2 || last.MedianMs != 120 {
		t.Fatalf("unexpected today history: %+v", last)
	}

	dir := filepath.Join(root, "data", deviceHealthDirName)
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("device dir permissions: %v %v", info, err)
	}
	file := filepath.Join(dir, deviceHealthFileName)
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("device file permissions: %v %v", info, err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), token) {
		t.Fatalf("plaintext token must not be persisted")
	}

	dhForget(t, dir)
	h2 := dhHandler(t, root)
	reloaded := dhList(t, h2)
	if len(reloaded) != 1 || reloaded[0].Checks != 3 || reloaded[0].Successes != 2 || reloaded[0].MedianMs != 120 {
		t.Fatalf("state not persisted across restart: %+v", reloaded)
	}

	if rec := dhCall(t, h2, http.MethodDelete, "/api/v1/health-devices/"+id, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if got := dhList(t, h2); len(got) != 0 {
		t.Fatalf("expected empty list after revoke: %+v", got)
	}
	if rec := dhCall(t, h2, http.MethodPost, "/api/v1/health-report", token, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token must fail: %d %s", rec.Code, rec.Body.String())
	}
}

// TestDeviceHealthRateLimitPerDevice 验证每设备限频且不影响其他设备。
func TestDeviceHealthRateLimitPerDevice(t *testing.T) {
	h := dhHandler(t, t.TempDir())
	_, token := dhIssue(t, h, "phone")
	_, other := dhIssue(t, h, "tablet")

	for i := 0; i < deviceHealthReportLimit; i++ {
		rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, `{"ok":true,"latencyMs":10}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("report %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	limited := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, `{"ok":true,"latencyMs":10}`)
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after limit: %d %s", limited.Code, limited.Body.String())
	}
	if limited.Header().Get("Retry-After") == "" {
		t.Fatalf("missing Retry-After header")
	}
	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", other, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusOK {
		t.Fatalf("other device must not be limited: %d %s", rec.Code, rec.Body.String())
	}
}

// TestDeviceHealthSpaceIsolation 验证不同数据目录的设备令牌互相隔离。
func TestDeviceHealthSpaceIsolation(t *testing.T) {
	a := dhHandler(t, t.TempDir())
	b := dhHandler(t, t.TempDir())
	_, tokenA := dhIssue(t, a, "main-device")
	idB, _ := dhIssue(t, b, "sub-device")

	if rec := dhCall(t, a, http.MethodPost, "/api/v1/health-report", tokenA, `{"ok":true,"latencyMs":5}`); rec.Code != http.StatusOK {
		t.Fatalf("report to own space failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := dhCall(t, b, http.MethodPost, "/api/v1/health-report", tokenA, `{"ok":true,"latencyMs":5}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cross-space report must fail: %d %s", rec.Code, rec.Body.String())
	}
	if got := dhList(t, a); len(got) != 1 || got[0].Name != "main-device" {
		t.Fatalf("space A list unexpected: %+v", got)
	}
	if got := dhList(t, b); len(got) != 1 || got[0].ID != idB || got[0].Name != "sub-device" {
		t.Fatalf("space B list unexpected: %+v", got)
	}
	if got := dhList(t, b)[0]; got.Checks != 0 {
		t.Fatalf("space B must not receive space A reports: %+v", got)
	}
}

// TestDeviceHealthRollbackOnPersistFailure 验证上报与撤销在落盘失败时回滚内存状态。
func TestDeviceHealthRollbackOnPersistFailure(t *testing.T) {
	root := t.TempDir()
	h := dhHandler(t, root)
	id, token := dhIssue(t, h, "box")
	dir := filepath.Join(root, "data", deviceHealthDirName)
	store, err := deviceHealthStoreFor(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("report must fail on read-only dir: %d %s", rec.Code, rec.Body.String())
	}
	if got := store.list(time.Now().UTC()); len(got) != 1 || got[0].Checks != 0 || got[0].Successes != 0 {
		t.Fatalf("failed report must roll back counters: %+v", got)
	}
	if rec := dhCall(t, h, http.MethodDelete, "/api/v1/health-devices/"+id, "", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("revoke must fail on read-only dir: %d %s", rec.Code, rec.Body.String())
	}
	if got := store.list(time.Now().UTC()); len(got) != 1 || got[0].ID != id {
		t.Fatalf("failed revoke must restore device: %+v", got)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusOK {
		t.Fatalf("report after recovery: %d %s", rec.Code, rec.Body.String())
	}
}

// TestDeviceHealthRejectsAboveDeviceLimit 验证设备数量上限生效且不写入新记录。
func TestDeviceHealthRejectsAboveDeviceLimit(t *testing.T) {
	root := t.TempDir()
	h := dhHandler(t, root)
	store, err := deviceHealthStoreFor(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.devices = make([]*deviceHealthRecord, deviceHealthMaxDevices)
	store.mu.Unlock()
	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-devices", "", `{"name":"overflow"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("device limit must reject: %d %s", rec.Code, rec.Body.String())
	}
}

// TestDeviceHealthConcurrentReports 验证并发上报与读取的统计一致性和竞态安全。
func TestDeviceHealthConcurrentReports(t *testing.T) {
	h := dhHandler(t, t.TempDir())
	_, token := dhIssue(t, h, "multi")
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, `{"ok":true,"latencyMs":10}`)
		}()
	}
	wg.Wait()
	got := dhList(t, h)
	if len(got) != 1 || got[0].Checks != 10 || got[0].Successes != 10 {
		t.Fatalf("concurrent reports mismatch: %+v", got)
	}
}

// TestDeviceHealthStrictValidation 验证严格正文、鉴权与错误码。
func TestDeviceHealthStrictValidation(t *testing.T) {
	h := dhHandler(t, t.TempDir())
	id, token := dhIssue(t, h, "box")

	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, `{"ok":true,"latencyMs":10,"extra":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, `{"ok":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing latencyMs must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, `{"ok":true,"latencyMs":10}{"ok":true,"latencyMs":10}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("multiple documents must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", "", `{"ok":true,"latencyMs":10}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing bearer must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	if rec := dhCall(t, h, http.MethodGet, "/api/v1/health-report", token, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET report must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	big := `{"ok":true,"latencyMs":10,"pad":"` + strings.Repeat("x", 2048) + `"}`
	if rec := dhCall(t, h, http.MethodPost, "/api/v1/health-report", token, big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body must be rejected: %d %s", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/health-devices", strings.NewReader(`{"name":"box"}`))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	h.DeviceHealth(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("wrong content type must be rejected: %d %s", rec.Code, rec.Body.String())
	}

	if r := dhCall(t, h, http.MethodPost, "/api/v1/health-devices", "", `{"name":"  "}`); r.Code != http.StatusBadRequest {
		t.Fatalf("blank name must be rejected: %d %s", r.Code, r.Body.String())
	}
	if r := dhCall(t, h, http.MethodPost, "/api/v1/health-devices", "", `{"name":"a\u0001b"}`); r.Code != http.StatusBadRequest {
		t.Fatalf("control char name must be rejected: %d %s", r.Code, r.Body.String())
	}
	if r := dhCall(t, h, http.MethodDelete, "/api/v1/health-devices/does-not-exist", "", ""); r.Code != http.StatusNotFound {
		t.Fatalf("unknown revoke must return 404: %d %s", r.Code, r.Body.String())
	}
	if r := dhCall(t, h, http.MethodGet, "/api/v1/health-devices/"+id, "", ""); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unexpected method must return 405: %d %s", r.Code, r.Body.String())
	}
	if r := dhCall(t, h, http.MethodGet, "/api/v1/other", "", ""); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unknown route must return 405: %d %s", r.Code, r.Body.String())
	}
}
