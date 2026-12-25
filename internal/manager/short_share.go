package manager

import "net/http"

// routeShare 优先分发短链路径，其余保留原命名分享入口。
func (h *Handler) routeShare(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) > 1 && parts[1] == "p" {
		h.personalShare(w, r)
		return
	}
	if len(parts) > 1 && parts[1] == "s" {
		h.shortShare(w, r)
		return
	}
	h.dispatchShare(w, r, parts)
}

// shortShare 处理 /share/s/{alias}/{token} 短链分发，错误统一返回 404。
// 别名与令牌必须同时匹配，成功后核销一次并复用原有目标导出与缓存行为。
func (h *Handler) shortShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.rejectShortShare(w, r)
		return
	}
	parts, err := escapedSubStoreParts(r, 2)
	if err != nil || len(parts) != 2 {
		h.rejectShortShare(w, r)
		return
	}
	if !h.validateShareModeRequest(w, r, "", nil) {
		h.accessLog.record(false, "", "")
		return
	}
	kind, name, ok := h.grants.ConsumeAlias(parts[0], parts[1])
	if !ok {
		h.rejectShortShare(w, r)
		return
	}
	h.accessLog.record(true, kind, name)
	h.serveGrant(w, r, kind, []string{name})
}

// rejectShortShare 记录不含用户输入的失败访问并统一返回 404。
func (h *Handler) rejectShortShare(w http.ResponseWriter, r *http.Request) {
	h.accessLog.record(false, "", "")
	http.NotFound(w, r)
}
