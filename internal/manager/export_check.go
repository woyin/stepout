package manager

import (
	"context"
	"errors"
	"net/http"

	"github.com/script-hub-org/script-hub/internal/cache"
	"github.com/script-hub-org/script-hub/internal/groups"
	"github.com/script-hub-org/script-hub/internal/profile"
)

// exportCheckOK 是兼容检查成功时的裸 JSON 响应结构。
type exportCheckOK struct {
	OK     bool   `json:"ok"`
	Target string `json:"target"`
	Format string `json:"format"`
}

// exportCheckFail 是兼容检查不兼容时的裸 JSON 响应结构。
type exportCheckFail struct {
	OK      bool   `json:"ok"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// writeExportCheckOK 返回检查通过的裸 JSON，不写缓存也不核销授权。
func (h *Handler) writeExportCheckOK(w http.ResponseWriter, target, format string) {
	h.json(w, http.StatusOK, exportCheckOK{OK: true, Target: target, Format: format})
}

// writeExportCheckFail 返回脱敏后的固定分类不兼容响应。
func (h *Handler) writeExportCheckFail(w http.ResponseWriter, code string) {
	h.json(w, http.StatusUnprocessableEntity, exportCheckFail{OK: false, Code: code, Message: exportCheckMessage(code)})
}

// writeExportCheckLoadError 区分额度/取消错误与资源读取失败，避免泄露原始错误。
func (h *Handler) writeExportCheckLoadError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled),
		errors.Is(err, cache.ErrCapacity), errors.Is(err, cache.ErrUnavailable):
		h.exportError(w, err)
	default:
		h.writeExportCheckFail(w, "resource_unavailable")
	}
}

// checkSubscriptionExport 在受控重任务额度内验证订阅导出兼容性，不发布缓存。
func (h *Handler) checkSubscriptionExport(w http.ResponseWriter, r *http.Request, id, target, format string, opts exportOptions) {
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	record, err := h.store.Get("subscriptions", id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	template, templateErr := h.resolveTemplateForMode(record, target, format)
	if templateErr != nil {
		h.writeExportCheckFail(w, "template_missing")
		return
	}
	nodes, prepareRelease, err := h.prepare(gated.Context(), record, false)
	if err != nil {
		h.writeExportCheckLoadError(w, err)
		return
	}
	defer prepareRelease()
	if err := profile.CheckMode(nodes, target, format, template, opts.profileOptions()); err != nil {
		h.writeExportCheckFail(w, classifyExportCheckError(err))
		return
	}
	h.writeExportCheckOK(w, target, format)
}

// checkCollectionExport 在受控重任务额度内验证组合导出兼容性，不写资源或缓存。
func (h *Handler) checkCollectionExport(w http.ResponseWriter, r *http.Request, group groups.Group, target, format string, opts exportOptions) {
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	nodes, err := h.gather(gated.Context(), group)
	if err != nil {
		h.writeExportCheckLoadError(w, err)
		return
	}
	if err := profile.CheckMode(nodes, target, format, "", opts.profileOptions()); err != nil {
		h.writeExportCheckFail(w, classifyExportCheckError(err))
		return
	}
	h.writeExportCheckOK(w, target, format)
}
