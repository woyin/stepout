package manager

import (
	"strconv"
	"time"

	"github.com/script-hub-org/script-hub/internal/flowinfo"
)

// 流量与到期提醒阈值，保持与现有通知队列一致的小型有界语义。
const (
	flowLowRemainingDivisor   = 10 // 剩余不超过总量的十分之一
	flowExpiringDaysThreshold = 3
)

// notifyFlowAlerts 在订阅刷新成功后复用缓存流量信息生成低流量与临期提醒，缺数据跳过且不预取。
func (h *Handler) notifyFlowAlerts(r Record, refreshErr error) {
	if refreshErr != nil || r.Kind != "subscriptions" {
		return
	}
	settings, err := h.notifications.get()
	if err != nil || !settings.Enabled {
		return
	}
	raw := h.cachedFlow(r.Spec)
	if raw == "" {
		return
	}
	fields, err := flowinfo.Parse(raw)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	if pct, ok := lowTrafficPercent(fields); ok {
		h.enqueueFlowAlert(r.ID, notifyEventFlowLow, pct, 0, now)
	}
	if days, ok := expiringDays(fields, now); ok {
		h.enqueueFlowAlert(r.ID, notifyEventFlowExpiring, 0, days, now)
	}
}

// lowTrafficPercent 计算剩余流量百分比，总量缺失或非正时返回 false，剩余不足或溢出按 0 处理。
func lowTrafficPercent(fields map[string]int64) (int, bool) {
	total := fields["total"]
	if total <= 0 {
		return 0, false
	}
	used := fields["upload"] + fields["download"]
	if used < fields["upload"] || used > total {
		return 0, true
	}
	remaining := total - used
	if remaining > total/flowLowRemainingDivisor {
		return 0, false
	}
	return int(float64(remaining) * 100 / float64(total)), true
}

// expiringDays 计算距到期剩余天数，未设置到期或超过阈值时返回 false，已过期按 0 天处理。
func expiringDays(fields map[string]int64, now time.Time) (int, bool) {
	expire := fields["expire"]
	if expire <= 0 {
		return 0, false
	}
	remaining := time.Unix(expire, 0).Sub(now)
	if remaining > flowExpiringDaysThreshold*24*time.Hour {
		return 0, false
	}
	days := int(remaining / (24 * time.Hour))
	if days < 0 {
		days = 0
	}
	return days, true
}

// enqueueFlowAlert 按资源/事件/日去重后投递到现有通知队列，队列满时丢弃且不重试。
func (h *Handler) enqueueFlowAlert(id, event string, remainingPercent, expiresInDays int, now time.Time) {
	sid := shortResourceID(id)
	if sid == "" {
		return
	}
	key := event + ":" + sid + ":" + now.Format("2006-01-02")
	if !h.notifyDedupe.claim(key) {
		return
	}
	ev := notifyEvent{Event: event, ResourceID: sid, Time: now.Format(time.RFC3339)}
	if event == notifyEventFlowLow {
		ev.RemainingPercent = &remainingPercent
	} else {
		ev.ExpiresInDays = &expiresInDays
	}
	select {
	case h.notifyCh <- ev:
	default:
	}
}

// flowAlertSuffix 为流量与到期提醒追加不含名称或地址的安全摘要文本。
func flowAlertSuffix(ev notifyEvent) string {
	if ev.RemainingPercent != nil {
		return " remainingPercent=" + strconv.Itoa(*ev.RemainingPercent)
	}
	if ev.ExpiresInDays != nil {
		return " expiresInDays=" + strconv.Itoa(*ev.ExpiresInDays)
	}
	return ""
}
