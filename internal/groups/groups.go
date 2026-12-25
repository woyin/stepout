// Package groups 提供组合订阅的持久化存储、校验与并发安全访问。
package groups

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

const (
	storageFileName  = "groups.json"
	maxDocumentBytes = 8 << 20
	maxGroups        = 512
	maxNameBytes     = 256
	maxSubscriptions = 256
	maxScriptBytes   = 1 << 20
	// identityKey 是持久化文件中的内部稳定身份字段，不暴露到 API 响应。
	identityKey = "_stepoutIdentity"
	// identityHexBytes 是组合稳定身份随机字节数，编码为 32 位小写十六进制。
	identityHexBytes = 16
)

// ErrGroupExists 表示组合订阅名称已存在，供上层映射为冲突状态。
var ErrGroupExists = errors.New("组合订阅名称已存在")

// ErrGroupLimit 表示组合订阅数量超过上限，供上层映射为容量不足状态。
var ErrGroupLimit = errors.New("组合订阅数量超过限制")

var groupKnownKeys = map[string]struct{}{
	"name":             {},
	"subscriptions":    {},
	"processing":       {},
	"script":           {},
	"_stepoutIdentity": {},
}

var processingKnownKeys = map[string]struct{}{
	"include":     {},
	"exclude":     {},
	"rename":      {},
	"deduplicate": {},
	"sort":        {},
}

// Group 表示一条持久化的组合订阅配置，并保留未建模的上游 JSON 字段。
type Group struct {
	// Name 是组合订阅的唯一名称。
	Name string `json:"name"`
	// Subscriptions 是有序引用的来源订阅名称列表。
	Subscriptions []string `json:"subscriptions"`
	// Processing 是组合后节点处理选项。
	Processing subscription.Options `json:"processing"`
	// Script 是可选的组合订阅脚本源码。
	Script          string `json:"script"`
	identity        string
	extra           map[string]json.RawMessage
	processingExtra map[string]json.RawMessage
}

// MarshalJSON 以小写字段名编码组合订阅，并原样保留未知上游字段。
func (g Group) MarshalJSON() ([]byte, error) {
	obj := map[string]json.RawMessage{}
	if err := putJSON(obj, "name", g.Name); err != nil {
		return nil, err
	}
	subscriptions := g.Subscriptions
	if subscriptions == nil {
		subscriptions = []string{}
	}
	if err := putJSON(obj, "subscriptions", subscriptions); err != nil {
		return nil, err
	}
	processing, err := marshalProcessing(g.Processing, g.processingExtra)
	if err != nil {
		return nil, err
	}
	obj["processing"] = processing
	if err := putJSON(obj, "script", g.Script); err != nil {
		return nil, err
	}
	addExtraFields(obj, g.extra, groupKnownKeys)
	return json.Marshal(obj)
}

// UnmarshalJSON 解码组合订阅字段，同时捕获未知的上游 JSON 字段。
func (g *Group) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("无效的组合订阅 JSON: %w", err)
	}
	if raw == nil {
		return errors.New("组合订阅必须是 JSON 对象")
	}
	parsed, err := decodeGroupObject(raw)
	if err != nil {
		return err
	}
	*g = parsed
	return nil
}

// putJSON 将字段序列化并写入 JSON 对象映射。
func putJSON(obj map[string]json.RawMessage, key string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("编码字段 %s 失败: %w", key, err)
	}
	obj[key] = encoded
	return nil
}

// addExtraFields 将未建模的上游扩展字段保留到目标对象。
func addExtraFields(obj, extra map[string]json.RawMessage, known map[string]struct{}) {
	for key, value := range extra {
		if _, exists := known[key]; exists {
			continue
		}
		obj[key] = cloneRaw(value)
	}
}

// marshalProcessing 序列化节点处理选项并合并扩展字段。
func marshalProcessing(options subscription.Options, extra map[string]json.RawMessage) (json.RawMessage, error) {
	encoded, err := json.Marshal(options)
	if err != nil {
		return nil, err
	}
	obj := map[string]json.RawMessage{}
	if err := json.Unmarshal(encoded, &obj); err != nil {
		return nil, err
	}
	for key, value := range extra {
		if _, exists := obj[key]; exists {
			continue
		}
		obj[key] = cloneRaw(value)
	}
	return json.Marshal(obj)
}

// decodeGroupObject 从原始 JSON 映射解码组合订阅结构。
func decodeGroupObject(raw map[string]json.RawMessage) (Group, error) {
	g := Group{Subscriptions: []string{}}
	for key, value := range raw {
		if err := setGroupField(&g, key, value); err != nil {
			return Group{}, err
		}
	}
	return g, nil
}

// setGroupField 将单个 JSON 字段写入组合订阅对应属性。
func setGroupField(g *Group, key string, value json.RawMessage) error {
	switch key {
	case identityKey:
		return nil
	case "name":
		return json.Unmarshal(value, &g.Name)
	case "subscriptions":
		return decodeSubscriptions(value, &g.Subscriptions)
	case "processing":
		return decodeProcessing(value, g)
	case "script":
		return json.Unmarshal(value, &g.Script)
	default:
		if g.extra == nil {
			g.extra = map[string]json.RawMessage{}
		}
		g.extra[key] = cloneRaw(value)
		return nil
	}
}

// decodeSubscriptions 解码有序引用的订阅名称列表。
func decodeSubscriptions(raw json.RawMessage, target *[]string) error {
	var rows []string
	if err := json.Unmarshal(raw, &rows); err != nil {
		return fmt.Errorf("subscriptions 必须是字符串数组: %w", err)
	}
	if rows == nil {
		rows = []string{}
	}
	*target = rows
	return nil
}

// decodeProcessing 解码节点处理选项并保留未知处理字段。
func decodeProcessing(raw json.RawMessage, g *Group) error {
	if string(bytes.TrimSpace(raw)) == "null" {
		g.Processing = subscription.Options{}
		g.processingExtra = nil
		return nil
	}
	var options subscription.Options
	if err := json.Unmarshal(raw, &options); err != nil {
		return fmt.Errorf("无效的 processing 选项: %w", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("processing 必须是 JSON 对象: %w", err)
	}
	for key, value := range obj {
		if _, known := processingKnownKeys[key]; known {
			continue
		}
		if g.processingExtra == nil {
			g.processingExtra = map[string]json.RawMessage{}
		}
		g.processingExtra[key] = cloneRaw(value)
	}
	g.Processing = options
	return nil
}

// Store 是组合订阅的并发安全持久化存储。
type Store struct {
	mu     sync.RWMutex
	dir    string
	path   string
	groups []Group
}

// Open 打开或创建目录中的组合订阅存储，并校验已落盘的数据。
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("组合订阅目录不能为空")
	}
	if err := ensureDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, storageFileName)
	groups, err := loadGroups(path)
	if err != nil {
		return nil, err
	}
	if err := validateGroupIdentities(groups); err != nil {
		return nil, err
	}
	return &Store{dir: dir, path: path, groups: groups}, nil
}

// validateGroupIdentities 校验已持久化稳定身份的格式与唯一性，缺失身份留待按需补齐。
func validateGroupIdentities(groups []Group) error {
	seen := map[string]bool{}
	for i := range groups {
		id := groups[i].identity
		if id == "" {
			continue
		}
		if !validGroupIdentity(id) {
			return errors.New("组合订阅稳定身份格式异常")
		}
		if seen[id] {
			return errors.New("组合订阅稳定身份重复")
		}
		seen[id] = true
	}
	return nil
}

// validGroupIdentity 校验组合稳定身份是否为 32 位小写十六进制。
func validGroupIdentity(id string) bool {
	if len(id) != identityHexBytes*2 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// newGroupIdentity 生成新的随机组合稳定身份。
func newGroupIdentity() (string, error) {
	var buf [identityHexBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("生成组合稳定身份失败: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

// uniqueGroupIdentity 生成一个未出现在已用集合中的稳定身份。
func uniqueGroupIdentity(seen map[string]bool) (string, error) {
	for i := 0; i < 8; i++ {
		id, err := newGroupIdentity()
		if err != nil {
			return "", err
		}
		if !seen[id] {
			return id, nil
		}
	}
	return "", errors.New("无法生成唯一组合稳定身份")
}

// ensureDir 确保组合订阅存储目录存在并设置受限权限。
func ensureDir(dir string) error {
	info, err := os.Lstat(dir)
	if err == nil {
		if !info.IsDir() {
			return errors.New("组合订阅路径不是目录")
		}
		return os.Chmod(dir, 0o700)
	}
	if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建组合订阅目录失败: %w", err)
	}
	return os.Chmod(dir, 0o700)
}

// loadGroups 从磁盘加载并校验全部组合订阅记录。
func loadGroups(path string) ([]Group, error) {
	data, exists, err := readBounded(path)
	if err != nil {
		return nil, err
	}
	if !exists {
		return []Group{}, nil
	}
	raws, err := decodeRawList(data)
	if err != nil {
		return nil, err
	}
	return buildEntriesFromRaw(raws)
}

// readBounded 以容量上限安全读取持久化文件内容。
func readBounded(path string) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, errors.New("组合订阅存储路径必须是普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDocumentBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > maxDocumentBytes {
		return nil, false, errors.New("组合订阅存储文件超过大小限制")
	}
	return data, true, nil
}

// decodeRawList 将持久化字节切片解析为原始 JSON 条目列表。
func decodeRawList(data []byte) ([]json.RawMessage, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return nil, fmt.Errorf("无效的组合订阅存储 JSON: %w", err)
	}
	if len(raws) > maxGroups {
		return nil, errors.New("组合订阅数量超过限制")
	}
	if raws == nil {
		raws = []json.RawMessage{}
	}
	return raws, nil
}

// buildEntriesFromRaw 逐条解码并校验原始组合订阅条目。
func buildEntriesFromRaw(raws []json.RawMessage) ([]Group, error) {
	groups := make([]Group, 0, len(raws))
	for _, raw := range raws {
		g, err := decodeStoredGroup(raw)
		if err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return buildEntries(groups)
}

// decodeStoredGroup 解码持久化条目并单独提取内部稳定身份字段。
func decodeStoredGroup(raw json.RawMessage) (Group, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return Group{}, fmt.Errorf("无效的组合订阅条目: %w", err)
	}
	if obj == nil {
		return Group{}, errors.New("无效的组合订阅条目: 组合订阅必须是 JSON 对象")
	}
	identity := ""
	if value, ok := obj[identityKey]; ok {
		if err := json.Unmarshal(value, &identity); err != nil || !validGroupIdentity(identity) {
			return Group{}, errors.New("无效的组合订阅条目: 稳定身份异常")
		}
		delete(obj, identityKey)
	}
	g, err := decodeGroupObject(obj)
	if err != nil {
		return Group{}, err
	}
	g.identity = identity
	return g, nil
}

// buildEntries 复制并校验组合订阅切片及名称唯一性。
func buildEntries(all []Group) ([]Group, error) {
	if len(all) > maxGroups {
		return nil, ErrGroupLimit
	}
	rows := make([]Group, 0, len(all))
	seen := map[string]bool{}
	for _, g := range all {
		if err := validateGroup(g); err != nil {
			return nil, err
		}
		if seen[g.Name] {
			return nil, fmt.Errorf("组合订阅名称重复: %s", g.Name)
		}
		seen[g.Name] = true
		rows = append(rows, cloneGroup(g))
	}
	return rows, nil
}

// validateGroup 校验组合订阅名称、来源、脚本与扩展字段。
func validateGroup(g Group) error {
	if err := validateLabel("组合订阅名称", g.Name); err != nil {
		return err
	}
	if err := validateSubscriptions(g.Subscriptions); err != nil {
		return err
	}
	if err := g.Processing.Validate(); err != nil {
		return fmt.Errorf("无效的处理选项: %w", err)
	}
	if err := validateScript(g.Script); err != nil {
		return err
	}
	return validateExtras(g.extra)
}

// validateLabel 校验组合或订阅名称长度及非法控制字符。
func validateLabel(label, value string) error {
	if len(value) == 0 || len(value) > maxNameBytes {
		return fmt.Errorf("%s长度必须在 1 到 %d 字节之间", label, maxNameBytes)
	}
	if !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n\x00") {
		return fmt.Errorf("%s包含非法字符", label)
	}
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s不能为空白", label)
	}
	return nil
}

// validateSubscriptions 校验引用订阅数量与各名称合法性。
func validateSubscriptions(sources []string) error {
	if len(sources) > maxSubscriptions {
		return fmt.Errorf("来源订阅数量超过 %d 个限制", maxSubscriptions)
	}
	for _, source := range sources {
		if err := validateLabel("来源订阅名称", source); err != nil {
			return err
		}
	}
	return nil
}

// validateScript 校验组合订阅脚本大小与 UTF-8 编码。
func validateScript(script string) error {
	if len(script) > maxScriptBytes {
		return fmt.Errorf("脚本长度超过 %d 字节限制", maxScriptBytes)
	}
	if !utf8.ValidString(script) {
		return errors.New("脚本必须是有效的 UTF-8 文本")
	}
	return nil
}

// validateExtras 校验未建模扩展字段中的不兼容配置。
func validateExtras(extra map[string]json.RawMessage) error {
	raw, ok := extra["process"]
	if !ok {
		return nil
	}
	return validateProcess(raw)
}

// validateProcess 拒绝未支持的已启用上游 process 操作。
func validateProcess(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		return nil
	}
	var operations []json.RawMessage
	if err := json.Unmarshal(trimmed, &operations); err != nil {
		return fmt.Errorf("process 必须是数组: %w", err)
	}
	for _, operation := range operations {
		if err := validateProcessOperation(operation); err != nil {
			return err
		}
	}
	return nil
}

// validateProcessOperation 校验单条上游 process 操作是否已禁用。
func validateProcessOperation(raw json.RawMessage) error {
	var operation map[string]json.RawMessage
	if err := json.Unmarshal(raw, &operation); err != nil {
		return fmt.Errorf("process 操作必须是对象: %w", err)
	}
	if operation == nil {
		return errors.New("process 操作不能为 null")
	}
	var disabled bool
	if value, ok := operation["disabled"]; ok {
		if err := json.Unmarshal(value, &disabled); err != nil {
			return errors.New("process 操作的 disabled 必须是布尔值")
		}
	}
	if !disabled {
		return errors.New("不支持启用状态的 process 操作")
	}
	return nil
}

// List 返回按存储顺序排列的全部组合订阅深拷贝。
func (s *Store) List() []Group {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows := make([]Group, 0, len(s.groups))
	for _, group := range s.groups {
		rows = append(rows, cloneGroup(group))
	}
	return rows
}

// Get 按名称返回组合订阅深拷贝及是否存在。
func (s *Store) Get(name string) (Group, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.indexLocked(name)
	if index < 0 {
		return Group{}, false
	}
	return cloneGroup(s.groups[index]), true
}

// Identity 返回按名称查找的组合稳定身份。
func (s *Store) Identity(name string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.indexLocked(name)
	if index < 0 || !validGroupIdentity(s.groups[index].identity) {
		return "", false
	}
	return s.groups[index].identity, true
}

// EnsureIdentity 返回组合稳定身份，旧数据缺失时生成并原子持久化。
func (s *Store) EnsureIdentity(name string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.indexLocked(name)
	if index < 0 {
		return "", false, nil
	}
	if id := s.groups[index].identity; validGroupIdentity(id) {
		return id, true, nil
	}
	id, err := uniqueGroupIdentity(s.identitySetLocked())
	if err != nil {
		return "", false, err
	}
	next := append([]Group(nil), s.groups...)
	updated := cloneGroup(s.groups[index])
	updated.identity = id
	next[index] = updated
	if err := s.persist(next); err != nil {
		return "", false, err
	}
	s.groups = next
	return id, true, nil
}

// GetByIdentity 按稳定身份返回组合深拷贝及是否存在。
func (s *Store) GetByIdentity(identity string) (Group, bool) {
	if !validGroupIdentity(identity) {
		return Group{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.groups {
		if s.groups[i].identity == identity {
			return cloneGroup(s.groups[i]), true
		}
	}
	return Group{}, false
}

// identitySetLocked 汇总当前全部有效组合稳定身份集合。
func (s *Store) identitySetLocked() map[string]bool {
	out := make(map[string]bool, len(s.groups))
	for i := range s.groups {
		if validGroupIdentity(s.groups[i].identity) {
			out[s.groups[i].identity] = true
		}
	}
	return out
}

// diffIdentities 比较新旧身份集合，返回移除与新增列表。
func diffIdentities(oldSet, newSet map[string]bool) (removed, added []string) {
	for id := range oldSet {
		if !newSet[id] {
			removed = append(removed, id)
		}
	}
	for id := range newSet {
		if !oldSet[id] {
			added = append(added, id)
		}
	}
	sort.Strings(removed)
	sort.Strings(added)
	return removed, added
}

// Create 创建新组合订阅，拒绝重复名称且不会覆盖已有数据。
func (s *Store) Create(g Group) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.groups) >= maxGroups {
		return ErrGroupLimit
	}
	if err := validateGroup(g); err != nil {
		return err
	}
	if s.indexLocked(g.Name) >= 0 {
		return fmt.Errorf("%w: %s", ErrGroupExists, g.Name)
	}
	id, err := uniqueGroupIdentity(s.identitySetLocked())
	if err != nil {
		return err
	}
	created := cloneGroup(g)
	created.identity = id
	next := make([]Group, len(s.groups), len(s.groups)+1)
	copy(next, s.groups)
	next = append(next, created)
	if err := s.persist(next); err != nil {
		return err
	}
	s.groups = next
	return nil
}

// Replace 原子替换全部组合订阅，校验失败时保持原数据不变。
func (s *Store) Replace(all []Group) error {
	_, _, err := s.ReplaceTracked(all)
	return err
}

// ReplaceTracked 原子替换全部组合并返回被移除和新增的稳定身份。
func (s *Store) ReplaceTracked(all []Group) (removed, added []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := buildEntries(all)
	if err != nil {
		return nil, nil, err
	}
	oldSet := s.identitySetLocked()
	byName := make(map[string]string, len(s.groups))
	for i := range s.groups {
		byName[s.groups[i].Name] = s.groups[i].identity
	}
	newSet := make(map[string]bool, len(next))
	for i := range next {
		next[i].identity = ""
		if id, ok := byName[next[i].Name]; ok && validGroupIdentity(id) && !newSet[id] {
			next[i].identity = id
		} else {
			id, genErr := uniqueGroupIdentity(newSet)
			if genErr != nil {
				return nil, nil, genErr
			}
			next[i].identity = id
		}
		newSet[next[i].identity] = true
	}
	removed, added = diffIdentities(oldSet, newSet)
	if err := s.persist(next); err != nil {
		return nil, nil, err
	}
	s.groups = next
	return removed, added, nil
}

// Patch 以 JSON 合并补丁更新指定组合订阅，未知字段与未提及字段保持不变。
func (s *Store) Patch(name string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.indexLocked(name)
	if index < 0 {
		return fmt.Errorf("组合订阅不存在: %s", name)
	}
	updated, err := applyPatch(s.groups[index], data)
	if err != nil {
		return err
	}
	updated.identity = s.groups[index].identity
	if err := s.validateUniqueLocked(index, updated.Name); err != nil {
		return err
	}
	next := append([]Group(nil), s.groups...)
	next[index] = cloneGroup(updated)
	if err := s.persist(next); err != nil {
		return err
	}
	s.groups = next
	return nil
}

// Delete 按名称删除组合订阅，不存在时返回错误。
func (s *Store) Delete(name string) error {
	_, err := s.DeleteWithIdentity(name)
	return err
}

// DeleteWithIdentity 删除组合订阅并返回被移除的稳定身份。
func (s *Store) DeleteWithIdentity(name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.indexLocked(name)
	if index < 0 {
		return "", fmt.Errorf("组合订阅不存在: %s", name)
	}
	identity := s.groups[index].identity
	next := make([]Group, 0, len(s.groups)-1)
	for i, group := range s.groups {
		if i == index {
			continue
		}
		next = append(next, group)
	}
	if err := s.persist(next); err != nil {
		return "", err
	}
	s.groups = next
	return identity, nil
}

// indexLocked 在持锁状态下按名称查找组合订阅下标。
func (s *Store) indexLocked(name string) int {
	for i, group := range s.groups {
		if group.Name == name {
			return i
		}
	}
	return -1
}

// validateUniqueLocked 在持锁状态下校验重命名是否与其他组合冲突。
func (s *Store) validateUniqueLocked(index int, name string) error {
	for i, group := range s.groups {
		if i != index && group.Name == name {
			return fmt.Errorf("组合订阅名称已存在: %s", name)
		}
	}
	return nil
}

// applyPatch 将局部 JSON 补丁合并到现有组合订阅并重新校验。
func applyPatch(current Group, data []byte) (Group, error) {
	patch, err := decodeJSONObject(data)
	if err != nil {
		return Group{}, err
	}
	delete(patch, identityKey)
	doc, err := groupToObject(current)
	if err != nil {
		return Group{}, err
	}
	for key, value := range patch {
		doc[key] = cloneRaw(value)
	}
	merged, err := json.Marshal(doc)
	if err != nil {
		return Group{}, err
	}
	var updated Group
	if err := json.Unmarshal(merged, &updated); err != nil {
		return Group{}, err
	}
	if err := validateGroup(updated); err != nil {
		return Group{}, err
	}
	return updated, nil
}

// decodeJSONObject 严格解码单个非空 JSON 对象。
func decodeJSONObject(data []byte) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("无效的组合订阅补丁: %w", err)
	}
	if obj == nil {
		return nil, errors.New("组合订阅补丁必须是 JSON 对象")
	}
	return obj, nil
}

// groupToObject 将组合订阅编码为字段级 JSON 映射以便合并补丁。
func groupToObject(g Group) (map[string]json.RawMessage, error) {
	data, err := json.Marshal(g)
	if err != nil {
		return nil, err
	}
	obj := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, err
	}
	return obj, nil
}

// cloneGroup 深拷贝组合订阅，防止调用方修改内部状态。
func cloneGroup(g Group) Group {
	out := g
	out.Subscriptions = append([]string{}, g.Subscriptions...)
	if g.Processing.Rename != nil {
		out.Processing.Rename = append([]subscription.Rename(nil), g.Processing.Rename...)
	}
	out.extra = cloneRawMap(g.extra)
	out.processingExtra = cloneRawMap(g.processingExtra)
	return out
}

// cloneRawMap 深拷贝原始 JSON 字段映射。
func cloneRawMap(src map[string]json.RawMessage) map[string]json.RawMessage {
	if src == nil {
		return nil
	}
	out := make(map[string]json.RawMessage, len(src))
	for key, value := range src {
		out[key] = cloneRaw(value)
	}
	return out
}

// cloneRaw 深拷贝单份原始 JSON 字节切片。
func cloneRaw(raw json.RawMessage) json.RawMessage {
	return append(json.RawMessage(nil), raw...)
}

// persist 将组合订阅切片编码并原子落盘。
func (s *Store) persist(groups []Group) error {
	if groups == nil {
		groups = []Group{}
	}
	data, err := marshalStoredGroups(groups)
	if err != nil {
		return err
	}
	if len(data) > maxDocumentBytes {
		return errors.New("组合订阅存储数据超过大小限制")
	}
	return writeAtomic(s.dir, s.path, data)
}

// marshalStoredGroups 编码持久化数组并为每条组合注入内部稳定身份字段。
func marshalStoredGroups(groups []Group) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, g := range groups {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := appendStoredGroup(&buf, g); err != nil {
			return nil, err
		}
	}
	buf.WriteByte(']')
	return buf.Bytes(), nil
}

// appendStoredGroup 将单个组合编码为带内部稳定身份字段的 JSON 对象。
func appendStoredGroup(buf *bytes.Buffer, g Group) error {
	raw, err := json.Marshal(g)
	if err != nil {
		return fmt.Errorf("编码组合订阅存储失败: %w", err)
	}
	if g.identity == "" {
		buf.Write(raw)
		return nil
	}
	obj := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("编码组合订阅存储失败: %w", err)
	}
	idRaw, err := json.Marshal(g.identity)
	if err != nil {
		return fmt.Errorf("编码组合订阅存储失败: %w", err)
	}
	obj[identityKey] = idRaw
	encoded, err := json.Marshal(obj)
	if err != nil {
		return fmt.Errorf("编码组合订阅存储失败: %w", err)
	}
	buf.Write(encoded)
	return nil
}

// writeAtomic 通过临时文件与原子重命名安全覆盖目标文件。
func writeAtomic(dir, path string, data []byte) error {
	tempName, err := writeTempFile(dir, data)
	if err != nil {
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		os.Remove(tempName)
		return fmt.Errorf("发布组合订阅存储失败: %w", err)
	}
	_ = syncDirectory(dir)
	return nil
}

// writeTempFile 在目标目录创建受限权限临时文件并写入数据。
func writeTempFile(dir string, data []byte) (string, error) {
	file, err := os.CreateTemp(dir, ".groups-*.tmp")
	if err != nil {
		return "", fmt.Errorf("创建组合订阅临时文件失败: %w", err)
	}
	name := file.Name()
	if err := writeSyncClose(file, data); err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

// writeSyncClose 写入临时文件、刷盘并关闭句柄。
func writeSyncClose(file *os.File, data []byte) error {
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// syncDirectory 刷新目录元数据以确保原子重命名持久化。
func syncDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
