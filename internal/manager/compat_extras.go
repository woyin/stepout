package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/script-hub-org/script-hub/internal/gistsync"
	"github.com/script-hub-org/script-hub/internal/subextras"
	"github.com/script-hub-org/script-hub/internal/types"
)

var errExtraGist = errors.New("gist sync failed")

var artifactKinds = map[string]string{
	"subscription": "subscriptions",
	"subs":         "subscriptions",
	"sub":          "subscriptions",
	"collection":   "collection",
	"collections":  "collection",
	"col":          "collection",
	"file":         "files",
	"files":        "files",
}

// dispatchExtraSubStore 分发 Sub-Store 扩展数据、同步、存储与备份路由。
func (h *Handler) dispatchExtraSubStore(w http.ResponseWriter, r *http.Request, p []string) bool {
	switch p[0] {
	case "artifacts":
		h.extraArtifactsAPI(w, r, p)
	case "artifact":
		h.extraArtifactAPI(w, r, p)
	case "sync":
		h.extraSyncAPI(w, r, p)
	case "settings":
		h.extraSettingsAPI(w, r, p)
	case "archives":
		h.extraArchivesAPI(w, r, p)
	case "storage":
		h.extraStorageAPI(w, r, p)
	case "utils":
		h.extraUtilsAPI(w, r, p)
	default:
		return false
	}
	return true
}

// extraFailure 将扩展操作错误映射为统一失败响应，Gist 错误返回 502。
func (h *Handler) extraFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, errExtraGist) {
		h.subStoreError(w, http.StatusBadGateway, "GIST_SYNC_FAILED", "InternalServerError", "gist sync failed")
		return
	}
	h.subStoreFailure(w, err)
}

// extraArtifactsAPI 处理产物集合的查询、创建与全量替换。
func (h *Handler) extraArtifactsAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) != 1 {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.subStoreSuccess(w, http.StatusOK, h.extras.Artifacts())
	case http.MethodPost:
		h.createExtraArtifact(w, r)
	case http.MethodPut:
		h.replaceExtraArtifacts(w, r)
	default:
		h.subStoreMethod(w)
	}
}

// replaceExtraArtifacts 解码并全量替换产物列表。
func (h *Handler) replaceExtraArtifacts(w http.ResponseWriter, r *http.Request) {
	var all []subextras.Artifact
	if !h.subStoreDecode(w, r, &all) {
		return
	}
	if all == nil {
		h.subStoreFailure(w, ErrInvalid)
		return
	}
	if err := h.extras.ReplaceArtifacts(all); err != nil {
		h.subStoreFailure(w, ErrInvalid)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, nil)
}

// createExtraArtifact 解码并创建单个产物，名称重复时返回冲突错误。
func (h *Handler) createExtraArtifact(w http.ResponseWriter, r *http.Request) {
	var artifact subextras.Artifact
	if !h.subStoreDecode(w, r, &artifact) {
		return
	}
	name := artifactField(artifact, "name")
	if _, exists := h.extras.GetArtifact(name); exists {
		h.subStoreFailure(w, errSubStoreDuplicate)
		return
	}
	if err := h.extras.CreateArtifact(artifact); err != nil {
		h.subStoreFailure(w, ErrInvalid)
		return
	}
	h.subStoreSuccess(w, http.StatusCreated, artifact)
}

// extraArtifactAPI 处理单个产物的读取、局部合并与删除。
func (h *Handler) extraArtifactAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) != 2 {
		http.NotFound(w, r)
		return
	}
	name := p[1]
	switch r.Method {
	case http.MethodGet:
		h.getExtraArtifact(w, name)
	case http.MethodPatch:
		h.patchExtraArtifact(w, r, name)
	case http.MethodDelete:
		h.deleteExtraArtifact(w, name)
	default:
		h.subStoreMethod(w)
	}
}

// getExtraArtifact 读取单个产物，不存在时返回 404。
func (h *Handler) getExtraArtifact(w http.ResponseWriter, name string) {
	artifact, ok := h.extras.GetArtifact(name)
	if !ok {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, artifact)
}

// deleteExtraArtifact 删除单个产物，不存在时返回 404。
func (h *Handler) deleteExtraArtifact(w http.ResponseWriter, name string) {
	if err := h.extras.DeleteArtifact(name); err != nil {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, nil)
}

// patchExtraArtifact 合并产物补丁并返回更新后的完整产物。
func (h *Handler) patchExtraArtifact(w http.ResponseWriter, r *http.Request, name string) {
	if _, ok := h.extras.GetArtifact(name); !ok {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	var patch json.RawMessage
	if !h.subStoreDecode(w, r, &patch) {
		return
	}
	artifact, err := h.extras.PatchArtifact(name, patch)
	if err != nil {
		h.subStoreFailure(w, ErrInvalid)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, artifact)
}

// extraSettingsAPI 读取或局部更新扩展设置。
func (h *Handler) extraSettingsAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) != 1 {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.subStoreSuccess(w, http.StatusOK, h.extras.Settings())
	case http.MethodPatch:
		h.patchExtraSettings(w, r)
	default:
		h.subStoreMethod(w)
	}
}

// patchExtraSettings 解码设置补丁并返回更新后的完整设置。
func (h *Handler) patchExtraSettings(w http.ResponseWriter, r *http.Request) {
	var patch map[string]json.RawMessage
	if !h.subStoreDecode(w, r, &patch) {
		return
	}
	if patch == nil {
		h.subStoreFailure(w, ErrInvalid)
		return
	}
	settings, err := h.extras.PatchSettings(patch)
	if err != nil {
		h.subStoreFailure(w, ErrInvalid)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, settings)
}

// extraArchivesAPI 处理归档列表、单条读取与删除。
func (h *Handler) extraArchivesAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) == 1 {
		h.archivesCollection(w, r)
		return
	}
	if len(p) != 2 {
		http.NotFound(w, r)
		return
	}
	h.archiveItem(w, r, p[1])
}

// archivesCollection 返回全部归档记录。
func (h *Handler) archivesCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.subStoreMethod(w)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, h.extras.Archives())
}

// archiveItem 按 ID 读取或删除单条归档。
func (h *Handler) archiveItem(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		h.getArchiveItem(w, id)
	case http.MethodDelete:
		h.deleteArchiveItem(w, id)
	default:
		h.subStoreMethod(w)
	}
}

// getArchiveItem 读取单条归档，不存在时返回 404。
func (h *Handler) getArchiveItem(w http.ResponseWriter, id string) {
	archive, ok := h.extras.GetArchive(id)
	if !ok {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, archive)
}

// deleteArchiveItem 删除单条归档，不存在时返回 404。
func (h *Handler) deleteArchiveItem(w http.ResponseWriter, id string) {
	if err := h.extras.DeleteArchive(id); err != nil {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, nil)
}

// extraStorageAPI 返回当前空间的完整 JSON 数据快照。
func (h *Handler) extraStorageAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) != 1 {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		h.subStoreMethod(w)
		return
	}
	snapshot, err := h.spaceSnapshot()
	if err != nil {
		h.subStoreFailure(w, err)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, snapshot)
}

// spaceSnapshot 汇总订阅、组合、文件与扩展数据快照。
func (h *Handler) spaceSnapshot() (map[string]any, error) {
	subs, err := h.storeDocuments("subscriptions")
	if err != nil {
		return nil, err
	}
	files, err := h.storeDocuments("files")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"subscriptions": subs,
		"collections":   h.groups.List(),
		"files":         files,
		"artifacts":     h.extras.Artifacts(),
		"settings":      h.extras.Settings(),
		"archives":      h.extras.Archives(),
	}, nil
}

// storeDocuments 将指定类型的资源转换为 Sub-Store 扁平文档列表。
func (h *Handler) storeDocuments(kind string) ([]subStoreDocument, error) {
	records, err := h.store.subStoreRecords(kind)
	if err != nil {
		return nil, err
	}
	docs := make([]subStoreDocument, 0, len(records))
	for _, record := range records {
		docs = append(docs, documentFor(record))
	}
	return docs, nil
}

// extraUtilsAPI 分发备份上传与下载恢复动作。
func (h *Handler) extraUtilsAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) != 2 || p[1] != "backup" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		h.subStoreMethod(w)
		return
	}
	switch r.URL.Query().Get("action") {
	case "upload":
		h.backupUpload(w, r)
	case "download":
		h.backupDownload(w, r)
	default:
		h.subStoreFailure(w, ErrInvalid)
	}
}

// backupUpload 生成一致性快照并上传到 Gist。
func (h *Handler) backupUpload(w http.ResponseWriter, r *http.Request) {
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	info, err := h.store.Snapshot()
	if err != nil {
		h.extraFailure(w, err)
		return
	}
	f, unpin, err := h.store.openBackup(info.Name)
	if err != nil {
		h.extraFailure(w, err)
		return
	}
	defer unpin()
	data, err := io.ReadAll(io.LimitReader(f, backupLimit+1))
	if err != nil || int64(len(data)) > backupLimit {
		h.subStoreFailure(w, ErrLimit)
		return
	}
	q := r.URL.Query()
	name := defaultGistName(q.Get("name"), "stepout-backup.tar.gz")
	id, err := gistsync.Put(gated.Context(), h.artifactGistToken(q.Get("token")), q.Get("id"), name, data)
	if err != nil {
		h.extraFailure(w, fmt.Errorf("%w: %v", errExtraGist, err))
		return
	}
	h.subStoreSuccess(w, http.StatusOK, map[string]string{"id": id, "name": name})
}

// backupDownload 从 Gist 读取快照并原子恢复当前空间。
func (h *Handler) backupDownload(w http.ResponseWriter, r *http.Request) {
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	q := r.URL.Query()
	name := defaultGistName(q.Get("name"), "stepout-backup.tar.gz")
	data, err := gistsync.Get(gated.Context(), h.artifactGistToken(q.Get("token")), q.Get("id"), name)
	if err != nil {
		h.extraFailure(w, fmt.Errorf("%w: %v", errExtraGist, err))
		return
	}
	stale := h.personalStaleSubscriptionIDs()
	count, removed, err := h.store.restoreTracked(bytes.NewReader(data))
	if err != nil {
		h.extraFailure(w, err)
		return
	}
	h.restorePersonalInvalidation(stale, removed)
	rows, _ := h.allRows()
	_ = h.runtime.prune(rows)
	h.subStoreSuccess(w, http.StatusOK, map[string]int{"restored": count})
}

// extraSyncAPI 分发产物同步路由。
func (h *Handler) extraSyncAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) == 2 && p[1] == "artifacts" {
		h.syncAllArtifacts(w, r)
		return
	}
	if len(p) == 3 && p[1] == "artifact" {
		h.syncArtifactByName(w, r, p[2])
		return
	}
	http.NotFound(w, r)
}

// syncAllArtifacts 将全部产物对应的资源内容发布到 Gist。
func (h *Handler) syncAllArtifacts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.subStoreMethod(w)
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	results := []map[string]string{}
	for _, artifact := range h.extras.Artifacts() {
		id, err := h.syncArtifactContent(gated.Context(), artifact)
		if err != nil {
			h.extraFailure(w, err)
			return
		}
		results = append(results, map[string]string{"id": id, "name": artifactField(artifact, "name")})
	}
	h.subStoreSuccess(w, http.StatusOK, results)
}

// syncArtifactByName 按名称同步单个产物到 Gist。
func (h *Handler) syncArtifactByName(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet {
		h.subStoreMethod(w)
		return
	}
	artifact, ok := h.extras.GetArtifact(name)
	if !ok {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	id, err := h.syncArtifactContent(gated.Context(), artifact)
	if err != nil {
		h.extraFailure(w, err)
		return
	}
	h.subStoreSuccess(w, http.StatusOK, map[string]string{"id": id, "name": name})
}

// syncArtifactContent 生成产物内容并上传，返回 Gist 标识。
func (h *Handler) syncArtifactContent(ctx context.Context, artifact subextras.Artifact) (string, error) {
	kind, source, err := h.artifactSource(artifact)
	if err != nil {
		return "", err
	}
	name := artifactField(artifact, "name")
	content, err := h.produceArtifactContent(ctx, kind, source, artifactField(artifact, "platform"))
	if err != nil {
		return "", err
	}
	id, err := gistsync.Put(ctx, h.artifactGistToken(""), "", name, content)
	if err != nil {
		return "", fmt.Errorf("%w: %v", errExtraGist, err)
	}
	return id, nil
}

// artifactSource 解析产物指向的资源类型与名称，缺省时按名称探测。
func (h *Handler) artifactSource(artifact subextras.Artifact) (string, string, error) {
	name := artifactField(artifact, "name")
	rawKind := artifactField(artifact, "type")
	if rawKind == "" {
		rawKind = artifactField(artifact, "kind")
	}
	source := artifactField(artifact, "source")
	if source == "" {
		source = artifactField(artifact, "resource")
	}
	if source == "" {
		source = name
	}
	kind := artifactKinds[strings.ToLower(rawKind)]
	if kind != "" {
		return kind, source, nil
	}
	if rawKind != "" {
		return "", "", ErrInvalid
	}
	return h.detectArtifactSource(source)
}

// detectArtifactSource 按订阅、组合、文件顺序探测同名资源。
func (h *Handler) detectArtifactSource(name string) (string, string, error) {
	if _, err := h.store.subStoreGet("subscriptions", name); err == nil {
		return "subscriptions", name, nil
	}
	if _, ok := h.groups.Get(name); ok {
		return "collection", name, nil
	}
	if _, err := h.store.subStoreGet("files", name); err == nil {
		return "files", name, nil
	}
	return "", "", ErrNotFound
}

// artifactField 读取产物中的字符串字段并去除首尾空白。
func artifactField(artifact subextras.Artifact, key string) string {
	raw, ok := artifact[key]
	if !ok {
		return ""
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

// produceArtifactContent 按资源类型导出产物内容。
func (h *Handler) produceArtifactContent(ctx context.Context, kind, source, platform string) ([]byte, error) {
	switch kind {
	case "files":
		return h.exportRecordContent(ctx, "files", source, "text")
	case "subscriptions":
		return h.exportRecordContent(ctx, "subscriptions", source, artifactTarget(platform))
	case "collection":
		return h.collectionContent(ctx, source, artifactTarget(platform))
	default:
		return nil, ErrInvalid
	}
}

// artifactTarget 将产物平台转换为受支持的导出目标。
func artifactTarget(platform string) string {
	if target, ok := exportTarget("subscriptions", strings.ToLower(strings.TrimSpace(platform))); ok {
		return target
	}
	return "clash"
}

// exportRecordContent 导出资源并读取受限额保护的内容字节。
func (h *Handler) exportRecordContent(ctx context.Context, kind, name, target string) ([]byte, error) {
	record, err := h.store.subStoreGet(kind, name)
	if err != nil {
		return nil, err
	}
	rd, _, err := h.export(ctx, record, target, false, exportFormatLegacy, exportOptions{})
	if err != nil {
		return nil, err
	}
	return readResponseBytes(rd)
}

// collectionContent 汇总组合订阅并渲染为指定目标内容。
func (h *Handler) collectionContent(ctx context.Context, name, target string) ([]byte, error) {
	group, ok := h.groups.Get(name)
	if !ok {
		return nil, ErrNotFound
	}
	nodes, err := h.gather(ctx, group)
	if err != nil {
		return nil, err
	}
	rd, err := h.render(Record{}, nodes, "collection:"+digest(group.Name), target)
	if err != nil {
		return nil, err
	}
	return readResponseBytes(rd)
}

// readResponseBytes 读取并关闭响应体，超限时返回限额错误。
func readResponseBytes(rd types.ResponseData) ([]byte, error) {
	defer closeBody(rd)
	var buf bytes.Buffer
	if err := copyBody(&budgetWriter{dst: &buf, left: MaxDocumentBytes}, rd); err != nil {
		return nil, ErrLimit
	}
	return buf.Bytes(), nil
}

// artifactGistToken 优先使用显式令牌或设置中的 Gist 令牌。
func (h *Handler) artifactGistToken(override string) string {
	if token := strings.TrimSpace(override); token != "" {
		return token
	}
	if raw, ok := h.extras.Settings()["gistToken"]; ok {
		var token string
		if json.Unmarshal(raw, &token) == nil && strings.TrimSpace(token) != "" {
			return strings.TrimSpace(token)
		}
	}
	return h.cfg.GistToken
}

// handleCompatDelete 处理兼容删除的模式校验、归档与删除。
func (h *Handler) handleCompatDelete(w http.ResponseWriter, r *http.Request, kind, name string) {
	mode := r.URL.Query().Get("mode")
	switch mode {
	case "", "permanent":
	case "archive":
		if !h.archiveCompatResource(w, kind, name) {
			return
		}
	default:
		h.subStoreFailure(w, errSubStoreUnsupported)
		return
	}
	record, err := h.store.subStoreDeleteTracked(kind, name, strings.Trim(r.Header.Get("If-Match"), "\""))
	if err != nil {
		h.subStoreFailure(w, err)
		return
	}
	if kind == "subscriptions" {
		h.invalidatePersonalSubscriptions(record.ID)
	}
	h.subStoreSuccess(w, http.StatusOK, nil)
}

// archiveCompatResource 读取原资源并写入归档记录。
func (h *Handler) archiveCompatResource(w http.ResponseWriter, kind, name string) bool {
	record, err := h.store.subStoreGet(kind, name)
	if err != nil {
		h.subStoreFailure(w, err)
		return false
	}
	item, err := json.Marshal(documentFor(record))
	if err != nil {
		h.subStoreFailure(w, ErrInvalid)
		return false
	}
	archiveKind := "sub"
	if kind == "files" {
		archiveKind = "file"
	}
	if _, err = h.extras.AddArchive(archiveKind, record.Spec.Name, item); err != nil {
		h.subStoreFailure(w, ErrInvalid)
		return false
	}
	return true
}
