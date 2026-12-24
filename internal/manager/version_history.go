package manager

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// 版本历史限制压缩后的单项大小、单资源版本数与全局总量，避免磁盘与内存无界增长。
const (
	MaxVersionItemBytes    int64 = 2 << 20
	MaxVersionTotalBytes   int64 = 16 << 20
	MaxVersionsPerResource       = 20
	// maxVersionDocumentBytes 允许版本元数据包装开销，避免最大合法资源因外层字段超限。
	maxVersionDocumentBytes int64 = MaxDocumentBytes + (64 << 10)
)

var versionIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

// VersionMeta 是版本历史的脱敏元数据，不包含配置正文、URL、请求头或凭据。
type VersionMeta struct {
	Version      string    `json:"version"`
	ResourceID   string    `json:"resourceId"`
	Kind         string    `json:"kind"`
	Name         string    `json:"name"`
	Source       string    `json:"source"`
	CreatedAt    time.Time `json:"createdAt"`
	Bytes        int64     `json:"bytes"`
	Current      bool      `json:"current"`
	ConfigDigest string    `json:"-"`
}

type versionEntry struct {
	Version    string    `json:"version"`
	ResourceID string    `json:"resourceId"`
	Kind       string    `json:"kind"`
	CreatedAt  time.Time `json:"createdAt"`
	Record     Record    `json:"record"`
}

type versionFile struct {
	resourceID string
	name       string
	version    string
	size       int64
	mod        time.Time
}

type versionLimitWriter struct {
	dst  io.Writer
	left int64
}

// Write 在写入超过单项版本上限时返回 ErrLimit，避免生成超大压缩文件。
func (w *versionLimitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		return 0, ErrLimit
	}
	n, err := w.dst.Write(p)
	w.left -= int64(n)
	return n, err
}

// sanitizeRecord 仅保留资源配置，剔除分享摘要与位置等运行态字段。
func sanitizeRecord(r Record) Record {
	return Record{
		ID:       r.ID,
		Kind:     r.Kind,
		Spec:     r.Spec,
		SubStore: cloneSubStore(r.SubStore),
	}
}

// configDigest 计算脱敏配置的稳定摘要，用于判断是否需要新增历史版本。
func configDigest(r Record) string {
	b, _ := json.Marshal(sanitizeRecord(r))
	return digest(string(b))
}

// cloneSubStore 深拷贝兼容扩展字段，防止调用方后续修改影响历史数据。
func cloneSubStore(in map[string]json.RawMessage) map[string]json.RawMessage {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(in))
	for key, value := range in {
		out[key] = append(json.RawMessage(nil), value...)
	}
	return out
}

// versionDir 返回指定资源在空间内的版本历史目录。
func (s *Store) versionDir(id string) string {
	return filepath.Join(s.root, "versions", id)
}

// encodeRecord 序列化资源并校验单文档上限。
func encodeRecord(r Record) ([]byte, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxDocumentBytes {
		return nil, ErrLimit
	}
	return data, nil
}

// checkResourceQuotaLocked 检查资源数量与总字节限额，调用方必须持有 Store.mu。
func (s *Store) checkResourceQuotaLocked(id string, incoming int64) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	var used int64
	count := 0
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		used += info.Size()
		count++
	}
	_, oldErr := os.Stat(s.path(id))
	if errors.Is(oldErr, os.ErrNotExist) && count >= MaxResources {
		return ErrLimit
	}
	if used+incoming > s.maxBytes {
		return ErrLimit
	}
	return nil
}

// writeRecordFileLocked 通过临时文件、同步与重命名原子发布资源文档。
func (s *Store) writeRecordFileLocked(id string, data []byte) error {
	f, err := os.CreateTemp(s.dir, ".pending-")
	if err != nil {
		return errors.New("cannot write resource")
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return errors.New("cannot write resource")
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), s.path(id)); err != nil {
		return errors.New("cannot publish resource")
	}
	return nil
}

// stagedVersion 记录尚未提交的版本文件，写入失败时用于精确回滚。
type stagedVersion struct {
	id      string
	version string
}

// historyStage 保存一次资源写入产生的历史版本与需要保护的替换版本。
type historyStage struct {
	staged   []stagedVersion
	current  string
	replaced string
}

// removeStagedVersionsLocked 删除本次失败写入产生的版本文件并清理空目录。
func (s *Store) removeStagedVersionsLocked(staged []stagedVersion) {
	for _, item := range staged {
		s.removeVersionLocked(item.id, item.version)
	}
	for _, item := range staged {
		dir := s.versionDir(item.id)
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			_ = os.Remove(dir)
		}
	}
}

// putWithHistory 原子写入资源并在配置变化时追加版本历史，失败时清理暂存版本。
func (s *Store) putWithHistory(r Record, forceHistory bool) error {
	if err := s.validateTemplateRefLocked(r.Kind, r.Spec); err != nil {
		return err
	}
	data, err := encodeRecord(r)
	if err != nil {
		return err
	}
	if err = s.checkResourceQuotaLocked(r.ID, int64(len(data))); err != nil {
		return err
	}
	stage, err := s.stageHistoryLocked(r, forceHistory)
	if err != nil {
		return err
	}
	if err = s.writeRecordFileLocked(r.ID, data); err != nil {
		s.removeStagedVersionsLocked(stage.staged)
		return err
	}
	s.index[r.ID] = metadataFor(r)
	s.notify()
	if stage.current != "" {
		s.pruneVersionsWithReplacedLocked(r.ID, stage.current, stage.replaced)
	}
	return nil
}

// baselineCreatedAt 选择替换版本时间，保证新版本排在旧快照之前。
func baselineCreatedAt(old Record, now time.Time) time.Time {
	created := old.UpdatedAt.UTC()
	if created.IsZero() || !created.Before(now) {
		return now.Add(-time.Nanosecond)
	}
	return created
}

// ensureBaselineVersionLocked 在当前配置缺少历史快照时补写被替换版本。
func (s *Store) ensureBaselineVersionLocked(old Record, now time.Time) (string, string, error) {
	digestValue := configDigest(old)
	if existing := s.findVersionByDigestLocked(old.ID, digestValue); existing != "" {
		return existing, "", nil
	}
	created, err := s.stageRecordVersionLocked(old, baselineCreatedAt(old, now))
	if err != nil {
		return "", "", err
	}
	return created, created, nil
}

// findVersionByDigestLocked 查找与指定配置摘要一致的最新版本号。
func (s *Store) findVersionByDigestLocked(id, want string) string {
	metas, err := s.listVersionMetasLocked(id)
	if err != nil {
		return ""
	}
	sortVersionMetas(metas)
	for _, meta := range metas {
		if meta.ConfigDigest == want {
			return meta.Version
		}
	}
	return ""
}

// stageRecordVersionLocked 为指定记录创建并落盘一个版本条目。
func (s *Store) stageRecordVersionLocked(r Record, createdAt time.Time) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	version := token[:32]
	entry := versionEntry{
		Version:    version,
		ResourceID: r.ID,
		Kind:       r.Kind,
		CreatedAt:  createdAt,
		Record:     sanitizeRecord(r),
	}
	if err := s.writeVersionLocked(entry); err != nil {
		return "", err
	}
	return version, nil
}

// stageHistoryLocked 写入新版本并按需补写被替换版本，任一失败都回滚暂存文件。
func (s *Store) stageHistoryLocked(r Record, force bool) (historyStage, error) {
	var stage historyStage
	old, err := s.get(r.ID)
	if errors.Is(err, ErrNotFound) {
		version, writeErr := s.stageRecordVersionLocked(r, time.Now().UTC())
		if writeErr != nil {
			return stage, writeErr
		}
		stage.staged = append(stage.staged, stagedVersion{r.ID, version})
		stage.current = version
		return stage, nil
	}
	if err != nil {
		return stage, err
	}
	oldDigest, newDigest := configDigest(old), configDigest(r)
	if !force && oldDigest == newDigest {
		return stage, nil
	}
	now := time.Now().UTC()
	if oldDigest != newDigest {
		replaced, created, baseErr := s.ensureBaselineVersionLocked(old, now)
		if baseErr != nil {
			return stage, baseErr
		}
		stage.replaced = replaced
		if created != "" {
			stage.staged = append(stage.staged, stagedVersion{r.ID, created})
		}
	} else {
		stage.replaced = s.findVersionByDigestLocked(r.ID, oldDigest)
	}
	version, err := s.stageRecordVersionLocked(r, now)
	if err != nil {
		s.removeStagedVersionsLocked(stage.staged)
		return stage, err
	}
	stage.staged = append(stage.staged, stagedVersion{r.ID, version})
	stage.current = version
	return stage, nil
}

// sameConfigLocked 判断资源当前配置是否与新配置一致。
func (s *Store) sameConfigLocked(r Record) (bool, error) {
	old, err := s.get(r.ID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return configDigest(old) == configDigest(r), nil
}

// stageVersionLocked 在配置变化或强制恢复时写入新版本并返回版本号。
func (s *Store) stageVersionLocked(r Record, force bool) (string, error) {
	stage, err := s.stageHistoryLocked(r, force)
	if err != nil {
		return "", err
	}
	return stage.current, nil
}

// ensureVersionDir 创建并收紧版本目录权限为 0700。
func ensureVersionDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	return os.Chmod(dir, 0700)
}

// writeVersionLocked 将版本条目压缩后原子落盘。
func (s *Store) writeVersionLocked(entry versionEntry) error {
	recordData, err := json.Marshal(entry.Record)
	if err != nil {
		return err
	}
	if int64(len(recordData)) > MaxDocumentBytes {
		return ErrLimit
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	if int64(len(data)) > maxVersionDocumentBytes {
		return ErrLimit
	}
	dir := s.versionDir(entry.ResourceID)
	if err := ensureVersionDir(dir); err != nil {
		return err
	}
	return writeCompressedVersion(filepath.Join(dir, entry.Version+".json.gz"), data)
}

// versionWriteError 将压缩写入错误映射为稳定错误类型。
func versionWriteError(err error) error {
	if errors.Is(err, ErrLimit) {
		return ErrLimit
	}
	return errors.New("cannot write version history")
}

// writeCompressedVersion 通过临时文件写入 gzip 压缩内容并限制单项大小。
func writeCompressedVersion(path string, data []byte) error {
	if int64(len(data)) > maxVersionDocumentBytes {
		return ErrLimit
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return errors.New("cannot write version history")
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	limited := &versionLimitWriter{dst: f, left: MaxVersionItemBytes}
	gz := gzip.NewWriter(limited)
	if _, err = gz.Write(data); err != nil {
		return versionWriteError(err)
	}
	if err = gz.Close(); err != nil {
		return versionWriteError(err)
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return errors.New("cannot publish version history")
	}
	return nil
}

// removeVersionLocked 删除尚未成功提交的版本文件。
func (s *Store) removeVersionLocked(id, version string) {
	if !validVersionPath(id, version) {
		return
	}
	_ = os.Remove(filepath.Join(s.versionDir(id), version+".json.gz"))
}

// validVersionPath 校验资源 ID 与版本号格式。
func validVersionPath(id, version string) bool {
	return resourceID.MatchString(id) && versionIDPattern.MatchString(version)
}

// readVersionEntryLocked 读取并校验单个压缩版本条目。
func (s *Store) readVersionEntryLocked(id, version string) (versionEntry, error) {
	raw, err := s.readVersionFileLocked(id, version)
	if err != nil {
		return versionEntry{}, err
	}
	payload, err := readVersionPayload(raw)
	if err != nil {
		return versionEntry{}, err
	}
	entry, err := decodeVersionEntry(payload)
	if err != nil {
		return versionEntry{}, err
	}
	if !validVersionEntry(entry, id, version) {
		return versionEntry{}, ErrInvalid
	}
	return entry, nil
}

// readVersionFileLocked 按单项上限读取版本压缩文件原始字节。
func (s *Store) readVersionFileLocked(id, version string) ([]byte, error) {
	if !validVersionPath(id, version) {
		return nil, ErrNotFound
	}
	f, err := os.Open(filepath.Join(s.versionDir(id), version+".json.gz"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("cannot read version history")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, errors.New("cannot read version history")
	}
	if info.Size() > MaxVersionItemBytes {
		return nil, ErrLimit
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxVersionItemBytes+1))
	if err != nil {
		return nil, errors.New("cannot read version history")
	}
	if int64(len(raw)) > MaxVersionItemBytes {
		return nil, ErrLimit
	}
	return raw, nil
}

// readVersionPayload 校验压缩大小、gzip 完整性与解压后字节上限。
func readVersionPayload(raw []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrInvalid
	}
	payload, readErr := io.ReadAll(io.LimitReader(gz, maxVersionDocumentBytes+1))
	closeErr := gz.Close()
	if int64(len(payload)) > maxVersionDocumentBytes {
		return nil, ErrLimit
	}
	if readErr != nil || closeErr != nil {
		return nil, ErrInvalid
	}
	return payload, nil
}

// decodeVersionEntry 严格解析版本 JSON 并拒绝未知字段或尾随内容。
func decodeVersionEntry(payload []byte) (versionEntry, error) {
	var entry versionEntry
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entry); err != nil {
		return versionEntry{}, ErrInvalid
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return versionEntry{}, ErrInvalid
	}
	return entry, nil
}

// validVersionEntry 校验版本号、资源身份与类型完整性。
func validVersionEntry(entry versionEntry, id, version string) bool {
	if entry.Version != version || entry.ResourceID != id {
		return false
	}
	if entry.Kind != "subscriptions" && entry.Kind != "files" {
		return false
	}
	return entry.Record.ID == id && entry.Record.Kind == entry.Kind
}

// versionMetaLocked 从单个版本文件构造脱敏元数据，损坏文件会被跳过。
func (s *Store) versionMetaLocked(id string, e os.DirEntry) (VersionMeta, bool) {
	if e.IsDir() || !strings.HasSuffix(e.Name(), ".json.gz") {
		return VersionMeta{}, false
	}
	version := strings.TrimSuffix(e.Name(), ".json.gz")
	entry, err := s.readVersionEntryLocked(id, version)
	if err != nil {
		return VersionMeta{}, false
	}
	info, err := e.Info()
	if err != nil {
		return VersionMeta{}, false
	}
	return VersionMeta{
		Version:      version,
		ResourceID:   id,
		Kind:         entry.Kind,
		Name:         entry.Record.Spec.Name,
		Source:       entry.Record.Spec.Source,
		CreatedAt:    entry.CreatedAt,
		Bytes:        info.Size(),
		ConfigDigest: configDigest(entry.Record),
	}, true
}

// listVersionMetasLocked 扫描指定资源目录并返回脱敏元数据。
func (s *Store) listVersionMetasLocked(id string) ([]VersionMeta, error) {
	entries, err := os.ReadDir(s.versionDir(id))
	if errors.Is(err, os.ErrNotExist) {
		return []VersionMeta{}, nil
	}
	if err != nil {
		return nil, err
	}
	metas := make([]VersionMeta, 0, len(entries))
	for _, e := range entries {
		if meta, ok := s.versionMetaLocked(id, e); ok {
			metas = append(metas, meta)
		}
	}
	return metas, nil
}

// sortVersionMetas 按创建时间倒序排列版本元数据。
func sortVersionMetas(metas []VersionMeta) {
	sort.Slice(metas, func(i, j int) bool {
		if !metas[i].CreatedAt.Equal(metas[j].CreatedAt) {
			return metas[i].CreatedAt.After(metas[j].CreatedAt)
		}
		return metas[i].Version > metas[j].Version
	})
}

// markCurrentVersion 将最新且与当前配置一致的版本标记为当前版本。
func markCurrentVersion(metas []VersionMeta, current Record) {
	now := configDigest(current)
	for i := range metas {
		if metas[i].ConfigDigest == now {
			metas[i].Current = true
			return
		}
	}
}

// Versions 列出资源配置的脱敏版本元数据，最新版本在前。
func (s *Store) Versions(kind, id string) ([]VersionMeta, error) {
	metas, _, err := s.VersionsWithRevision(kind, id)
	return metas, err
}

// VersionsWithRevision 在同一读锁内原子返回版本元数据列表与当前资源 revision。
func (s *Store) VersionsWithRevision(kind, id string) ([]VersionMeta, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	current, err := s.get(id)
	if err != nil {
		return nil, "", err
	}
	if current.Kind != kind {
		return nil, "", ErrNotFound
	}
	metas, err := s.listVersionMetasLocked(id)
	if err != nil {
		return nil, "", err
	}
	sortVersionMetas(metas)
	markCurrentVersion(metas, current)
	return metas, revision(current), nil
}

// ensureRestoreNameLocked 校验恢复后的资源名称未与同类其他资源冲突。
func (s *Store) ensureRestoreNameLocked(kind, id, name string) error {
	for other, meta := range s.index {
		if other != id && meta.Summary.Kind == kind && meta.Summary.Name == name {
			return fmt.Errorf("%w: resource name already exists", ErrInvalid)
		}
	}
	return nil
}

// restoreCandidateLocked 校验版本、资源存在性与 If-Match，构造待恢复记录。
func (s *Store) restoreCandidateLocked(kind, id, version, expected string) (Record, error) {
	current, err := s.get(id)
	if err != nil {
		return Record{}, err
	}
	if current.Kind != kind {
		return Record{}, ErrNotFound
	}
	if expected == "" || expected != revision(current) {
		return Record{}, ErrConflict
	}
	entry, err := s.readVersionEntryLocked(id, version)
	if err != nil {
		return Record{}, err
	}
	if entry.Kind != kind {
		return Record{}, ErrInvalid
	}
	next := current
	next.Spec = entry.Record.Spec
	next.SubStore = cloneSubStore(entry.Record.SubStore)
	next.UpdatedAt = time.Now().UTC()
	if err = ValidateSpec(kind, next.Spec); err != nil {
		return Record{}, err
	}
	if err = s.ensureRestoreNameLocked(kind, id, next.Spec.Name); err != nil {
		return Record{}, err
	}
	return next, nil
}

// RestoreVersion 按 If-Match 校验恢复指定历史版本，并通过正常写入路径产生新版本。
func (s *Store) RestoreVersion(kind, id, version, expected string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := s.restoreCandidateLocked(kind, id, version, expected)
	if err != nil {
		return Record{}, err
	}
	next.TemplateDigest = s.templateTokenForRecordLocked(next)
	if err = s.putWithHistory(next, true); err != nil {
		return Record{}, err
	}
	return next, nil
}

// removeResourceHistoryLocked 在删除资源时移除其全部版本历史。
func (s *Store) removeResourceHistoryLocked(id string) {
	if !resourceID.MatchString(id) {
		return
	}
	_ = os.RemoveAll(s.versionDir(id))
}

// cleanupVersionHistory 在启动时清理版本目录中的未完成临时文件并收紧权限。
func (s *Store) cleanupVersionHistory() {
	root := filepath.Join(s.root, "versions")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	_ = os.Chmod(root, 0700)
	for _, d := range entries {
		if !d.IsDir() || !resourceID.MatchString(d.Name()) {
			continue
		}
		if _, ok := s.index[d.Name()]; !ok {
			_ = os.RemoveAll(filepath.Join(root, d.Name()))
			continue
		}
		s.cleanupVersionDir(filepath.Join(root, d.Name()))
	}
}

// cleanupVersionDir 清理单个资源版本目录中的临时文件。
func (s *Store) cleanupVersionDir(dir string) {
	_ = os.Chmod(dir, 0700)
	files, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), ".pending-") {
			_ = os.Remove(filepath.Join(dir, f.Name()))
		}
	}
}

// scanResourceVersionsLocked 扫描单个资源目录下的版本文件，并清理残留临时文件。
func (s *Store) scanResourceVersionsLocked(id string) []versionFile {
	dir := s.versionDir(id)
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []versionFile
	for _, f := range files {
		if strings.HasPrefix(f.Name(), ".pending-") {
			_ = os.Remove(filepath.Join(dir, f.Name()))
			continue
		}
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json.gz") {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		out = append(out, versionFile{
			resourceID: id,
			name:       f.Name(),
			version:    strings.TrimSuffix(f.Name(), ".json.gz"),
			size:       info.Size(),
			mod:        info.ModTime(),
		})
	}
	return out
}

// scanVersionFilesLocked 扫描空间内全部版本文件，不读取文件内容。
func (s *Store) scanVersionFilesLocked() []versionFile {
	root := filepath.Join(s.root, "versions")
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []versionFile
	for _, d := range dirs {
		if !d.IsDir() || !resourceID.MatchString(d.Name()) {
			continue
		}
		out = append(out, s.scanResourceVersionsLocked(d.Name())...)
	}
	return out
}

// protectedVersion 判断版本文件是否为刚写入且必须保留的版本。
func protectedVersion(f versionFile, keepID, keepVersion string) bool {
	return f.resourceID == keepID && f.version == keepVersion
}

// sortVersionFilesOldest 按修改时间从旧到新排序版本文件。
func sortVersionFilesOldest(files []versionFile) {
	sort.Slice(files, func(i, j int) bool {
		if !files[i].mod.Equal(files[j].mod) {
			return files[i].mod.Before(files[j].mod)
		}
		return files[i].name < files[j].name
	})
}

// trimResourceVersionsLocked 将单资源版本数裁剪到上限并保留刚写入版本。
func (s *Store) trimResourceVersionsLocked(id, keepID, keepVersion string) {
	protected := map[string]bool{}
	if id == keepID && keepVersion != "" {
		protected[keepVersion] = true
	}
	s.trimResourceVersionsProtectedLocked(id, protected)
}

// trimResourceVersionsProtectedLocked 按数量裁剪单资源历史并跳过受保护版本。
func (s *Store) trimResourceVersionsProtectedLocked(id string, protected map[string]bool) {
	files := s.scanResourceVersionsLocked(id)
	if len(files) <= MaxVersionsPerResource {
		return
	}
	sortVersionFilesOldest(files)
	remaining := len(files)
	for _, f := range files {
		if remaining <= MaxVersionsPerResource {
			return
		}
		if protected[f.version] {
			continue
		}
		if os.Remove(filepath.Join(s.versionDir(id), f.name)) == nil {
			remaining--
		}
	}
}

// pruneResourceVersionsLocked 对每个资源执行按数量裁剪。
func (s *Store) pruneResourceVersionsLocked(keepID, keepVersion string) {
	protected := map[string]map[string]bool{}
	if keepID != "" && keepVersion != "" {
		protected[keepID] = map[string]bool{keepVersion: true}
	}
	s.pruneResourceVersionsProtectedLocked(protected)
}

// pruneResourceVersionsProtectedLocked 按资源保护表裁剪全部资源版本数量。
func (s *Store) pruneResourceVersionsProtectedLocked(protected map[string]map[string]bool) {
	root := filepath.Join(s.root, "versions")
	dirs, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, d := range dirs {
		if !d.IsDir() || !resourceID.MatchString(d.Name()) {
			continue
		}
		s.trimResourceVersionsProtectedLocked(d.Name(), protected[d.Name()])
	}
}

// pruneTotalVersionsLocked 在全局总量超限时删除最旧版本，保留刚写入版本。
func (s *Store) pruneTotalVersionsLocked(keepID, keepVersion string) {
	protected := map[string]map[string]bool{}
	if keepID != "" && keepVersion != "" {
		protected[keepID] = map[string]bool{keepVersion: true}
	}
	s.pruneTotalVersionsProtectedLocked(protected)
}

// pruneTotalVersionsProtectedLocked 在全局总量超限时跳过受保护版本并删除最旧版本。
func (s *Store) pruneTotalVersionsProtectedLocked(protected map[string]map[string]bool) {
	files := s.scanVersionFilesLocked()
	var total int64
	for _, f := range files {
		total += f.size
	}
	if total <= MaxVersionTotalBytes {
		return
	}
	sortVersionFilesOldest(files)
	for _, f := range files {
		if total <= MaxVersionTotalBytes {
			return
		}
		if protected[f.resourceID][f.version] {
			continue
		}
		if os.Remove(filepath.Join(s.versionDir(f.resourceID), f.name)) == nil {
			total -= f.size
		}
	}
}

// pruneVersionsLocked 在成功发布资源后执行有界的版本清理。
func (s *Store) pruneVersionsLocked(keepID, keepVersion string) {
	protected := map[string]map[string]bool{}
	if keepID != "" && keepVersion != "" {
		protected[keepID] = map[string]bool{keepVersion: true}
	}
	s.pruneVersionsProtectedLocked(protected)
}

// pruneVersionsWithReplacedLocked 清理时同时保护新快照与被替换版本。
func (s *Store) pruneVersionsWithReplacedLocked(keepID, keepVersion, replacedVersion string) {
	protected := map[string]map[string]bool{}
	if keepID != "" && keepVersion != "" {
		versions := map[string]bool{keepVersion: true}
		if replacedVersion != "" {
			versions[replacedVersion] = true
		}
		protected[keepID] = versions
	}
	s.pruneVersionsProtectedLocked(protected)
}

// pruneVersionsProtectedLocked 统一执行按资源数量与全局总量裁剪。
func (s *Store) pruneVersionsProtectedLocked(protected map[string]map[string]bool) {
	s.pruneResourceVersionsProtectedLocked(protected)
	s.pruneTotalVersionsProtectedLocked(protected)
}

// pruneOrphanHistoryLocked 在批量替换后清理已不存在资源的版本历史。
func (s *Store) pruneOrphanHistoryLocked() {
	root := filepath.Join(s.root, "versions")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, d := range entries {
		if !d.IsDir() || !resourceID.MatchString(d.Name()) {
			continue
		}
		if _, ok := s.index[d.Name()]; !ok {
			_ = os.RemoveAll(filepath.Join(root, d.Name()))
		}
	}
}
