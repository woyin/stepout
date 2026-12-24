package manager

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 审计日志的容量、持久化与锁分片常量。
const (
	auditLimit        = 200
	auditMaxFileBytes = 256 << 10
	auditDirName      = "audit"
	auditFileName     = "operations.json"
	auditVersion      = 1
	auditLockStripes  = 32
)

// 审计操作白名单固定中文动作名。
const (
	auditActionSubCreate      = "新建订阅"
	auditActionSubUpdate      = "更新订阅"
	auditActionSubDelete      = "删除订阅"
	auditActionSubReplace     = "批量替换订阅"
	auditActionSubRefresh     = "刷新订阅"
	auditActionSubShare       = "管理订阅分享"
	auditActionFileCreate     = "新建文件"
	auditActionFileUpdate     = "更新文件"
	auditActionFileDelete     = "删除文件"
	auditActionFileReplace    = "批量替换文件"
	auditActionFileRefresh    = "刷新文件"
	auditActionFileShare      = "管理文件分享"
	auditActionColCreate      = "新建组合订阅"
	auditActionColUpdate      = "更新组合订阅"
	auditActionColDelete      = "删除组合订阅"
	auditActionColReplace     = "批量替换组合订阅"
	auditActionTokenIssue     = "签发分享令牌"
	auditActionTokenRevoke    = "撤销分享令牌"
	auditActionArtCreate      = "新建扩展产物"
	auditActionArtUpdate      = "更新扩展产物"
	auditActionArtDelete      = "删除扩展产物"
	auditActionArtReplace     = "批量替换扩展产物"
	auditActionSettings       = "更新扩展设置"
	auditActionArchiveDel     = "删除归档记录"
	auditActionGistBackup     = "Gist 备份"
	auditActionGistRestore    = "Gist 恢复"
	auditActionGistPublish    = "Gist 发布"
	auditActionNotify         = "更新通知配置"
	auditActionDeviceIssue    = "签发设备令牌"
	auditActionDeviceRevoke   = "撤销设备令牌"
	auditActionBackupCreate   = "生成备份快照"
	auditActionRestore        = "恢复备份快照"
	auditActionVersionRestore = "恢复历史版本"
	auditActionGeneric        = "写操作"
)

// 审计参与者固定取值。
const (
	auditActorAdmin      = "admin"
	auditActorAutomation = "automation"
)

// errAuditCorrupt 表示审计文件超出容量或无法解析，记录时忽略即可。
var errAuditCorrupt = errors.New("audit log is unreadable or exceeds limit")

// auditEntry 是单条脱敏写操作审计记录，不包含路径、内容、资源名、IP 或令牌。
type auditEntry struct {
	At     string `json:"at"`
	Method string `json:"method"`
	Action string `json:"action"`
	Status int    `json:"status"`
	Actor  string `json:"actor"`
}

// auditFile 是审计日志的磁盘结构。
type auditFile struct {
	Version int          `json:"version"`
	Items   []auditEntry `json:"items"`
}

// auditStore 以文件路径定位单个空间的审计日志，不缓存正文以天然支持重启载入。
type auditStore struct {
	dir  string
	path string
}

// auditStripeLocks 按路径分片的有界轻量锁，保证并发读写的原子性。
var auditStripeLocks [auditLockStripes]sync.Mutex

// auditActions 是允许落盘与输出的固定中文动作白名单。
var auditActions = map[string]struct{}{
	auditActionSubCreate: {}, auditActionSubUpdate: {}, auditActionSubDelete: {},
	auditActionSubReplace: {}, auditActionSubRefresh: {}, auditActionSubShare: {},
	auditActionFileCreate: {}, auditActionFileUpdate: {}, auditActionFileDelete: {},
	auditActionFileReplace: {}, auditActionFileRefresh: {}, auditActionFileShare: {},
	auditActionColCreate: {}, auditActionColUpdate: {}, auditActionColDelete: {}, auditActionColReplace: {},
	auditActionTokenIssue: {}, auditActionTokenRevoke: {},
	auditActionArtCreate: {}, auditActionArtUpdate: {}, auditActionArtDelete: {}, auditActionArtReplace: {},
	auditActionSettings: {}, auditActionArchiveDel: {},
	auditActionGistBackup: {}, auditActionGistRestore: {}, auditActionGistPublish: {},
	auditActionNotify: {}, auditActionDeviceIssue: {}, auditActionDeviceRevoke: {},
	auditActionBackupCreate: {}, auditActionRestore: {}, auditActionVersionRestore: {},
	auditActionGeneric: {},
}

// auditStoreFor 构造指定数据目录对应的审计存储句柄。
func auditStoreFor(dataDir string) *auditStore {
	dir := filepath.Join(dataDir, auditDirName)
	return &auditStore{dir: dir, path: filepath.Join(dir, auditFileName)}
}

// auditLockFor 返回审计路径对应的分片锁。
func auditLockFor(path string) *sync.Mutex {
	sum := sha256.Sum256([]byte(path))
	return &auditStripeLocks[int(sum[0])%auditLockStripes]
}

// auditActionAllowed 判断动作名是否在白名单内。
func auditActionAllowed(action string) bool {
	_, ok := auditActions[action]
	return ok
}

// auditWriteMethod 判断方法是否属于需要审计的写操作。
func auditWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// auditSkipPath 判断路径是否属于不记录的读预检或审计自身入口。
func auditSkipPath(trimmed string) bool {
	return trimmed == "restore/preview" || trimmed == "config-check" || trimmed == "audit"
}

// auditActionFor 根据方法与非敏感路径分类生成白名单动作，不保存原始路径。
func auditActionFor(method, path string) (string, bool) {
	if !auditWriteMethod(method) || !strings.HasPrefix(path, "/api/v1/") {
		return "", false
	}
	trimmed := strings.TrimPrefix(path, "/api/v1/")
	if auditSkipPath(trimmed) {
		return "", false
	}
	parts := strings.Split(strings.Trim(trimmed, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return "", false
	}
	action := auditActionByRoute(method, parts)
	if action == "" {
		action = auditActionGeneric
	}
	return action, true
}

// auditActionByRoute 将路由首段分派到资源类或扩展类动作映射。
func auditActionByRoute(method string, parts []string) string {
	if action := auditResourceRoute(method, parts); action != "" {
		return action
	}
	if action := auditDataRoute(method, parts); action != "" {
		return action
	}
	return auditSystemRoute(method, parts)
}

// auditResourceRoute 映射订阅与文件资源的写操作动作。
func auditResourceRoute(method string, parts []string) string {
	switch parts[0] {
	case "subscriptions":
		return auditResourceAction(method, parts, true)
	case "files":
		return auditResourceAction(method, parts, false)
	}
	return ""
}

// auditResourceAction 按资源类型与路径深度映射新建、更新、删除、刷新、分享与版本恢复动作。
func auditResourceAction(method string, parts []string, subscription bool) string {
	if len(parts) == 1 {
		return auditResourceCollectionAction(method, subscription)
	}
	if len(parts) == 2 {
		return auditResourceItemAction(method, subscription)
	}
	return auditResourceSubAction(method, parts, subscription)
}

// auditResourceCollectionAction 映射集合级新建与全量替换动作。
func auditResourceCollectionAction(method string, subscription bool) string {
	if method == http.MethodPost {
		if subscription {
			return auditActionSubCreate
		}
		return auditActionFileCreate
	}
	if method == http.MethodPut {
		if subscription {
			return auditActionSubReplace
		}
		return auditActionFileReplace
	}
	return ""
}

// auditResourceItemAction 映射单项更新与删除动作。
func auditResourceItemAction(method string, subscription bool) string {
	switch method {
	case http.MethodPut, http.MethodPatch:
		if subscription {
			return auditActionSubUpdate
		}
		return auditActionFileUpdate
	case http.MethodDelete:
		if subscription {
			return auditActionSubDelete
		}
		return auditActionFileDelete
	}
	return ""
}

// auditResourceSubAction 映射刷新、分享与历史版本恢复子路径动作。
func auditResourceSubAction(method string, parts []string, subscription bool) string {
	if len(parts) == 3 {
		return auditResourceChildAction(method, parts[2], subscription)
	}
	if len(parts) == 5 && parts[2] == "versions" && parts[4] == "restore" && method == http.MethodPost {
		return auditActionVersionRestore
	}
	return ""
}

// auditResourceChildAction 映射资源下的刷新与分享子动作。
func auditResourceChildAction(method, child string, subscription bool) string {
	switch child {
	case "refresh":
		if method == http.MethodPost {
			if subscription {
				return auditActionSubRefresh
			}
			return auditActionFileRefresh
		}
	case "share":
		if method == http.MethodPost || method == http.MethodDelete {
			if subscription {
				return auditActionSubShare
			}
			return auditActionFileShare
		}
	}
	return ""
}

// auditDataRoute 映射组合、令牌与扩展数据的写操作动作。
func auditDataRoute(method string, parts []string) string {
	switch parts[0] {
	case "collections", "collection":
		return auditCollectionRoute(method, parts)
	case "tokens", "token":
		return auditTokenAction(method, parts)
	}
	return auditExtrasRoute(method, parts)
}

// auditCollectionRoute 区分组合订阅集合级与单项写操作。
func auditCollectionRoute(method string, parts []string) string {
	if parts[0] == "collections" {
		return auditCollectionCollectionAction(method)
	}
	return auditCollectionItemAction(method, parts)
}

// auditExtrasRoute 映射产物、设置与归档写操作。
func auditExtrasRoute(method string, parts []string) string {
	switch parts[0] {
	case "artifacts":
		return auditArtifactCollectionAction(method)
	case "artifact":
		return auditArtifactItemAction(method, parts)
	}
	return auditSettingsRoute(method, parts)
}

// auditSettingsRoute 映射扩展设置与归档删除写操作。
func auditSettingsRoute(method string, parts []string) string {
	switch parts[0] {
	case "settings":
		if method == http.MethodPatch {
			return auditActionSettings
		}
	case "archives":
		if len(parts) >= 2 && method == http.MethodDelete {
			return auditActionArchiveDel
		}
	}
	return ""
}

// auditCollectionCollectionAction 映射组合订阅集合级写操作。
func auditCollectionCollectionAction(method string) string {
	if method == http.MethodPost {
		return auditActionColCreate
	}
	if method == http.MethodPut {
		return auditActionColReplace
	}
	return ""
}

// auditCollectionItemAction 映射单个组合订阅更新与删除。
func auditCollectionItemAction(method string, parts []string) string {
	if len(parts) != 2 {
		return ""
	}
	if method == http.MethodPatch {
		return auditActionColUpdate
	}
	if method == http.MethodDelete {
		return auditActionColDelete
	}
	return ""
}

// auditTokenAction 映射分享令牌签发与撤销。
func auditTokenAction(method string, parts []string) string {
	if parts[0] == "token" && len(parts) == 1 && method == http.MethodPost {
		return auditActionTokenIssue
	}
	if len(parts) == 2 && method == http.MethodDelete {
		return auditActionTokenRevoke
	}
	return ""
}

// auditArtifactCollectionAction 映射扩展产物集合级写操作。
func auditArtifactCollectionAction(method string) string {
	if method == http.MethodPost {
		return auditActionArtCreate
	}
	if method == http.MethodPut {
		return auditActionArtReplace
	}
	return ""
}

// auditArtifactItemAction 映射单个扩展产物更新与删除。
func auditArtifactItemAction(method string, parts []string) string {
	if len(parts) != 2 {
		return ""
	}
	if method == http.MethodPatch {
		return auditActionArtUpdate
	}
	if method == http.MethodDelete {
		return auditActionArtDelete
	}
	return ""
}

// auditSystemRoute 映射 Gist、通知、设备、备份与恢复写操作动作。
func auditSystemRoute(method string, parts []string) string {
	switch parts[0] {
	case "gist":
		return auditGistAction(method, parts)
	case "notifications":
		if method == http.MethodPatch {
			return auditActionNotify
		}
	}
	return auditBackupRoute(method, parts)
}

// auditBackupRoute 映射设备、备份与恢复写操作动作。
func auditBackupRoute(method string, parts []string) string {
	switch parts[0] {
	case "health-devices":
		return auditDeviceAction(method, parts)
	case "backups":
		if len(parts) == 1 && method == http.MethodPost {
			return auditActionBackupCreate
		}
	case "restore":
		if len(parts) == 1 && method == http.MethodPost {
			return auditActionRestore
		}
	}
	return ""
}

// auditGistAction 映射 Gist 备份、恢复与发布动作。
func auditGistAction(method string, parts []string) string {
	if method != http.MethodPost || len(parts) != 2 {
		return ""
	}
	switch parts[1] {
	case "backup":
		return auditActionGistBackup
	case "restore":
		return auditActionGistRestore
	case "publish":
		return auditActionGistPublish
	}
	return ""
}

// auditDeviceAction 映射设备令牌签发与撤销动作。
func auditDeviceAction(method string, parts []string) string {
	if len(parts) == 1 && method == http.MethodPost {
		return auditActionDeviceIssue
	}
	if len(parts) == 2 && method == http.MethodDelete {
		return auditActionDeviceRevoke
	}
	return ""
}

// auditSanitizeEntry 校验并规范化磁盘载入的审计条目，非法条目直接丢弃。
func auditSanitizeEntry(item auditEntry) (auditEntry, bool) {
	if _, err := time.Parse(time.RFC3339, item.At); err != nil {
		return auditEntry{}, false
	}
	if !auditWriteMethod(item.Method) || !auditActionAllowed(item.Action) {
		return auditEntry{}, false
	}
	if item.Status < 100 || item.Status > 599 {
		return auditEntry{}, false
	}
	if item.Actor != auditActorAdmin && item.Actor != auditActorAutomation {
		return auditEntry{}, false
	}
	return item, true
}

// loadLocked 在锁内读取并校验审计文件，不存在时返回空集合。
func (s *auditStore) loadLocked() ([]auditEntry, error) {
	f, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, auditMaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > auditMaxFileBytes {
		return nil, errAuditCorrupt
	}
	var file auditFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	entries := make([]auditEntry, 0, len(file.Items))
	for _, item := range file.Items {
		if clean, ok := auditSanitizeEntry(item); ok {
			entries = append(entries, clean)
		}
	}
	if len(entries) > auditLimit {
		entries = entries[len(entries)-auditLimit:]
	}
	return entries, nil
}

// persistLocked 以 0600 临时文件加原子替换方式持久化有界审计日志。
func (s *auditStore) persistLocked(entries []auditEntry) error {
	if len(entries) > auditLimit {
		entries = entries[len(entries)-auditLimit:]
	}
	data, err := json.Marshal(auditFile{Version: auditVersion, Items: entries})
	if err != nil {
		return err
	}
	if len(data) > auditMaxFileBytes {
		return errAuditCorrupt
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	return writeAuditFile(s.dir, s.path, data)
}

// writeAuditFile 在指定目录创建 0600 临时文件并原子替换目标文件。
func writeAuditFile(dir, path string, data []byte) error {
	tmp, err := os.CreateTemp(dir, ".audit-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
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
	return os.Rename(name, path)
}

// record 追加单条脱敏审计记录并维持最近 200 条上限，失败由调用方忽略。
func (s *auditStore) record(action, method string, status int, actor string) error {
	if actor != auditActorAdmin && actor != auditActorAutomation {
		actor = auditActorAdmin
	}
	if !auditActionAllowed(action) {
		action = auditActionGeneric
	}
	entry := auditEntry{
		At:     time.Now().UTC().Format(time.RFC3339),
		Method: method,
		Action: action,
		Status: status,
		Actor:  actor,
	}
	lock := auditLockFor(s.path)
	lock.Lock()
	defer lock.Unlock()
	entries, err := s.loadLocked()
	if err != nil {
		entries = nil
	}
	entries = append(entries, entry)
	if len(entries) > auditLimit {
		entries = entries[len(entries)-auditLimit:]
	}
	return s.persistLocked(entries)
}

// list 返回新到旧排序的审计记录快照，读取失败时返回空数组。
func (s *auditStore) list() []auditEntry {
	lock := auditLockFor(s.path)
	lock.Lock()
	defer lock.Unlock()
	entries, err := s.loadLocked()
	if err != nil {
		entries = nil
	}
	out := make([]auditEntry, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		out = append(out, entries[i])
	}
	return out
}

// auditStatusWriter 记录响应状态码并保留底层 ResponseWriter 的 Unwrap 能力。
type auditStatusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

// WriteHeader 记录首次写入的状态码并透传底层写入器。
func (w *auditStatusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

// Write 在未显式写状态码时按 200 记录并透传底层写入器。
func (w *auditStatusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.status = http.StatusOK
		w.wrote = true
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap 暴露底层 ResponseWriter 以保留 ResponseController 等流式能力。
func (w *auditStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// recordAuditWrite 将已鉴权写操作记录到当前空间审计日志，失败不影响响应。
func (h *Handler) recordAuditWrite(r *http.Request, action string, status int) {
	actor := auditActorAdmin
	if scopedAutomation(r.Context()) {
		actor = auditActorAutomation
	}
	_ = auditStoreFor(h.cfg.DataDir).record(action, r.Method, status, actor)
}

// auditAPI 仅允许管理员读取当前空间审计记录，返回裸 JSON 对象。
func (h *Handler) auditAPI(w http.ResponseWriter, r *http.Request) {
	if scopedAutomation(r.Context()) {
		h.error(w, http.StatusForbidden, "admin access required")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		h.method(w)
		return
	}
	items := auditStoreFor(h.cfg.DataDir).list()
	h.json(w, http.StatusOK, struct {
		Items []auditEntry `json:"items"`
	}{Items: items})
}
