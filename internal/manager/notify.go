package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/script-hub-org/script-hub/internal/ssrf"
)

// 通知相关限额与默认值，全部保持小型有界以避免在 256 MB 容器内额外占用内存。
const (
	notifyDefaultThreshold  = 3
	notifyMaxThreshold      = 6
	notifyQueueSize         = 8
	notifyTimeout           = 5 * time.Second
	notifyMaxResponseBytes  = 4096
	notifyMaxFileBytes      = 64 << 10
	notifyWebhookMaxBytes   = 2048
	notifyChatIDMaxBytes    = 128
	notifyDedupeLimit       = 256
	notifyShortIDLen        = 8
	notifyEventFailed       = "refresh_failed"
	notifyEventRecovered    = "refresh_recovered"
	notifyEventFlowLow      = "flow_low"
	notifyEventFlowExpiring = "flow_expiring"
)

var (
	notifyTelegramTokenPattern = regexp.MustCompile("^[0-9]{1,20}:[A-Za-z0-9_-]{10,200}$")
	notifyTelegramChatPattern  = regexp.MustCompile("^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,64})$")
	notifySafeIDPattern        = regexp.MustCompile("^[A-Za-z0-9_-]+$")
)

// notificationSettings 保存单个空间的持久化通知配置，包含敏感凭据。
type notificationSettings struct {
	Enabled          bool   `json:"enabled"`
	WebhookURL       string `json:"webhookUrl,omitempty"`
	TelegramBotToken string `json:"telegramBotToken,omitempty"`
	TelegramChatID   string `json:"telegramChatId,omitempty"`
	Threshold        int    `json:"threshold"`
}

// notificationSummary 是接口返回的脱敏摘要，不包含任何密钥或地址。
type notificationSummary struct {
	Enabled            bool `json:"enabled"`
	WebhookConfigured  bool `json:"webhookConfigured"`
	TelegramConfigured bool `json:"telegramConfigured"`
	Threshold          int  `json:"threshold"`
}

// notificationPatch 表示局部更新请求，字段缺省时保留原值，空串表示清除。
type notificationPatch struct {
	Enabled          *bool   `json:"enabled"`
	WebhookURL       *string `json:"webhookUrl"`
	TelegramBotToken *string `json:"telegramBotToken"`
	TelegramChatID   *string `json:"telegramChatId"`
	Threshold        *int    `json:"threshold"`
}

// notifyEvent 是发送到外部渠道的最小事件载荷，仅包含事件、资源短标识、次数与时间。
type notifyEvent struct {
	Event            string `json:"event"`
	ResourceID       string `json:"resourceId"`
	Failures         int    `json:"failures"`
	Time             string `json:"time"`
	RemainingPercent *int   `json:"remainingPercent,omitempty"`
	ExpiresInDays    *int   `json:"expiresInDays,omitempty"`
}

// notificationStore 按空间管理通知配置文件的惰性加载与原子写入。
type notificationStore struct {
	mu       sync.Mutex
	path     string
	loaded   bool
	settings notificationSettings
}

// notifyDeduper 以有界集合记录已入队事件，避免同一事件重复发送。
type notifyDeduper struct {
	mu    sync.Mutex
	seen  map[string]struct{}
	order []string
}

// newNotificationStore 创建指向指定配置文件的惰性通知存储，默认禁用并采用默认阈值。
func newNotificationStore(path string) *notificationStore {
	return &notificationStore{path: path, settings: notificationSettings{Threshold: notifyDefaultThreshold}}
}

// defaultNotifyClient 是强制启用 SSRF 拨号校验、禁止重定向并带严格超时的默认通知客户端。
var defaultNotifyClient = &http.Client{
	Timeout: notifyTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
	Transport: ssrf.NewTransport(),
}

// loadLocked 在持锁状态下读取配置文件，仅在读取成功后标记已加载，避免读取失败被误认为成功。
func (s *notificationStore) loadLocked() error {
	if s.loaded {
		return nil
	}
	loaded, err := readNotificationSettings(s.path)
	if err != nil {
		return err
	}
	s.settings = loaded
	s.loaded = true
	return nil
}

// readNotificationSettings 读取并校验通知配置文件，缺失时返回默认值，读取或解析失败返回错误。
func readNotificationSettings(path string) (notificationSettings, error) {
	def := notificationSettings{Threshold: notifyDefaultThreshold}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return def, nil
		}
		return notificationSettings{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, notifyMaxFileBytes+1))
	if err != nil {
		return notificationSettings{}, err
	}
	if len(data) > notifyMaxFileBytes {
		return notificationSettings{}, errors.New("notification settings exceed limit")
	}
	var loaded notificationSettings
	if err = json.Unmarshal(data, &loaded); err != nil {
		return notificationSettings{}, err
	}
	if loaded.Threshold < 1 || loaded.Threshold > notifyMaxThreshold {
		loaded.Threshold = notifyDefaultThreshold
	}
	return loaded, nil
}

// get 返回当前通知配置副本，加载失败时返回错误而不泄露内容。
func (s *notificationStore) get() (notificationSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return notificationSettings{}, err
	}
	return s.settings, nil
}

// patch 应用局部更新、校验后原子写入配置文件并返回最新配置。
func (s *notificationStore) patch(p notificationPatch) (notificationSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return notificationSettings{}, err
	}
	next, err := applyNotificationPatch(s.settings, p)
	if err != nil {
		return notificationSettings{}, err
	}
	if err = writeNotificationSettings(s.path, next); err != nil {
		return notificationSettings{}, err
	}
	s.settings = next
	return next, nil
}

// applyNotificationPatch 按缺省保留、空串清除的规则合并局部更新并执行校验。
func applyNotificationPatch(cur notificationSettings, p notificationPatch) (notificationSettings, error) {
	if p.Enabled != nil {
		cur.Enabled = *p.Enabled
	}
	if p.WebhookURL != nil {
		cur.WebhookURL = strings.TrimSpace(*p.WebhookURL)
	}
	if p.TelegramBotToken != nil {
		cur.TelegramBotToken = strings.TrimSpace(*p.TelegramBotToken)
	}
	if p.TelegramChatID != nil {
		cur.TelegramChatID = strings.TrimSpace(*p.TelegramChatID)
	}
	if p.Threshold != nil {
		cur.Threshold = *p.Threshold
	}
	if err := validateNotificationSettings(cur); err != nil {
		return notificationSettings{}, err
	}
	return cur, nil
}

// validateNotificationSettings 校验阈值、渠道格式以及启用时必须具备渠道的约束。
func validateNotificationSettings(s notificationSettings) error {
	if s.Threshold < 1 || s.Threshold > notifyMaxThreshold {
		return fmt.Errorf("%w: threshold must be between 1 and 6", ErrInvalid)
	}
	if err := validateNotificationChannels(s); err != nil {
		return err
	}
	if s.Enabled && !hasNotificationChannel(s) {
		return fmt.Errorf("%w: enabled notifications require a configured channel", ErrInvalid)
	}
	return nil
}

// validateNotificationChannels 校验已填写渠道的地址与凭据格式，空值表示未配置。
func validateNotificationChannels(s notificationSettings) error {
	if s.WebhookURL != "" && !validWebhookURL(s.WebhookURL) {
		return fmt.Errorf("%w: webhookUrl must be a valid https URL", ErrInvalid)
	}
	if s.TelegramBotToken != "" && !validTelegramToken(s.TelegramBotToken) {
		return fmt.Errorf("%w: telegramBotToken is invalid", ErrInvalid)
	}
	if s.TelegramChatID != "" && !validTelegramChatID(s.TelegramChatID) {
		return fmt.Errorf("%w: telegramChatId is invalid", ErrInvalid)
	}
	return nil
}

// validWebhookURL 仅接受长度受限、无凭据且 host 非空的 https 地址。
func validWebhookURL(raw string) bool {
	if len(raw) > notifyWebhookMaxBytes {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Host != "" && u.User == nil
}

// validTelegramToken 校验 Telegram Bot token 的长度与固定格式，避免路径注入。
func validTelegramToken(token string) bool {
	return len(token) <= 256 && notifyTelegramTokenPattern.MatchString(token)
}

// validTelegramChatID 校验 Telegram 会话标识的长度与固定格式。
func validTelegramChatID(id string) bool {
	return len(id) <= notifyChatIDMaxBytes && notifyTelegramChatPattern.MatchString(id)
}

// hasTelegram 判断是否同时具备 Telegram Bot token 与会话标识。
func hasTelegram(s notificationSettings) bool {
	return s.TelegramBotToken != "" && s.TelegramChatID != ""
}

// hasNotificationChannel 判断是否至少配置了一个可用通知渠道。
func hasNotificationChannel(s notificationSettings) bool {
	if s.WebhookURL != "" {
		return true
	}
	return hasTelegram(s)
}

// summarizeNotifications 生成不包含任何凭据或地址的脱敏配置摘要。
func summarizeNotifications(s notificationSettings) notificationSummary {
	return notificationSummary{
		Enabled:            s.Enabled,
		WebhookConfigured:  s.WebhookURL != "",
		TelegramConfigured: hasTelegram(s),
		Threshold:          s.Threshold,
	}
}

// writeNotificationSettings 以 0600 权限原子写入通知配置文件，避免密钥泄露或半写状态。
func writeNotificationSettings(path string, s notificationSettings) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".notify-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	return finalizeNotificationFile(tmp, path, data)
}

// finalizeNotificationFile 完成临时文件的权限设置、同步与原子替换。
func finalizeNotificationFile(tmp *os.File, path string, data []byte) error {
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

// claim 判断事件是否首次出现并记录，超过上限时淘汰最早记录。
func (d *notifyDeduper) claim(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen == nil {
		d.seen = map[string]struct{}{}
	}
	if _, ok := d.seen[key]; ok {
		return false
	}
	if len(d.order) >= notifyDedupeLimit {
		oldest := d.order[0]
		d.order = d.order[1:]
		delete(d.seen, oldest)
	}
	d.seen[key] = struct{}{}
	d.order = append(d.order, key)
	return true
}

// notificationClient 返回当前处理器使用的通知 HTTP 客户端，测试可注入替代实现。
func (h *Handler) notificationClient() *http.Client {
	if h.notifyClient != nil {
		return h.notifyClient
	}
	return defaultNotifyClient
}

// notificationsAPI 仅允许同源工作台调用 GET 与 PATCH 管理当前空间通知配置。
func (h *Handler) notificationsAPI(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.notificationsGet(w, r)
	case http.MethodPatch:
		h.notificationsPatch(w, r)
	default:
		h.method(w)
	}
}

// notificationsGet 返回当前空间的脱敏通知配置摘要。
func (h *Handler) notificationsGet(w http.ResponseWriter, r *http.Request) {
	settings, err := h.notifications.get()
	if err != nil {
		h.error(w, http.StatusInternalServerError, "notification settings unavailable")
		return
	}
	h.json(w, http.StatusOK, summarizeNotifications(settings))
}

// notificationsPatch 解析局部更新请求、持久化并返回脱敏摘要。
func (h *Handler) notificationsPatch(w http.ResponseWriter, r *http.Request) {
	var patch notificationPatch
	if !h.decode(w, r, &patch) {
		return
	}
	settings, err := h.notifications.patch(patch)
	if errors.Is(err, ErrInvalid) {
		h.error(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		h.error(w, http.StatusInternalServerError, "notification settings persistence failed")
		return
	}
	h.json(w, http.StatusOK, summarizeNotifications(settings))
}

// notifyRefreshOutcome 在失败次数跨过阈值或恢复到零时各触发一次提醒，其余变化忽略。
func (h *Handler) notifyRefreshOutcome(r Record, before, after int) {
	settings, err := h.notifications.get()
	if err != nil || !settings.Enabled {
		return
	}
	threshold := settings.Threshold
	if threshold < 1 {
		threshold = notifyDefaultThreshold
	}
	event := notifyTransition(before, after, threshold)
	if event == "" {
		return
	}
	h.enqueueNotification(event, r.ID, after)
}

// notifyTransition 根据前后失败次数判断应发送失败还是恢复事件。
func notifyTransition(before, after, threshold int) string {
	if after >= threshold && before < threshold {
		return notifyEventFailed
	}
	if after == 0 && before >= threshold {
		return notifyEventRecovered
	}
	return ""
}

// enqueueNotification 去重后以非阻塞方式投递事件，队列满时直接丢弃。
func (h *Handler) enqueueNotification(event, id string, failures int) {
	ev := notifyEvent{
		Event:      event,
		ResourceID: shortResourceID(id),
		Failures:   failures,
		Time:       time.Now().UTC().Format(time.RFC3339),
	}
	key := event + ":" + ev.ResourceID + ":" + strconv.Itoa(failures)
	if !h.notifyDedupe.claim(key) {
		return
	}
	select {
	case h.notifyCh <- ev:
	default:
	}
}

// shortResourceID 返回资源 ID 的简短安全标识，不包含名称或地址等敏感信息。
func shortResourceID(id string) string {
	if len(id) > notifyShortIDLen {
		id = id[:notifyShortIDLen]
	}
	if !notifySafeIDPattern.MatchString(id) {
		return ""
	}
	return id
}

// notifyLoop 随处理器启停顺序处理通知队列，网络失败不重试且不影响刷新。
func (h *Handler) notifyLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	client := h.notificationClient()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-h.notifyCh:
			h.deliverNotification(ctx, client, ev)
		}
	}
}

// deliverNotification 读取最新配置并向已配置渠道发送脱敏事件，任一渠道失败仅记录通用日志。
func (h *Handler) deliverNotification(ctx context.Context, client *http.Client, ev notifyEvent) {
	settings, err := h.notifications.get()
	if err != nil || !settings.Enabled {
		return
	}
	if settings.WebhookURL != "" {
		if err = sendWebhookNotification(ctx, client, settings.WebhookURL, ev); err != nil {
			log.Print("manager notification webhook delivery failed")
		}
	}
	if hasTelegram(settings) {
		if err = sendTelegramNotification(ctx, client, settings, ev); err != nil {
			log.Print("manager notification telegram delivery failed")
		}
	}
}

// sendWebhookNotification 以 JSON 载荷调用 https webhook，不包含名称、密钥或原始错误。
func sendWebhookNotification(ctx context.Context, client *http.Client, endpoint string, ev notifyEvent) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return postNotificationJSON(ctx, client, endpoint, payload)
}

// sendTelegramNotification 调用固定 Telegram Bot sendMessage 接口发送简短事件文本。
func sendTelegramNotification(ctx context.Context, client *http.Client, s notificationSettings, ev notifyEvent) error {
	endpoint := "https://api.telegram.org/bot" + s.TelegramBotToken + "/sendMessage"
	body, err := json.Marshal(map[string]string{
		"chat_id": s.TelegramChatID,
		"text":    telegramEventText(ev),
	})
	if err != nil {
		return err
	}
	return postNotificationJSON(ctx, client, endpoint, body)
}

// telegramEventText 生成仅含事件类型、资源短标识、失败次数和时间的通知文本。
func telegramEventText(ev notifyEvent) string {
	return ev.Event + " resourceId=" + ev.ResourceID + " failures=" + strconv.Itoa(ev.Failures) + " time=" + ev.Time + flowAlertSuffix(ev)
}

// postNotificationJSON 发送带严格超时与响应上限的 JSON POST，禁止重定向且不重试。
func postNotificationJSON(ctx context.Context, client *http.Client, endpoint string, payload []byte) error {
	reqCtx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "stepout-notify/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, notifyMaxResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("notification endpoint returned non-success status")
	}
	return nil
}
