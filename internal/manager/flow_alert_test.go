package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNotificationStoreReadFailureDoesNotMarkLoaded 验证配置读取失败后不会被误认为已加载并覆盖损坏文件。
func TestNotificationStoreReadFailureDoesNotMarkLoaded(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "notify", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	corrupt := []byte("{broken-json")
	if err := os.WriteFile(path, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	store := newNotificationStore(path)
	if _, err := store.get(); err == nil {
		t.Fatal("corrupt settings must return error")
	}
	if _, err := store.patch(notificationPatch{}); err == nil {
		t.Fatal("patch on corrupt settings must fail")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, corrupt) {
		t.Fatalf("corrupt settings overwritten: %s", after)
	}
	repaired, err := json.Marshal(notificationSettings{Enabled: true, WebhookURL: "https://hooks.example.com/x", Threshold: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, repaired, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := store.get()
	if err != nil || !got.Enabled || got.Threshold != 2 {
		t.Fatalf("repaired settings not reloaded: %+v err=%v", got, err)
	}
}

// TestNotificationStoreWriteFailureKeepsMemory 验证持久化写入失败时返回错误且不污染内存配置。
func TestNotificationStoreWriteFailureKeepsMemory(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "notify", "settings.json")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	store := newNotificationStore(path)
	webhook := "https://hooks.example.com/x"
	if _, err := store.patch(notificationPatch{WebhookURL: &webhook}); err == nil {
		t.Fatal("directory target must fail persistence")
	}
	if got, err := store.get(); err == nil && got.WebhookURL != "" {
		t.Fatalf("failed persistence mutated memory: %+v", got)
	}
}

// TestFlowAlertThresholdHelpers 验证低流量与到期阈值的边界、缺数据与溢出处理。
func TestFlowAlertThresholdHelpers(t *testing.T) {
	if _, ok := lowTrafficPercent(map[string]int64{"upload": 899, "total": 1000}); ok {
		t.Fatal("剩余 10.1% 不应触发低流量提醒")
	}
	if pct, ok := lowTrafficPercent(map[string]int64{"upload": 90, "download": 0, "total": 100}); !ok || pct != 10 {
		t.Fatalf("10%% remaining must alert: pct=%d ok=%v", pct, ok)
	}
	if _, ok := lowTrafficPercent(map[string]int64{"upload": 89, "download": 0, "total": 100}); ok {
		t.Fatal("11% remaining must not alert")
	}
	if pct, ok := lowTrafficPercent(map[string]int64{"upload": 200, "download": 0, "total": 100}); !ok || pct != 0 {
		t.Fatalf("over-quota must clamp to 0: pct=%d ok=%v", pct, ok)
	}
	if pct, ok := lowTrafficPercent(map[string]int64{"upload": int64(1 << 62), "download": int64(1 << 62), "total": int64(1<<62) + 1}); !ok || pct != 0 {
		t.Fatalf("overflow must clamp to 0: pct=%d ok=%v", pct, ok)
	}
	if _, ok := lowTrafficPercent(map[string]int64{"upload": 1, "download": 1}); ok {
		t.Fatal("missing total must skip")
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	if days, ok := expiringDays(map[string]int64{"expire": now.Add(72 * time.Hour).Unix()}, now); !ok || days != 3 {
		t.Fatalf("3 day expiry must alert: days=%d ok=%v", days, ok)
	}
	if _, ok := expiringDays(map[string]int64{"expire": now.Add(73 * time.Hour).Unix()}, now); ok {
		t.Fatal("73 hour expiry must not alert")
	}
	if days, ok := expiringDays(map[string]int64{"expire": now.Add(-time.Hour).Unix()}, now); !ok || days != 0 {
		t.Fatalf("expired must clamp to 0: days=%d ok=%v", days, ok)
	}
	if _, ok := expiringDays(map[string]int64{"expire": 0}, now); ok {
		t.Fatal("zero expire must skip")
	}
}

// TestFlowAlertSchedulerSuccessAndDedupe 验证刷新成功后经真实调度路径发送两类提醒、文案区分且同日去重。
func TestFlowAlertSchedulerSuccessAndDedupe(t *testing.T) {
	h := newTestHandler(t, nil)
	expire := time.Now().Add(60 * time.Hour).Unix()
	flowHeader := fmt.Sprintf("upload=80; download=15; total=100; expire=%d", expire)
	h.cfg.FetchConditional = func(_ context.Context, _ string, _ map[string]string, w io.Writer) (int, http.Header, error) {
		if _, err := io.WriteString(w, testNodes); err != nil {
			return 0, nil, err
		}
		hd := http.Header{}
		hd.Set("Subscription-Userinfo", flowHeader)
		return http.StatusOK, hd, nil
	}
	tr := &notifyCaptureTransport{}
	h.notifyClient = notifyTestClient(tr)
	botToken := "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if r := deviceStudioJSON(t, h, http.MethodPatch, "/api/v1/notifications", map[string]any{
		"enabled": true, "webhookUrl": "https://hooks.example.com/notify", "threshold": 3,
		"telegramBotToken": botToken, "telegramChatId": "42",
	}); r.Code != http.StatusOK {
		t.Fatalf("enable notifications: %d %s", r.Code, r.Body.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go h.notifyLoop(ctx, done)
	defer func() { cancel(); <-done }()
	id := create(t, h, "subscriptions", Spec{Name: "secret-sub-name", Source: "remote", URLs: []string{"https://example.com/secret-sub"}, Refresh: RefreshPolicy{Enabled: true}})
	h.step(context.Background(), time.Now().UTC())
	h.jobs.Wait()
	reqs := notifyWaitCount(t, tr, 4)
	events := map[string]bool{}
	telegramTexts := map[string]string{}
	for _, req := range reqs {
		if strings.Contains(string(req.Body), "secret-sub-name") || strings.Contains(string(req.Body), "example.com/secret-sub") {
			t.Fatalf("notification leaked name or url: %s", req.Body)
		}
		if req.URL == "https://hooks.example.com/notify" {
			payload := notifyDecodeMap(t, req.Body)
			event, _ := payload["event"].(string)
			events[event] = true
			if payload["resourceId"] != id[:8] {
				t.Fatalf("resourceId mismatch: %+v", payload)
			}
			switch event {
			case notifyEventFlowLow:
				if payload["remainingPercent"] != float64(5) {
					t.Fatalf("flow_low payload mismatch: %+v", payload)
				}
			case notifyEventFlowExpiring:
				if payload["expiresInDays"] != float64(2) {
					t.Fatalf("flow_expiring payload mismatch: %+v", payload)
				}
			default:
				t.Fatalf("unexpected event: %+v", payload)
			}
			continue
		}
		tgBody := notifyDecodeMap(t, req.Body)
		text, _ := tgBody["text"].(string)
		if strings.Contains(text, botToken) {
			t.Fatalf("telegram text leaked token: %s", text)
		}
		telegramTexts[text] = text
	}
	if !events[notifyEventFlowLow] || !events[notifyEventFlowExpiring] {
		t.Fatalf("missing flow events: %+v", events)
	}
	if len(telegramTexts) != 2 {
		t.Fatalf("telegram texts must distinguish events: %+v", telegramTexts)
	}
	var lowText, expText string
	for text := range telegramTexts {
		if strings.Contains(text, notifyEventFlowLow) {
			lowText = text
		}
		if strings.Contains(text, notifyEventFlowExpiring) {
			expText = text
		}
	}
	if !strings.Contains(lowText, "remainingPercent=5") || !strings.Contains(expText, "expiresInDays=2") {
		t.Fatalf("telegram detail missing: low=%q exp=%q", lowText, expText)
	}
	record, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	// 同日重复触发必须去重；失败刷新、缺缓存数据与禁用通知均不发送。
	h.notifyFlowAlerts(record, nil)
	time.Sleep(50 * time.Millisecond)
	if got := len(tr.snapshot()); got != 4 {
		t.Fatalf("same-day duplicate sent: %d", got)
	}
	h.notifyFlowAlerts(record, errors.New("refresh failed"))
	h.notifyFlowAlerts(Record{ID: id, Kind: "subscriptions", Spec: Spec{Name: "x", URLs: []string{"https://uncached.example.com/sub"}}}, nil)
	time.Sleep(50 * time.Millisecond)
	if got := len(tr.snapshot()); got != 4 {
		t.Fatalf("skipped cases sent notifications: %d", got)
	}
}

// TestFlowAlertDisabledAndBounded 验证通知禁用时不入队且去重集合与队列保持有界。
func TestFlowAlertDisabledAndBounded(t *testing.T) {
	h := newTestHandler(t, nil)
	now := time.Unix(1_700_000_000, 0).UTC()
	for i := 0; i < notifyDedupeLimit+50; i++ {
		h.enqueueFlowAlert(fmt.Sprintf("res%04dabcdefgh", i), notifyEventFlowLow, 5, 0, now)
	}
	if len(h.notifyDedupe.seen) > notifyDedupeLimit {
		t.Fatalf("dedupe set exceeded bound: %d", len(h.notifyDedupe.seen))
	}
	if len(h.notifyCh) > notifyQueueSize {
		t.Fatalf("queue exceeded bound: %d", len(h.notifyCh))
	}
	// 未启用通知时即使有缓存数据也不应产生提醒。
	h2 := newTestHandler(t, nil)
	record := Record{ID: "abcdef0123456789abcdef0123456789", Kind: "subscriptions", Spec: Spec{Name: "x", URLs: []string{"https://example.com/sub"}}}
	h2.notifyFlowAlerts(record, nil)
	time.Sleep(20 * time.Millisecond)
	if len(h2.notifyCh) != 0 {
		t.Fatalf("disabled notifications enqueued event: %d", len(h2.notifyCh))
	}
}
