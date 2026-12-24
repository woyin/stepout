// Package subextras 实现 Sub-Store 兼容的扩展数据持久化存储。
package subextras

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	fileName     = "subextras.json"
	maxFileSize  = 8 * 1024 * 1024
	dirPerm      = 0o700
	filePerm     = 0o600
	maxNameBytes = 256
)

// Artifact 表示一个扩展产物，按 name 字段唯一。
type Artifact map[string]json.RawMessage

// Archive 表示一条归档记录。
type Archive struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Name       string          `json:"name"`
	ArchivedAt string          `json:"archivedAt"`
	Item       json.RawMessage `json:"item"`
}

// Store 是并发安全的扩展数据存储。
type Store struct {
	dir string
	mu  sync.RWMutex
	st  state
}

// state 是 Store 在内存中的完整状态。
type state struct {
	artifacts []Artifact
	settings  map[string]json.RawMessage
	archives  []Archive
}

// persisted 是落盘 JSON 的结构。
type persisted struct {
	Artifacts []Artifact                 `json:"artifacts"`
	Settings  map[string]json.RawMessage `json:"settings"`
	Archives  []Archive                  `json:"archives"`
}

// Open 打开或初始化目录中的扩展数据存储。
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("数据目录不能为空")
	}
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", err)
	}
	if err := os.Chmod(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("设置数据目录权限失败: %w", err)
	}
	st, exists, err := loadState(dir)
	if err != nil {
		return nil, err
	}
	if !exists {
		if err := persistState(dir, st); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir, st: st}, nil
}

// emptyState 返回空状态。
func emptyState() state {
	return state{
		artifacts: []Artifact{},
		settings:  map[string]json.RawMessage{},
		archives:  []Archive{},
	}
}

// loadState 从磁盘读取状态，不存在时返回空状态。
func loadState(dir string) (state, bool, error) {
	path := filepath.Join(dir, fileName)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return emptyState(), false, nil
		}
		return state{}, false, fmt.Errorf("打开数据文件失败: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return state{}, false, fmt.Errorf("读取数据文件信息失败: %w", err)
	}
	if info.Size() > maxFileSize {
		return state{}, false, errors.New("数据文件超过 8 MiB 限制")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return state{}, false, fmt.Errorf("读取数据文件失败: %w", err)
	}
	if len(data) > maxFileSize {
		return state{}, false, errors.New("数据文件超过 8 MiB 限制")
	}
	st, err := decodeState(data)
	if err != nil {
		return state{}, false, err
	}
	return st, true, nil
}

// decodeState 解析并校验落盘数据。
func decodeState(data []byte) (state, error) {
	var p persisted
	if err := json.Unmarshal(data, &p); err != nil {
		return state{}, fmt.Errorf("解析数据文件失败: %w", err)
	}
	st := state{artifacts: p.Artifacts, settings: p.Settings, archives: p.Archives}
	normalizeState(&st)
	if err := validateState(&st); err != nil {
		return state{}, err
	}
	return st, nil
}

// normalizeState 将 nil 集合规范化为空集合。
func normalizeState(st *state) {
	if st.artifacts == nil {
		st.artifacts = []Artifact{}
	}
	if st.settings == nil {
		st.settings = map[string]json.RawMessage{}
	}
	if st.archives == nil {
		st.archives = []Archive{}
	}
}

// validateState 校验完整状态。
func validateState(st *state) error {
	if err := validateArtifactListState(st.artifacts); err != nil {
		return err
	}
	if err := validateSettings(st.settings); err != nil {
		return err
	}
	return validateArchiveListState(st.archives)
}

// validateArtifactListState 校验状态中的产物列表。
func validateArtifactListState(list []Artifact) error {
	seen := make(map[string]bool, len(list))
	for _, a := range list {
		name, err := validateArtifact(a)
		if err != nil {
			return err
		}
		if seen[name] {
			return fmt.Errorf("产物名称重复: %q", name)
		}
		seen[name] = true
	}
	return nil
}

// validateArchiveListState 校验状态中的归档列表。
func validateArchiveListState(list []Archive) error {
	seen := make(map[string]bool, len(list))
	for _, a := range list {
		if err := validateArchive(a); err != nil {
			return err
		}
		if seen[a.ID] {
			return fmt.Errorf("归档 ID 重复: %q", a.ID)
		}
		seen[a.ID] = true
	}
	return nil
}

// encodeState 将状态编码为 JSON 并检查大小限制。
func encodeState(st state) ([]byte, error) {
	p := persisted{Artifacts: st.artifacts, Settings: st.settings, Archives: st.archives}
	data, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("编码数据失败: %w", err)
	}
	if len(data) > maxFileSize {
		return nil, errors.New("序列化数据超过 8 MiB 限制")
	}
	return data, nil
}

// persistState 将状态原子写入磁盘。
func persistState(dir string, st state) error {
	data, err := encodeState(st)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, fileName), data)
}

// writeAtomic 通过临时文件加改名实现原子写入。
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".subextras-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := writeTemp(tmp, data); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换数据文件失败: %w", err)
	}
	cleanup = false
	return nil
}

// writeTemp 写入、同步并关闭临时文件。
func writeTemp(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("写入临时文件失败: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("同步临时文件失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("关闭临时文件失败: %w", err)
	}
	return nil
}

// validName 校验名称长度在 1-256 字节之间且不含控制字符。
func validName(name string) bool {
	if len(name) < 1 || len(name) > maxNameBytes {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// parseName 从 JSON 原始值中解析并校验名称。
func parseName(raw json.RawMessage) (string, error) {
	var name string
	if len(raw) == 0 || json.Unmarshal(raw, &name) != nil {
		return "", errors.New("name 字段必须是字符串")
	}
	if !validName(name) {
		return "", errors.New("name 长度必须为 1-256 字节且不含控制字符")
	}
	return name, nil
}

// validateJSONValue 校验单个 JSON 原始值合法。
func validateJSONValue(raw json.RawMessage) error {
	if len(raw) == 0 || !json.Valid(raw) {
		return errors.New("JSON 值无效")
	}
	return nil
}

// validateArtifact 校验产物并返回其名称。
func validateArtifact(a Artifact) (string, error) {
	if a == nil {
		return "", errors.New("产物不能为空")
	}
	raw, ok := a["name"]
	if !ok {
		return "", errors.New("产物缺少 name 字段")
	}
	name, err := parseName(raw)
	if err != nil {
		return "", err
	}
	for k, v := range a {
		if err := validateJSONValue(v); err != nil {
			return "", fmt.Errorf("产物字段 %q 无效", k)
		}
	}
	return name, nil
}

// validateSettings 校验设置映射中的每个值。
func validateSettings(settings map[string]json.RawMessage) error {
	for k, v := range settings {
		if err := validateJSONValue(v); err != nil {
			return fmt.Errorf("设置字段 %q 无效", k)
		}
	}
	return nil
}

// validateArchive 校验归档记录字段。
func validateArchive(a Archive) error {
	if a.ID == "" {
		return errors.New("归档 ID 不能为空")
	}
	if a.ArchivedAt == "" {
		return errors.New("归档时间不能为空")
	}
	if !validName(a.Kind) {
		return errors.New("归档 kind 无效")
	}
	if !validName(a.Name) {
		return errors.New("归档 name 无效")
	}
	if err := validateJSONValue(a.Item); err != nil {
		return errors.New("归档 item 无效")
	}
	return nil
}

// parsePatch 解析补丁 JSON 对象。
func parsePatch(raw json.RawMessage) (map[string]json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("补丁必须是 JSON 对象")
	}
	var patch map[string]json.RawMessage
	if err := json.Unmarshal(raw, &patch); err != nil {
		return nil, fmt.Errorf("解析补丁失败: %w", err)
	}
	if patch == nil {
		return nil, errors.New("补丁必须是 JSON 对象")
	}
	if err := validateSettings(patch); err != nil {
		return nil, err
	}
	return patch, nil
}

// cloneArtifact 深拷贝单个产物。
func cloneArtifact(a Artifact) Artifact {
	out := make(Artifact, len(a))
	for k, v := range a {
		out[k] = append(json.RawMessage(nil), v...)
	}
	return out
}

// cloneArtifacts 深拷贝产物列表。
func cloneArtifacts(list []Artifact) []Artifact {
	out := make([]Artifact, len(list))
	for i, a := range list {
		out[i] = cloneArtifact(a)
	}
	return out
}

// cloneSettings 深拷贝设置映射。
func cloneSettings(m map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(m))
	for k, v := range m {
		out[k] = append(json.RawMessage(nil), v...)
	}
	return out
}

// cloneArchive 深拷贝单条归档。
func cloneArchive(a Archive) Archive {
	a.Item = append(json.RawMessage(nil), a.Item...)
	return a
}

// cloneArchives 深拷贝归档列表。
func cloneArchives(list []Archive) []Archive {
	out := make([]Archive, len(list))
	for i, a := range list {
		out[i] = cloneArchive(a)
	}
	return out
}

// cloneState 深拷贝完整状态。
func cloneState(st state) state {
	return state{
		artifacts: cloneArtifacts(st.artifacts),
		settings:  cloneSettings(st.settings),
		archives:  cloneArchives(st.archives),
	}
}

// artifactName 读取已校验产物的名称。
func artifactName(a Artifact) string {
	var name string
	_ = json.Unmarshal(a["name"], &name)
	return name
}

// findArtifactIndex 按名称查找产物下标，未找到返回 -1。
func findArtifactIndex(list []Artifact, name string) int {
	for i, a := range list {
		if artifactName(a) == name {
			return i
		}
	}
	return -1
}

// findArchiveIndex 按 ID 查找归档下标，未找到返回 -1。
func findArchiveIndex(list []Archive, id string) int {
	for i, a := range list {
		if a.ID == id {
			return i
		}
	}
	return -1
}

// Artifacts 返回全部产物的深拷贝列表。
func (s *Store) Artifacts() []Artifact {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneArtifacts(s.st.artifacts)
}

// GetArtifact 按名称获取产物。
func (s *Store) GetArtifact(name string) (Artifact, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := findArtifactIndex(s.st.artifacts, name)
	if idx < 0 {
		return nil, false
	}
	return cloneArtifact(s.st.artifacts[idx]), true
}

// CreateArtifact 新增一个产物，名称重复时返回错误。
func (s *Store) CreateArtifact(a Artifact) error {
	name, err := validateArtifact(a)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if findArtifactIndex(s.st.artifacts, name) >= 0 {
		return fmt.Errorf("产物 %q 已存在", name)
	}
	next := cloneState(s.st)
	next.artifacts = append(next.artifacts, cloneArtifact(a))
	if err := persistState(s.dir, next); err != nil {
		return err
	}
	s.st = next
	return nil
}

// ReplaceArtifacts 整体替换产物列表。
func (s *Store) ReplaceArtifacts(all []Artifact) error {
	validated, err := validateArtifactList(all)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.st)
	next.artifacts = validated
	if err := persistState(s.dir, next); err != nil {
		return err
	}
	s.st = next
	return nil
}

// validateArtifactList 校验并拷贝待替换的产物列表。
func validateArtifactList(all []Artifact) ([]Artifact, error) {
	out := make([]Artifact, 0, len(all))
	seen := make(map[string]bool, len(all))
	for _, a := range all {
		name, err := validateArtifact(a)
		if err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, fmt.Errorf("产物名称重复: %q", name)
		}
		seen[name] = true
		out = append(out, cloneArtifact(a))
	}
	return out, nil
}

// PatchArtifact 合并补丁到指定产物并返回更新后的产物。
func (s *Store) PatchArtifact(name string, patch json.RawMessage) (Artifact, error) {
	if !validName(name) {
		return nil, errors.New("产物名称无效")
	}
	patchMap, err := parsePatch(patch)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := findArtifactIndex(s.st.artifacts, name)
	if idx < 0 {
		return nil, fmt.Errorf("产物 %q 不存在", name)
	}
	merged, err := mergeArtifact(name, s.st.artifacts[idx], patchMap)
	if err != nil {
		return nil, err
	}
	next := cloneState(s.st)
	next.artifacts[idx] = merged
	if err := persistState(s.dir, next); err != nil {
		return nil, err
	}
	s.st = next
	return cloneArtifact(merged), nil
}

// mergeArtifact 将补丁字段合并到基础产物。
func mergeArtifact(name string, base Artifact, patch map[string]json.RawMessage) (Artifact, error) {
	if raw, ok := patch["name"]; ok {
		newName, err := parseName(raw)
		if err != nil {
			return nil, err
		}
		if newName != name {
			return nil, errors.New("不允许修改产物名称")
		}
	}
	merged := cloneArtifact(base)
	for k, v := range patch {
		merged[k] = append(json.RawMessage(nil), v...)
	}
	if _, err := validateArtifact(merged); err != nil {
		return nil, err
	}
	return merged, nil
}

// DeleteArtifact 按名称删除产物。
func (s *Store) DeleteArtifact(name string) error {
	if !validName(name) {
		return errors.New("产物名称无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := findArtifactIndex(s.st.artifacts, name)
	if idx < 0 {
		return fmt.Errorf("产物 %q 不存在", name)
	}
	next := cloneState(s.st)
	next.artifacts = append(next.artifacts[:idx], next.artifacts[idx+1:]...)
	if err := persistState(s.dir, next); err != nil {
		return err
	}
	s.st = next
	return nil
}

// Settings 返回设置的深拷贝。
func (s *Store) Settings() map[string]json.RawMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSettings(s.st.settings)
}

// PatchSettings 合并设置补丁并返回更新后的完整设置。
func (s *Store) PatchSettings(patch map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	if err := validateSettings(patch); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.st)
	for k, v := range patch {
		next.settings[k] = append(json.RawMessage(nil), v...)
	}
	if err := persistState(s.dir, next); err != nil {
		return nil, err
	}
	s.st = next
	return cloneSettings(next.settings), nil
}

// Archives 返回全部归档的深拷贝列表。
func (s *Store) Archives() []Archive {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneArchives(s.st.archives)
}

// AddArchive 新增一条归档并返回生成的归档记录。
func (s *Store) AddArchive(kind, name string, item json.RawMessage) (Archive, error) {
	if !validName(kind) {
		return Archive{}, errors.New("归档 kind 无效")
	}
	if !validName(name) {
		return Archive{}, errors.New("归档 name 无效")
	}
	if err := validateJSONValue(item); err != nil {
		return Archive{}, errors.New("归档 item 无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := newArchiveID(s.st.archives)
	if err != nil {
		return Archive{}, err
	}
	a := Archive{
		ID:         id,
		Kind:       kind,
		Name:       name,
		ArchivedAt: time.Now().UTC().Format(time.RFC3339),
		Item:       append(json.RawMessage(nil), item...),
	}
	next := cloneState(s.st)
	next.archives = append(next.archives, a)
	if err := persistState(s.dir, next); err != nil {
		return Archive{}, err
	}
	s.st = next
	return cloneArchive(a), nil
}

// newArchiveID 生成不与现有归档冲突的随机 ID。
func newArchiveID(list []Archive) (string, error) {
	for i := 0; i < 8; i++ {
		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("生成归档 ID 失败: %w", err)
		}
		id := hex.EncodeToString(buf)
		if findArchiveIndex(list, id) < 0 {
			return id, nil
		}
	}
	return "", errors.New("生成唯一归档 ID 失败")
}

// GetArchive 按 ID 获取归档。
func (s *Store) GetArchive(id string) (Archive, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := findArchiveIndex(s.st.archives, id)
	if idx < 0 {
		return Archive{}, false
	}
	return cloneArchive(s.st.archives[idx]), true
}

// DeleteArchive 按 ID 删除归档。
func (s *Store) DeleteArchive(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := findArchiveIndex(s.st.archives, id)
	if idx < 0 {
		return fmt.Errorf("归档 %q 不存在", id)
	}
	next := cloneState(s.st)
	next.archives = append(next.archives[:idx], next.archives[idx+1:]...)
	if err := persistState(s.dir, next); err != nil {
		return err
	}
	s.st = next
	return nil
}
