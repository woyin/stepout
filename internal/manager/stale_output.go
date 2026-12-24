package manager

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/script-hub-org/script-hub/internal/types"
)

// sourceValidationContextKey 是请求源验证时间追踪器在上下文中的键。
type sourceValidationContextKey struct{}

// sourceValidationTracker 汇总一次导出读取远程源的最早验证时间。
type sourceValidationTracker struct {
	mu       sync.Mutex
	seen     bool
	invalid  bool
	earliest time.Time
}

// withSourceValidation 为一次导出请求附加源验证时间追踪器。
func withSourceValidation(ctx context.Context) context.Context {
	if _, ok := ctx.Value(sourceValidationContextKey{}).(*sourceValidationTracker); ok {
		return ctx
	}
	return context.WithValue(ctx, sourceValidationContextKey{}, &sourceValidationTracker{})
}

// parseSourceValidatedAt 解析源验证时间，缺失或非法时返回保守失败。
func parseSourceValidatedAt(headers map[string]string) (time.Time, bool) {
	raw := headers["Validated-At"]
	if raw == "" {
		return time.Time{}, false
	}
	validated, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || validated.IsZero() {
		return time.Time{}, false
	}
	return validated, true
}

// recordSourceValidation 记录实际交付给资源处理的源验证时间。
func recordSourceValidation(ctx context.Context, headers map[string]string) {
	tracker, _ := ctx.Value(sourceValidationContextKey{}).(*sourceValidationTracker)
	if tracker == nil {
		return
	}
	validated, ok := parseSourceValidatedAt(headers)
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	tracker.seen = true
	if !ok {
		tracker.invalid = true
		return
	}
	if tracker.earliest.IsZero() || validated.Before(tracker.earliest) {
		tracker.earliest = validated
	}
}

// snapshot 返回已记录的最早验证时间、是否见过源以及缺失标记。
func (t *sourceValidationTracker) snapshot() (time.Time, bool, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.earliest, t.seen, t.invalid
}

// guardLifetimesAt 按给定验证时间计算剩余新鲜期与受策略约束的保留期。
func guardLifetimesAt(cfg Config, validated time.Time, maxStaleSeconds int) (time.Duration, time.Duration) {
	staleTTL := guardStaleLimit(cfg.StaleTTL, maxStaleSeconds)
	elapsed := time.Since(validated)
	if elapsed < 0 {
		elapsed = 0
	}
	fresh := cfg.CacheTTL - elapsed
	if fresh < 0 {
		fresh = 0
	}
	retain := cfg.CacheTTL + staleTTL - elapsed
	if retain < fresh {
		retain = fresh
	}
	stale := retain - fresh
	if stale < 0 {
		stale = 0
	}
	return fresh, stale
}

// outputLifetimes 计算成品缓存的新鲜期与有界保留期，只缩短不延长。
func (h *Handler) outputLifetimes(ctx context.Context, r Record) (time.Duration, time.Duration) {
	maxStale := r.Spec.Refresh.MaxStaleSeconds
	staleLimit := guardStaleLimit(h.cfg.StaleTTL, maxStale)
	if r.Spec.Source == "local" {
		return h.cfg.CacheTTL, staleLimit
	}
	tracker, _ := ctx.Value(sourceValidationContextKey{}).(*sourceValidationTracker)
	if tracker == nil {
		return h.cfg.CacheTTL, staleLimit
	}
	earliest, seen, invalid := tracker.snapshot()
	if !seen {
		return h.cfg.CacheTTL, staleLimit
	}
	if invalid || earliest.IsZero() {
		return 0, 0
	}
	return guardLifetimesAt(h.cfg, earliest, maxStale)
}

// waitSourceFlight 等待共享源请求完成，并按强刷与保护策略复用结果。
func (h *Handler) waitSourceFlight(ctx context.Context, done *sourceFlight, key, source string, headers map[string]string, force time.Time, guard sourceGuardConfig, guarded bool, dst io.Writer) error {
	forced := !force.IsZero()
	shareForced := forced && done.forced
	h.sourceMu.Unlock()
	select {
	case <-ctx.Done():
		return h.guardOrError(ctx, guard, guarded, source, headers, dst, ctx.Err())
	case <-done.done:
	}
	if done.err != nil {
		return h.guardOrError(ctx, guard, guarded, source, headers, dst, done.err)
	}
	if forced && !done.forced {
		return h.fetch(ctx, source, headers, dst)
	}
	finishForce := force
	if shareForced {
		finishForce = time.Time{}
	}
	return h.finishSourceFlight(ctx, key, source, headers, finishForce, guard, guarded, dst)
}

// publishOutput 按策略与源验证时间发布成品缓存并返回当前响应。
func (h *Handler) publishOutput(ctx context.Context, r Record, key string, rd types.ResponseData) (types.ResponseData, error) {
	if h.cfg.Cache == nil {
		return rd, nil
	}
	if current, err := h.store.Meta(r.Kind, r.ID); err != nil || revision(current.record()) != revision(r) {
		closeBody(rd)
		return types.ResponseData{}, ErrConflict
	}
	if rd.Headers == nil {
		rd.Headers = map[string]string{}
	}
	rd.Headers["Generated-At"] = time.Now().UTC().Format(time.RFC3339Nano)
	fresh, stale := h.outputLifetimes(ctx, r)
	if fresh <= 0 && stale <= 0 {
		direct, err := materializeResponse(rd)
		if err != nil {
			return types.ResponseData{}, err
		}
		return direct, nil
	}
	if err := h.cfg.Cache.SetLifetime(key, rd, fresh, stale); err != nil {
		closeBody(rd)
		return types.ResponseData{}, err
	}
	closeBody(rd)
	return types.ResponseData{}, nil
}

// materializeResponse 将不可缓存的临时文件响应转为内存正文以便安全交付。
func materializeResponse(rd types.ResponseData) (types.ResponseData, error) {
	if rd.File == nil {
		return rd, nil
	}
	data, err := readGuardBytes(rd, MaxDocumentBytes)
	if err != nil {
		closeBody(rd)
		return types.ResponseData{}, err
	}
	closeBody(rd)
	rd.File = nil
	rd.Body = string(data)
	return rd, nil
}

// staleOutputAllowed 判断保留的成品是否仍满足策略时限与验证时间要求。
func (h *Handler) staleOutputAllowed(rd types.ResponseData, r Record) bool {
	generated, err := time.Parse(time.RFC3339Nano, rd.Headers["Generated-At"])
	if err != nil || generated.IsZero() {
		return false
	}
	maxAge := h.cfg.CacheTTL + guardStaleLimit(h.cfg.StaleTTL, r.Spec.Refresh.MaxStaleSeconds)
	elapsed := time.Since(generated)
	if elapsed < 0 {
		elapsed = 0
	}
	return elapsed <= maxAge
}
