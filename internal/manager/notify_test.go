package manager

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type notifyTestRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
}

type notifyCaptureTransport struct {
	mu     sync.Mutex
	reqs   []notifyTestRequest
	status int
	body   string
	err    error
}

func (t *notifyCaptureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	t.mu.Lock()
	t.reqs = append(t.reqs, notifyTestRequest{Method: r.Method, URL: r.URL.String(), Header: r.Header.Clone(), Body: body})
	status, respBody, err := t.status, t.body, t.err
	t.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if status == 0 {
		status = http.StatusOK
	}
	if respBody == "" {
		respBody = "ok"
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(respBody)), Header: make(http.Header), Request: r}, nil
}

func (t *notifyCaptureTransport) snapshot() []notifyTestRequest {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]notifyTestRequest, len(t.reqs))
	copy(out, t.reqs)
	return out
}

func notifyWaitCount(t *testing.T, tr *notifyCaptureTransport, want int) []notifyTestRequest {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		reqs := tr.snapshot()
		if len(reqs) >= want {
			return reqs
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d notification requests, got %d", want, len(reqs))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func notifyTestClient(tr http.RoundTripper) *http.Client {
	return &http.Client{Timeout: time.Second, Transport: tr, CheckRedirect: defaultNotifyClient.CheckRedirect}
}

func notifyDecodeMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode notification payload: %v body=%s", err, raw)
	}
	return m
}

// TestNotificationsAPIValidationAndPersistence 验证默认值、局部更新、清除、校验、持久化与脱敏响应。
func TestNotificationsAPIValidationAndPersistence(t *testing.T) {
	root := t.TempDir()
	h := deviceTestHandler(t, root, testKey)
	get := func(handler *Handler) map[string]any {
		r := deviceStudioJSON(t, handler, http.MethodGet, "/api/v1/notifications", nil)
		if r.Code != http.StatusOK {
			t.Fatalf("GET notifications: %d %s", r.Code, r.Body.String())
		}
		m := notifyDecodeMap(t, r.Body.Bytes())
		if len(m) != 4 {
			t.Fatalf("summary must have exactly 4 fields: %+v", m)
		}
		return m
	}
	m := get(h)
	if m["enabled"] != false || m["threshold"] != float64(3) || m["webhookConfigured"] != false || m["telegramConfigured"] != false {
		t.Fatalf("default notifications mismatch: %+v", m)
	}
	webhook := "https://hooks.example.com/services/secret-path"
	r := deviceStudioJSON(t, h, http.MethodPatch, "/api/v1/notifications", map[string]any{"webhookUrl": webhook, "threshold": 2})
	if r.Code != http.StatusOK {
		t.Fatalf("PATCH webhook: %d %s", r.Code, r.Body.String())
	}
	if strings.Contains(r.Body.String(), "secret-path") || strings.Contains(r.Body.String(), "hooks.example.com") {
		t.Fatalf("PATCH response leaked webhook: %s", r.Body.String())
	}
	m = notifyDecodeMap(t, r.Body.Bytes())
	if m["webhookConfigured"] != true || m["enabled"] != false || m["threshold"] != float64(2) {
		t.Fatalf("PATCH webhook summary mismatch: %+v", m)
	}
	// 启用但无渠道必须拒绝，且不改变已保存配置。
	if r = deviceStudioJSON(t, h, http.MethodPatch, "/api/v1/notifications", map[string]any{"enabled": true, "webhookUrl": ""}); r.Code != http.StatusBadRequest {
		t.Fatalf("enabled without channel must be rejected: %d %s", r.Code, r.Body.String())
	}
	if m = get(h); m["webhookConfigured"] != true || m["enabled"] != false {
		t.Fatalf("rejected patch mutated state: %+v", m)
	}
	// 非法地址与阈值必须拒绝。
	for _, bad := range []map[string]any{
		{"webhookUrl": "http://insecure.example.com/hook"},
		{"webhookUrl": "https://user:pass@hooks.example.com/hook"},
		{"telegramBotToken": "not-a-token"},
		{"telegramChatId": "bad chat"},
		{"threshold": 0},
		{"threshold": 7},
		{"unknown": true},
	} {
		if r = deviceStudioJSON(t, h, http.MethodPatch, "/api/v1/notifications", bad); r.Code != http.StatusBadRequest {
			t.Fatalf("invalid patch %+v accepted: %d %s", bad, r.Code, r.Body.String())
		}
	}
	// Telegram 需要 token 与 chat 同时存在。
	token := "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if r = deviceStudioJSON(t, h, http.MethodPatch, "/api/v1/notifications", map[string]any{"telegramBotToken": token, "telegramChatId": "42", "enabled": true}); r.Code != http.StatusOK {
		t.Fatalf("PATCH telegram: %d %s", r.Code, r.Body.String())
	}
	m = get(h)
	if m["enabled"] != true || m["telegramConfigured"] != true || m["webhookConfigured"] != true {
		t.Fatalf("enabled telegram summary mismatch: %+v", m)
	}
	// 仅清除 Telegram，保留 webhook 与启用状态。
	if r = deviceStudioJSON(t, h, http.MethodPatch, "/api/v1/notifications", map[string]any{"telegramBotToken": "", "telegramChatId": ""}); r.Code != http.StatusOK {
		t.Fatalf("clear telegram: %d %s", r.Code, r.Body.String())
	}
	// 重启后配置持久化且文件权限为 0600。
	path := filepath.Join(root, "manager", "notify", "settings.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("notification file missing: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("notification file mode=%o", info.Mode().Perm())
	}
	restarted := deviceTestHandler(t, root, testKey)
	m = get(restarted)
	if m["enabled"] != true || m["webhookConfigured"] != true || m["telegramConfigured"] != false || m["threshold"] != float64(2) {
		t.Fatalf("persisted summary mismatch: %+v", m)
	}
	raw := deviceStudioJSON(t, restarted, http.MethodGet, "/api/v1/notifications", nil).Body.String()
	if strings.Contains(raw, "secret-path") || strings.Contains(raw, token) {
		t.Fatalf("GET response leaked secret: %s", raw)
	}
	// 兼容存储快照不包含通知密钥。
	storage := request(t, restarted, http.MethodGet, "/"+testKey+"/api/storage", nil)
	if storage.Code != http.StatusOK {
		t.Fatalf("storage: %d %s", storage.Code, storage.Body.String())
	}
	if strings.Contains(storage.Body.String(), "secret-path") || strings.Contains(storage.Body.String(), token) {
		t.Fatalf("storage snapshot leaked notification secret: %s", storage.Body.String())
	}
	// 仅同源工作台可用，且只允许 GET/PATCH。
	if r = deviceStudioJSON(t, restarted, http.MethodPost, "/api/v1/notifications", map[string]any{}); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST notifications must be 405: %d", r.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	restarted.Studio(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin notifications must be 403: %d %s", rec.Code, rec.Body.String())
	}
	legacy := request(t, restarted, http.MethodGet, "/manage/"+testKey+"/api/notifications", nil)
	if legacy.Code != http.StatusNotFound {
		t.Fatalf("legacy notifications route must be 404: %d", legacy.Code)
	}
}

// TestNotificationsDeliveryPayloadDedupeAndRecovery 验证 webhook 与 Telegram 载荷、去重与恢复事件。
func TestNotificationsDeliveryPayloadDedupeAndRecovery(t *testing.T) {
	h := newTestHandler(t, nil)
	tr := &notifyCaptureTransport{}
	h.notifyClient = notifyTestClient(tr)
	webhook := "https://hooks.example.com/notify"
	botToken := "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	patch := map[string]any{
		"enabled": true, "webhookUrl": webhook, "threshold": 2,
		"telegramBotToken": botToken, "telegramChatId": "42",
	}
	if r := deviceStudioJSON(t, h, http.MethodPatch, "/api/v1/notifications", patch); r.Code != http.StatusOK {
		t.Fatalf("enable notifications: %d %s", r.Code, r.Body.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go h.notifyLoop(ctx, done)
	defer func() { cancel(); <-done }()
	record := Record{ID: "abcdef0123456789abcdef0123456789", Kind: "subscriptions", Spec: Spec{Name: "secret-sub-name"}}
	h.notifyRefreshOutcome(record, 1, 2)
	reqs := notifyWaitCount(t, tr, 2)
	if len(reqs) != 2 {
		t.Fatalf("expected webhook+telegram, got %d", len(reqs))
	}
	var hookReq, tgReq *notifyTestRequest
	for i := range reqs {
		if reqs[i].URL == webhook {
			hookReq = &reqs[i]
		} else if strings.HasPrefix(reqs[i].URL, "https://api.telegram.org/bot") {
			tgReq = &reqs[i]
		}
	}
	if hookReq == nil || tgReq == nil {
		t.Fatalf("missing channel request: %+v", reqs)
	}
	if hookReq.Method != http.MethodPost || hookReq.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("webhook request invalid: %+v", hookReq)
	}
	payload := notifyDecodeMap(t, hookReq.Body)
	if len(payload) != 4 || payload["event"] != notifyEventFailed || payload["resourceId"] != "abcdef01" || payload["failures"] != float64(2) {
		t.Fatalf("webhook payload mismatch: %+v", payload)
	}
	if _, err := time.Parse(time.RFC3339, payload["time"].(string)); err != nil {
		t.Fatalf("webhook time invalid: %+v", payload)
	}
	if strings.Contains(string(hookReq.Body), "secret-sub-name") || strings.Contains(string(hookReq.Body), webhook) || strings.Contains(string(hookReq.Body), botToken) {
		t.Fatalf("webhook payload leaked sensitive data: %s", hookReq.Body)
	}
	if tgReq.URL != "https://api.telegram.org/bot"+botToken+"/sendMessage" {
		t.Fatalf("telegram endpoint mismatch: %s", tgReq.URL)
	}
	tgBody := notifyDecodeMap(t, tgReq.Body)
	text, _ := tgBody["text"].(string)
	if tgBody["chat_id"] != "42" || !strings.Contains(text, notifyEventFailed) || !strings.Contains(text, "abcdef01") || strings.Contains(text, botToken) {
		t.Fatalf("telegram body mismatch: %+v", tgBody)
	}
	// 同一失败事件不得重复发送。
	h.notifyRefreshOutcome(record, 1, 2)
	time.Sleep(50 * time.Millisecond)
	if got := len(tr.snapshot()); got != 2 {
		t.Fatalf("duplicate event sent: %d requests", got)
	}
	// 恢复事件发送一次。
	h.notifyRefreshOutcome(record, 2, 0)
	reqs = notifyWaitCount(t, tr, 4)
	if len(reqs) != 4 {
		t.Fatalf("recovery expected 4 requests, got %d", len(reqs))
	}
	for _, req := range reqs[2:] {
		if req.URL != webhook {
			continue
		}
		recovery := notifyDecodeMap(t, req.Body)
		if recovery["event"] != notifyEventRecovered || recovery["failures"] != float64(0) {
			t.Fatalf("recovery payload mismatch: %+v", recovery)
		}
	}
	h.notifyRefreshOutcome(record, 0, 0)
	time.Sleep(50 * time.Millisecond)
	if got := len(tr.snapshot()); got != 4 {
		t.Fatalf("duplicate recovery sent: %d requests", got)
	}
}

// TestNotificationsSchedulerFailureAndRecovery 验证定时刷新失败与恢复经真实调度路径触发提醒。
func TestNotificationsSchedulerFailureAndRecovery(t *testing.T) {
	h := newTestHandler(t, func(context.Context, string, map[string]string, io.Writer) error {
		return errors.New("upstream failed")
	})
	tr := &notifyCaptureTransport{}
	h.notifyClient = notifyTestClient(tr)
	if r := deviceStudioJSON(t, h, http.MethodPatch, "/api/v1/notifications", map[string]any{
		"enabled": true, "webhookUrl": "https://hooks.example.com/notify", "threshold": 1,
	}); r.Code != http.StatusOK {
		t.Fatalf("enable notifications: %d %s", r.Code, r.Body.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go h.notifyLoop(ctx, done)
	defer func() { cancel(); <-done }()
	id := create(t, h, "subscriptions", Spec{Name: "auto", Source: "remote", URLs: []string{"https://example.com/sub"}, Refresh: RefreshPolicy{Enabled: true}})
	now := time.Now().UTC()
	h.step(context.Background(), now)
	h.jobs.Wait()
	reqs := notifyWaitCount(t, tr, 1)
	payload := notifyDecodeMap(t, reqs[0].Body)
	if payload["event"] != notifyEventFailed || payload["resourceId"] != id[:8] || payload["failures"] != float64(1) {
		t.Fatalf("scheduled failure payload mismatch: %+v", payload)
	}
	h.cfg.Fetch = func(ctx context.Context, u string, headers map[string]string, w io.Writer) error {
		_, err := io.WriteString(w, testNodes)
		return err
	}
	record, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	status := h.runtime.get(record)
	if status.Failures != 1 {
		t.Fatalf("expected failure status: %+v", status)
	}
	h.step(context.Background(), status.NextRun.Add(time.Second))
	h.jobs.Wait()
	reqs = notifyWaitCount(t, tr, 2)
	payload = notifyDecodeMap(t, reqs[1].Body)
	if payload["event"] != notifyEventRecovered || payload["failures"] != float64(0) {
		t.Fatalf("scheduled recovery payload mismatch: %+v", payload)
	}
}

// TestNotificationsBoundedQueueNoRetryAndClient 验证队列有界非阻塞、网络失败不重试以及默认客户端安全配置。
func TestNotificationsBoundedQueueNoRetryAndClient(t *testing.T) {
	h := newTestHandler(t, nil)
	for i := 0; i < notifyQueueSize+20; i++ {
		h.enqueueNotification(notifyEventFailed, "abcdef0123456789abcdef0123456789", i)
	}
	if len(h.notifyCh) > notifyQueueSize {
		t.Fatalf("queue exceeded bound: %d", len(h.notifyCh))
	}
	tr := &notifyCaptureTransport{err: errors.New("network down")}
	h2 := newTestHandler(t, nil)
	h2.notifyClient = notifyTestClient(tr)
	if r := deviceStudioJSON(t, h2, http.MethodPatch, "/api/v1/notifications", map[string]any{
		"enabled": true, "webhookUrl": "https://hooks.example.com/notify", "threshold": 1,
	}); r.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", r.Code, r.Body.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go h2.notifyLoop(ctx, done)
	h2.notifyRefreshOutcome(Record{ID: "abcdef0123456789abcdef0123456789", Kind: "subscriptions"}, 0, 1)
	reqs := notifyWaitCount(t, tr, 1)
	time.Sleep(50 * time.Millisecond)
	if got := len(tr.snapshot()); got != 1 || reqs[0].URL != "https://hooks.example.com/notify" {
		t.Fatalf("network failure must not retry: %d", got)
	}
	cancel()
	<-done
	if defaultNotifyClient.Timeout != notifyTimeout {
		t.Fatalf("default timeout=%s", defaultNotifyClient.Timeout)
	}
	if err := defaultNotifyClient.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Fatalf("redirect policy=%v", err)
	}
	transport, ok := defaultNotifyClient.Transport.(*http.Transport)
	if !ok || transport.DialContext == nil || defaultNotifyClient.Transport == http.DefaultTransport {
		t.Fatalf("default transport must enforce SSRF dialer: %#v", defaultNotifyClient.Transport)
	}
	// 3xx 响应不跟随且只尝试一次。
	redirectTr := &notifyCaptureTransport{status: http.StatusFound}
	if err := postNotificationJSON(context.Background(), notifyTestClient(redirectTr), "https://hooks.example.com/notify", []byte("{}")); err == nil {
		t.Fatal("redirect status must be treated as failure")
	}
	if got := len(redirectTr.snapshot()); got != 1 {
		t.Fatalf("redirect followed or retried: %d", got)
	}
	// 响应体读取受上限约束。
	reader := &notifyCountingReader{}
	limitClient := &http.Client{Timeout: time.Second, Transport: notifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(reader), Header: make(http.Header), Request: r}, nil
	})}
	if err := postNotificationJSON(context.Background(), limitClient, "https://hooks.example.com/notify", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if reader.n > notifyMaxResponseBytes {
		t.Fatalf("response body not limited: %d", reader.n)
	}
}

type notifyRoundTripFunc func(*http.Request) (*http.Response, error)

func (f notifyRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type notifyCountingReader struct{ n int }

func (r *notifyCountingReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	r.n += len(p)
	return len(p), nil
}

// TestNotificationsStartStopLifecycle 验证通知工作协程随处理器启停且不阻塞关闭。
func TestNotificationsStartStopLifecycle(t *testing.T) {
	h := newTestHandler(t, nil)
	h.Start()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := h.Stop(ctx); err != nil {
		t.Fatalf("stop with notifications: %v", err)
	}
	if err := h.Stop(ctx); err != nil {
		t.Fatalf("second stop must be idempotent: %v", err)
	}
}
