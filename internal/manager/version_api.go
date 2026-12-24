package manager

import (
	"net/http"
	"strings"
)

// dispatchVersionOrReject 在保持原分支结构的前提下分派版本路由并拒绝多余路径段。
func (h *Handler) dispatchVersionOrReject(w http.ResponseWriter, r *http.Request, kind string, parts []string) bool {
	if len(parts) < 6 {
		return true
	}
	if parts[5] == "versions" {
		h.versionAPI(w, r, kind, parts[4], parts[6:])
		return false
	}
	if len(parts) > 6 {
		http.NotFound(w, r)
		return false
	}
	return true
}

// versionAPI 分派版本列表与子操作请求，保持管理接口同源鉴权与并发额度。
func (h *Handler) versionAPI(w http.ResponseWriter, r *http.Request, kind, id string, tail []string) {
	if len(tail) == 0 {
		h.listVersions(w, r, kind, id)
		return
	}
	h.versionTail(w, r, kind, id, tail)
}

// versionTail 分派版本恢复与差异预览等子操作，未知后缀保持 404。
func (h *Handler) versionTail(w http.ResponseWriter, r *http.Request, kind, id string, tail []string) {
	if len(tail) != 2 {
		http.NotFound(w, r)
		return
	}
	switch tail[1] {
	case "restore":
		h.restoreVersion(w, r, kind, id, tail[0])
	case "diff":
		h.diffVersion(w, r, kind, id, tail[0])
	default:
		http.NotFound(w, r)
	}
}

// listVersions 返回裸版本元数据数组和与当前资源一致的 ETag。
func (h *Handler) listVersions(w http.ResponseWriter, r *http.Request, kind, id string) {
	if r.Method != http.MethodGet {
		h.method(w)
		return
	}
	metas, etag, err := h.store.VersionsWithRevision(kind, id)
	if err != nil {
		h.storeError(w, err)
		return
	}
	w.Header().Set("ETag", `"`+etag+`"`)
	h.json(w, http.StatusOK, metas)
}

// restoreVersion 校验 If-Match 后恢复历史版本，并返回更新后的资源与 ETag。
func (h *Handler) restoreVersion(w http.ResponseWriter, r *http.Request, kind, id, version string) {
	if r.Method != http.MethodPost {
		h.method(w)
		return
	}
	expected := strings.Trim(r.Header.Get("If-Match"), `"`)
	if expected == "" {
		h.error(w, http.StatusPreconditionRequired, "If-Match resource version is required")
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	r = gated
	record, err := h.store.RestoreVersion(kind, id, version, expected)
	if err != nil {
		h.storeError(w, err)
		return
	}
	w.Header().Set("ETag", `"`+revision(record)+`"`)
	h.json(w, http.StatusOK, publicRecord(record))
}
