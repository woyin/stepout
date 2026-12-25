package manager

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/script-hub-org/script-hub/internal/gistsync"
)

// gistAction 描述 Gist 备份、恢复或成品发布请求参数。
type gistAction struct {
	Token  string `json:"token,omitempty"`
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Kind   string `json:"kind,omitempty"`
	ResID  string `json:"resourceId,omitempty"`
	Target string `json:"target,omitempty"`
}

// gistRequest 处理工作台发起的 Gist 备份、恢复与成品发布请求。
func (h *Handler) gistRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.method(w)
		return
	}
	var req gistAction
	if !h.decode(w, r, &req) {
		return
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		token = h.cfg.GistToken
	}
	action := strings.TrimPrefix(r.URL.Path, "/api/v1/gist/")
	switch action {
	case "backup":
		h.gistBackup(w, r, token, req)
	case "restore":
		h.gistRestore(w, r, token, req)
	case "publish":
		h.gistPublish(w, r, token, req)
	default:
		http.NotFound(w, r)
	}
}

// gistBackup 生成一致性快照并上传到指定或新建的私密 Gist。
func (h *Handler) gistBackup(w http.ResponseWriter, r *http.Request, token string, req gistAction) {
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	info, err := h.store.Snapshot()
	if err != nil {
		h.storeError(w, err)
		return
	}
	f, unpin, err := h.store.openBackup(info.Name)
	if err != nil {
		h.storeError(w, err)
		return
	}
	defer unpin()
	data, err := io.ReadAll(io.LimitReader(f, backupLimit+1))
	if err != nil || int64(len(data)) > backupLimit {
		h.error(w, http.StatusRequestEntityTooLarge, "backup exceeds limit")
		return
	}
	fileName := defaultGistName(req.Name, "stepout-backup.tar.gz")
	id, err := gistsync.Put(gated.Context(), token, req.ID, fileName, data)
	if err != nil {
		h.error(w, http.StatusBadGateway, "gist backup upload failed")
		return
	}
	h.json(w, http.StatusOK, map[string]string{"id": id, "name": fileName})
}

// gistRestore 从 Gist 下载备份并原子恢复当前命名空间的资源。
func (h *Handler) gistRestore(w http.ResponseWriter, r *http.Request, token string, req gistAction) {
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	fileName := defaultGistName(req.Name, "stepout-backup.tar.gz")
	data, err := gistsync.Get(gated.Context(), token, req.ID, fileName)
	if err != nil {
		h.error(w, http.StatusBadGateway, "gist backup download failed")
		return
	}
	stale := h.personalStaleSubscriptionIDs()
	count, removed, err := h.store.restoreTracked(bytes.NewReader(data))
	if err != nil {
		h.storeError(w, err)
		return
	}
	h.restorePersonalInvalidation(stale, removed)
	rows, _ := h.allRows()
	_ = h.runtime.prune(rows)
	h.json(w, http.StatusOK, map[string]int{"restored": count})
}

// gistPublish 导出指定订阅或文件并将成品发布到 Gist。
func (h *Handler) gistPublish(w http.ResponseWriter, r *http.Request, token string, req gistAction) {
	target, ok := exportTarget(req.Kind, req.Target)
	if !ok {
		h.error(w, http.StatusBadRequest, "invalid publish target")
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	rec, err := h.store.Get(req.Kind, req.ResID)
	if err != nil {
		h.storeError(w, err)
		return
	}
	rd, _, err := h.export(gated.Context(), rec, target, false, exportFormatLegacy, exportOptions{})
	if err != nil {
		h.exportError(w, err)
		return
	}
	defer closeBody(rd)
	var buf bytes.Buffer
	if err := copyBody(&budgetWriter{dst: &buf, left: MaxDocumentBytes}, rd); err != nil {
		h.error(w, http.StatusRequestEntityTooLarge, "artifact exceeds limit")
		return
	}
	fileName := defaultGistName(req.Name, rec.Spec.Name)
	id, err := gistsync.Put(gated.Context(), token, req.ID, fileName, buf.Bytes())
	if err != nil {
		h.error(w, http.StatusBadGateway, "gist publish failed")
		return
	}
	h.json(w, http.StatusOK, map[string]string{"id": id, "name": fileName})
}

// defaultGistName 在请求未指定文件名时返回默认名称。
func defaultGistName(name, fallback string) string {
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		return trimmed
	}
	return fallback
}
