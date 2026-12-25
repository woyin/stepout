package manager

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/script-hub-org/script-hub/internal/cache"
)

func (h *Handler) signal() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}
func (h *Handler) readPermit(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return func() {}, err
	}
	select {
	case h.readSlots <- struct{}{}:
		return func() { <-h.readSlots }, nil
	case <-ctx.Done():
		return func() {}, ctx.Err()
	}
}
func (h *Handler) exportError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		h.error(w, 504, "export timed out")
	case errors.Is(err, context.Canceled):
		h.error(w, 408, "export cancelled")
	case errors.Is(err, cache.ErrCapacity), errors.Is(err, cache.ErrUnavailable):
		h.error(w, 503, "export disk space unavailable")
	default:
		h.error(w, 422, err.Error())
	}
}
func exportTarget(kind, requested string) (string, bool) {
	if kind == "files" {
		return "text", true
	}
	if requested == "" {
		return "clash", true
	}
	switch requested {
	case "clash", "shadowrocket", "loon", "egern", "uri", "mihomo", "surge",
		"surfboard", "quantumultx", "singbox", "json", "surgemac", "v2ray":
		return requested, true
	}
	return "", false
}
func (h *Handler) authorizeMeta(w http.ResponseWriter, kind, id, token string) (resourceMeta, bool) {
	m, err := h.store.Meta(kind, id)
	if err != nil || token != "" && !CheckShare(m.record(), token) {
		http.NotFound(w, nil)
		return resourceMeta{}, false
	}
	return m, true
}

// handleExport 统一处理管理导出、分享与兼容下载的目标/格式解析、兼容检查与流式响应。
// 热响应只使用小型元数据与独立受限流通道；冷转换直到可交接文件前都占用重型额度。
func (h *Handler) handleExport(w http.ResponseWriter, r *http.Request, kind, id, token string, force bool) {
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Timeout)
	defer cancel()
	r = r.WithContext(ctx)
	if _, ok := h.authorizeMeta(w, kind, id, token); !ok {
		return
	}
	target, format, check, opts, ok := h.prepareExportRequest(w, r, kind, id, token)
	if !ok {
		return
	}
	if check {
		h.checkSubscriptionExport(w, r, id, target, format, opts)
		return
	}
	if h.handleExportCacheHit(w, r, kind, id, token, target, format, force, opts) {
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	record, err := h.store.Get(kind, id)
	if err != nil || token != "" && !CheckShare(record, token) {
		http.NotFound(w, r)
		return
	}
	rd, state, err := h.export(gated.Context(), record, target, force, format, opts)
	if err != nil {
		h.exportError(w, err)
		return
	}
	releaseRead, err := h.readPermit(ctx)
	if err != nil {
		closeBody(rd)
		h.exportError(w, err)
		return
	}
	defer releaseRead()
	release()
	release = nil
	// Recheck shares after waiting for a stream permit; revocation and restore remain effective.
	meta, ok := h.authorizeMeta(w, kind, id, token)
	if !ok {
		closeBody(rd)
		return
	}
	if revision(meta.record()) != revision(record) {
		closeBody(rd)
		h.error(w, 409, "resource changed during export")
		return
	}
	h.writeExport(w, r, rd, state)
}

// prepareExportRequest 校验 check 权限并解析目标/格式，失败时直接写出对应错误响应。
func (h *Handler) prepareExportRequest(w http.ResponseWriter, r *http.Request, kind, id, token string) (string, string, bool, exportOptions, bool) {
	check, checkErr := parseCheckQuery(r)
	if checkErr != nil {
		h.error(w, exportModeStatus(checkErr.code), checkErr.message)
		return "", "", false, exportOptions{}, false
	}
	if check && (token != "" || !managementExportAllowed(r.Context())) {
		h.error(w, http.StatusBadRequest, "export check is only available on private management exports")
		return "", "", false, exportOptions{}, false
	}
	target, format, ok := h.parseExportRequestMode(w, r, kind, check)
	if !ok {
		return "", "", false, exportOptions{}, false
	}
	return target, format, check, parseExportOptions(r.URL.Query()), true
}

// handleExportCacheHit 在独立受限读通道尝试返回指定目标/格式的旧成品缓存。
func (h *Handler) handleExportCacheHit(w http.ResponseWriter, r *http.Request, kind, id, token, target, format string, force bool, opts exportOptions) bool {
	if force {
		return false
	}
	release, err := h.readPermit(r.Context())
	if err != nil {
		h.exportError(w, err)
		return true
	}
	meta, ok := h.authorizeMeta(w, kind, id, token)
	if !ok {
		release()
		return true
	}
	if rd, hit := h.cfg.Cache.Get(outputKeyMode(meta.record(), target, format, opts)); hit {
		defer release()
		h.stats.outputHits.Add(1)
		h.writeExport(w, r, rd, "HIT")
		return true
	}
	release()
	return false
}

// parseExportRequestMode 解析当前导出入口的目标与格式，文件资源保持纯文本边界。
func (h *Handler) parseExportRequestMode(w http.ResponseWriter, r *http.Request, kind string, check bool) (string, string, bool) {
	rawTarget := r.URL.Query().Get("target")
	rawFormat := r.URL.Query().Get("format")
	if kind == "files" {
		if check {
			h.error(w, http.StatusBadRequest, "check is not supported for file exports")
			return "", "", false
		}
		if strings.TrimSpace(rawFormat) != "" {
			h.error(w, http.StatusBadRequest, "file exports do not support format")
			return "", "", false
		}
		return "text", exportFormatLegacy, true
	}
	target, format, modeErr := resolveExportMode(kind, rawTarget, rawFormat, r.UserAgent(), false, false)
	if modeErr != nil {
		if check {
			h.writeExportCheckFail(w, modeErr.code)
			return "", "", false
		}
		h.error(w, exportModeStatus(modeErr.code), modeErr.message)
		return "", "", false
	}
	return target, format, true
}
