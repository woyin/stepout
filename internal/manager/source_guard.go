package manager

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/script-hub-org/script-hub/internal/types"
)

// sourceGuardConfig 描述当前订阅资源及其源更新保护策略。
type sourceGuardConfig struct {
	scope           string
	namespace       string
	disableStale    bool
	force           bool
	maxDropPercent  int
	maxStaleSeconds int
}

// sourceGuardContextKey 是订阅源更新保护配置在上下文中的键。
type sourceGuardContextKey struct{}

// withSourceGuard 将订阅资源身份、版本与回退策略写入请求上下文。
func withSourceGuard(ctx context.Context, r Record, force bool) context.Context {
	cfg := sourceGuardConfig{
		scope:           r.ID + "/" + revision(r),
		disableStale:    r.Spec.Refresh.DisableStale,
		force:           force,
		maxDropPercent:  r.Spec.Refresh.MaxDropPercent,
		maxStaleSeconds: r.Spec.Refresh.MaxStaleSeconds,
	}
	return context.WithValue(ctx, sourceGuardContextKey{}, cfg)
}

// sourceGuardFromContext 读取上下文中的订阅源更新保护配置。
func sourceGuardFromContext(ctx context.Context) (sourceGuardConfig, bool) {
	cfg, ok := ctx.Value(sourceGuardContextKey{}).(sourceGuardConfig)
	return cfg, ok
}

// bindSourceGuard 为保护配置绑定当前管理命名空间，防止共享缓存跨空间污染。
func (h *Handler) bindSourceGuard(cfg sourceGuardConfig) sourceGuardConfig {
	cfg.namespace = digest(h.store.root + "\x00" + string(h.key[:]))
	return cfg
}

// sourceGuardKey 按命名空间、资源版本、URL 与规范化请求头隔离最后有效数据键。
func sourceGuardKey(cfg sourceGuardConfig, source string, headers map[string]string) string {
	return "manager-source-guard:v2:" + digest(cfg.namespace+"\x00"+cfg.scope+"\x00"+sourceKey(source, headers))
}

// guardHTMLContentType 判断响应头是否声明了 HTML 错误页类型。
func guardHTMLContentType(contentType string) bool {
	media := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	return media == "text/html" || media == "application/xhtml+xml"
}

// guardLooksLikeHTML 判断正文是否以 HTML 标记开头。
func guardLooksLikeHTML(data []byte) bool {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	if len(trimmed) == 0 {
		return false
	}
	return trimmed[0] == '<'
}

// validateSubscriptionSource 拒绝空内容、HTML 错误页和完全无法解析的订阅。
func validateSubscriptionSource(data []byte, contentType string) error {
	_, err := parseGuardedSource(data, contentType)
	return err
}

// readGuardBytes 在源字节上限内读取响应正文用于校验。
func readGuardBytes(rd types.ResponseData, limit int64) ([]byte, error) {
	var reader io.Reader = strings.NewReader(rd.Body)
	if rd.File != nil {
		reader = rd.File.Reader()
	}
	if limit > 0 {
		reader = io.LimitReader(reader, limit+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if limit > 0 && int64(len(data)) > limit {
		return nil, errors.New("source data limit exceeded")
	}
	return data, nil
}

// guardedNodeCount 解析响应正文并返回真实有效节点数量。
func (h *Handler) guardedNodeCount(rd types.ResponseData, contentType string) (int, error) {
	data, err := readGuardBytes(rd, h.cfg.SourceMaxBytes)
	if err != nil {
		return 0, err
	}
	return parseGuardedSource(data, contentType)
}

// validateGuardedResponse 校验当前响应正文是否仍是合法订阅。
func (h *Handler) validateGuardedResponse(rd types.ResponseData, contentType string) error {
	_, err := h.guardedNodeCount(rd, contentType)
	return err
}

// guardLifetimes 按源验证时间计算剩余的新鲜期与有界保留期。
func guardLifetimes(cfg Config, rd types.ResponseData) (time.Duration, time.Duration) {
	return guardLifetimesFor(cfg, rd, 0)
}

// saveGuard 将已校验的源正文按资源版本隔离写入磁盘缓存。
func (h *Handler) saveGuard(cfg sourceGuardConfig, source string, headers map[string]string, rd types.ResponseData, counts ...int) error {
	if h.cfg.Cache == nil {
		return nil
	}
	count := 0
	if len(counts) > 0 {
		count = counts[0]
	} else {
		count, _ = h.guardedNodeCount(rd, "")
	}
	guarded := rd
	guarded.Headers = cloneGuardHeaders(rd.Headers, count)
	fresh, stale := guardLifetimesFor(h.cfg, guarded, cfg.maxStaleSeconds)
	return h.cfg.Cache.SetLifetime(sourceGuardKey(cfg, source, headers), guarded, fresh, stale)
}

// guardFallbackAllowed 判断当前请求是否允许按源回退最后有效数据。
func (h *Handler) guardFallbackAllowed(ctx context.Context, cfg sourceGuardConfig) bool {
	if cfg.force || cfg.disableStale || h.cfg.Cache == nil {
		return false
	}
	if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return false
	}
	force, _ := ctx.Value(refreshSourceKey{}).(time.Time)
	return force.IsZero()
}

// copyGuardFallback 在允许策略内将最后有效源数据复制到目标写入器。
func (h *Handler) copyGuardFallback(ctx context.Context, cfg sourceGuardConfig, source string, headers map[string]string, dst io.Writer) (bool, error) {
	if !h.guardFallbackAllowed(ctx, cfg) {
		return false, nil
	}
	rd, ok := h.cfg.Cache.GetRetained(sourceGuardKey(cfg, source, headers))
	if !ok {
		return false, nil
	}
	defer closeBody(rd)
	if _, valid := parseSourceValidatedAt(rd.Headers); !valid {
		return false, nil
	}
	recordSourceValidation(ctx, rd.Headers)
	if err := copyBody(&budgetWriter{dst: dst, left: h.cfg.SourceMaxBytes}, rd); err != nil {
		return true, err
	}
	return true, nil
}

// guardOrError 优先返回最后有效数据，否则返回原始错误。
func (h *Handler) guardOrError(ctx context.Context, cfg sourceGuardConfig, guarded bool, source string, headers map[string]string, dst io.Writer, original error) error {
	if guarded {
		if found, err := h.copyGuardFallback(ctx, cfg, source, headers, dst); found {
			return err
		}
	}
	return original
}

// checkGuardedUpdate 校验订阅更新，失败时按策略回退并报告已处理。
func (h *Handler) checkGuardedUpdate(ctx context.Context, cfg sourceGuardConfig, guarded bool, source string, headers map[string]string, dst io.Writer, rd types.ResponseData, contentType string) (bool, int, error) {
	if !guarded {
		return false, 0, nil
	}
	count, err := h.validateGuardedUpdate(cfg, source, headers, rd, contentType)
	if err != nil {
		if found, ferr := h.copyGuardFallback(ctx, cfg, source, headers, dst); found {
			return true, 0, ferr
		}
		return false, 0, err
	}
	return false, count, nil
}

// serveGuardedCached 校验缓存中的订阅源并刷新该资源的最后有效副本。
func (h *Handler) serveGuardedCached(ctx context.Context, rd types.ResponseData, source string, headers map[string]string, cfg sourceGuardConfig, dst io.Writer, contentType string) error {
	count, err := h.validateGuardedUpdate(cfg, source, headers, rd, contentType)
	if err != nil {
		closeBody(rd)
		return h.guardOrError(ctx, cfg, true, source, headers, dst, err)
	}
	if err := h.saveGuard(cfg, source, headers, rd, count); err != nil {
		closeBody(rd)
		return err
	}
	recordSourceValidation(ctx, rd.Headers)
	defer closeBody(rd)
	h.stats.sourceHits.Add(1)
	return copyBody(&budgetWriter{dst: dst, left: h.cfg.SourceMaxBytes}, rd)
}

// fetchCached 读取仍满足强刷时间要求的源缓存并应用订阅保护。
func (h *Handler) fetchCached(ctx context.Context, key, source string, headers map[string]string, force time.Time, guard sourceGuardConfig, guarded bool, dst io.Writer) (bool, error) {
	rd, ok := h.cfg.Cache.Get(key)
	if !ok {
		return false, nil
	}
	checked, valid := parseSourceValidatedAt(rd.Headers)
	if !valid {
		closeBody(rd)
		return false, nil
	}
	if !force.IsZero() && checked.Before(force) {
		closeBody(rd)
		return false, nil
	}
	if guarded {
		return true, h.serveGuardedCached(ctx, rd, source, headers, guard, dst, "")
	}
	recordSourceValidation(ctx, rd.Headers)
	h.stats.sourceHits.Add(1)
	defer closeBody(rd)
	return true, copyBody(&budgetWriter{dst: dst, left: h.cfg.SourceMaxBytes}, rd)
}

// sourceRequestHeaders 构造条件请求头并移除调用方提供的条件验证字段。
func sourceRequestHeaders(headers map[string]string, old types.ResponseData, hasOld bool) map[string]string {
	requestHeaders := map[string]string{}
	for k, v := range headers {
		if !strings.EqualFold(k, "If-None-Match") && !strings.EqualFold(k, "If-Modified-Since") {
			requestHeaders[k] = v
		}
	}
	if hasOld {
		if v := old.Headers["ETag"]; v != "" {
			requestHeaders["If-None-Match"] = v
		}
		if v := old.Headers["Last-Modified"]; v != "" {
			requestHeaders["If-Modified-Since"] = v
		}
	}
	return requestHeaders
}
