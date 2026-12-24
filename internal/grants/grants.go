// Package grants 提供持久化的限次令牌授权存储。
//
// 令牌明文只在签发时返回给调用方，磁盘仅保存 SHA-256 摘要。
// 每次核销或吊销都会在进程内加锁并同步原子地写回磁盘。
package grants

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"
)

const (
	// storeFileName 是授权数据在存储目录中的文件名。
	storeFileName = "grants.json"
	// storeVersion 是当前持久化格式的版本号。
	storeVersion = 1
	// maxStoreBytes 限制读取的存储文件大小，避免异常文件耗尽内存。
	maxStoreBytes = 64 << 20
	// maxRecords 限制单次存储中的授权记录数量。
	maxRecords = 100000
	// tokenBytes 是自动生成令牌的随机字节数。
	tokenBytes = 32
	// idBytes 是自动生成非敏感授权 ID 的随机字节数。
	idBytes = 16
	// maxKindBytes 限制授权类别字段的字节长度。
	maxKindBytes = 128
	// maxNameBytes 限制授权对象名称字段的字节长度。
	maxNameBytes = 256
	// maxDeviceNameBytes 限制设备名称字段的字节长度。
	maxDeviceNameBytes = 128
	// maxTokenBytes 限制导入令牌明文的字节长度。
	maxTokenBytes = 1024
	// maxIDBytes 限制授权 ID 字段的字节长度。
	maxIDBytes = 128
	// minAliasBytes 限制短链别名的最小字节长度。
	minAliasBytes = 3
	// maxAliasBytes 限制短链别名的最大字节长度。
	maxAliasBytes = 32
)

// Grant 描述一条限次令牌授权记录。
type Grant struct {
	// Kind 是授权类别，例如接口类型或业务场景。
	Kind string `json:"kind"`
	// Name 是授权对象名称，用于区分同一类别下的不同主体。
	Name string `json:"name"`
	// Token 是令牌明文；仅在 Issue 返回值和导入参数中使用，List 始终留空。
	Token string `json:"token,omitempty"`
	// Count 是可核销总次数，0 表示无限次。
	Count int `json:"count"`
	// Used 是已经成功核销的次数。
	Used int `json:"used"`
	// Expires 是过期时间（Unix 秒时间戳），0 表示永不过期。
	Expires int64 `json:"expires"`
	// ID 是与令牌相互独立的随机非敏感授权 ID。
	ID string `json:"id"`
	// DeviceName 是调用方可选提供的设备名称。
	DeviceName string `json:"deviceName"`
	// LastUsedAt 是最近一次成功访问的 Unix 秒时间戳，0 表示尚未成功访问。
	LastUsedAt int64 `json:"lastUsedAt"`
	// Alias 是可选的短链别名，仅用于 /share/s/{alias}/{token} 路径匹配。
	Alias string `json:"alias,omitempty"`
}

// record 是磁盘与内存中保存的授权记录，仅保存令牌摘要而不保存明文。
type record struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Digest     string `json:"digest"`
	Count      int    `json:"count"`
	Used       int    `json:"used"`
	Expires    int64  `json:"expires"`
	ID         string `json:"id,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
	LastUsedAt int64  `json:"lastUsedAt,omitempty"`
	Alias      string `json:"alias,omitempty"`
}

// diskFile 是授权存储的磁盘文件结构。
type diskFile struct {
	Version int       `json:"version"`
	Grants  []*record `json:"grants"`
}

// Store 是并发安全、持久化的限次令牌授权存储。
type Store struct {
	mu      sync.Mutex
	dir     string
	path    string
	grants  map[string]*record
	aliases map[string]string
}

// Open 打开或创建 dir 下的授权存储，并加载已有记录。
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("grants: 存储目录不能为空")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("grants: 创建存储目录失败: %w", err)
	}
	s := &Store{
		dir:     dir,
		path:    filepath.Join(dir, storeFileName),
		grants:  make(map[string]*record),
		aliases: make(map[string]string),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	if err := s.ensureIDs(); err != nil {
		return nil, err
	}
	return s, nil
}

// Issue 签发一条授权：Token 非空时导入旧明文令牌，否则生成安全随机令牌。
func (s *Store) Issue(g Grant) (Grant, error) {
	if err := validateNewGrant(g); err != nil {
		return Grant{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	token, err := s.chooseToken(g.Token)
	if err != nil {
		return Grant{}, err
	}
	id, err := s.chooseID(g.ID)
	if err != nil {
		return Grant{}, err
	}
	if g.Alias != "" {
		if _, exists := s.aliases[g.Alias]; exists {
			return Grant{}, errors.New("grants: 短链别名已存在")
		}
	}
	rec := &record{
		Kind:       g.Kind,
		Name:       g.Name,
		Digest:     hashToken(token),
		Count:      g.Count,
		Used:       g.Used,
		Expires:    g.Expires,
		ID:         id,
		DeviceName: g.DeviceName,
		LastUsedAt: g.LastUsedAt,
		Alias:      g.Alias,
	}
	if err := s.insertLocked(rec); err != nil {
		return Grant{}, err
	}
	result := g
	result.Token = token
	result.ID = id
	return result, nil
}

// Consume 在类别和名称匹配、未过期且次数未耗尽时原子核销一次令牌。
func (s *Store) Consume(kind, name, token string) bool {
	if token == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.grants[hashToken(token)]
	if !ok || rec.Kind != kind || rec.Name != name {
		return false
	}
	now := time.Now().Unix()
	if !usable(rec, now) {
		return false
	}
	oldUsed, oldLastUsed := rec.Used, rec.LastUsedAt
	rec.Used++
	rec.LastUsedAt = now
	if err := s.persistLocked(); err != nil {
		rec.Used = oldUsed
		rec.LastUsedAt = oldLastUsed
		return false
	}
	return true
}

// ConsumeAlias 在别名与令牌摘要同时匹配且授权可用时原子核销一次，返回原目标。
func (s *Store) ConsumeAlias(alias, token string) (string, string, bool) {
	if alias == "" || token == "" {
		return "", "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	digest := hashToken(token)
	if bound, ok := s.aliases[alias]; !ok || bound != digest {
		return "", "", false
	}
	rec := s.grants[digest]
	if rec == nil || rec.Alias != alias {
		return "", "", false
	}
	now := time.Now().Unix()
	if !usable(rec, now) {
		return "", "", false
	}
	oldUsed, oldLastUsed := rec.Used, rec.LastUsedAt
	rec.Used++
	rec.LastUsedAt = now
	if err := s.persistLocked(); err != nil {
		rec.Used = oldUsed
		rec.LastUsedAt = oldLastUsed
		return "", "", false
	}
	return rec.Kind, rec.Name, true
}

// Revoke 吊销指定令牌；令牌不存在时返回错误。
func (s *Store) Revoke(token string) error {
	if token == "" {
		return errors.New("grants: 令牌不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	digest := hashToken(token)
	rec, ok := s.grants[digest]
	if !ok {
		return errors.New("grants: 令牌不存在")
	}
	s.unlinkLocked(digest, rec)
	if err := s.persistLocked(); err != nil {
		s.relinkLocked(digest, rec)
		return err
	}
	return nil
}

// RevokeByID 按独立授权 ID 吊销记录；ID 不存在时返回错误。
func (s *Store) RevokeByID(id string) error {
	if id == "" {
		return errors.New("grants: 授权 ID 不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	digest, rec := s.findByIDLocked(id)
	if rec == nil {
		return errors.New("grants: 授权 ID 不存在")
	}
	s.unlinkLocked(digest, rec)
	if err := s.persistLocked(); err != nil {
		s.relinkLocked(digest, rec)
		return err
	}
	return nil
}

// unlinkLocked 在持锁状态下移除记录及其别名索引。
func (s *Store) unlinkLocked(digest string, rec *record) {
	delete(s.grants, digest)
	if rec.Alias != "" {
		delete(s.aliases, rec.Alias)
	}
}

// relinkLocked 在持锁状态下恢复记录及其别名索引，用于持久化失败回滚。
func (s *Store) relinkLocked(digest string, rec *record) {
	s.grants[digest] = rec
	if rec.Alias != "" {
		s.aliases[rec.Alias] = digest
	}
}

// findByIDLocked 在持锁状态下按授权 ID 查找记录的摘要与指针。
func (s *Store) findByIDLocked(id string) (string, *record) {
	for digest, rec := range s.grants {
		if rec.ID == id {
			return digest, rec
		}
	}
	return "", nil
}

// List 返回所有授权的脱敏副本，Token 字段始终为空且不暴露内部状态。
func (s *Store) List() []Grant {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Grant, 0, len(s.grants))
	for _, rec := range s.grants {
		out = append(out, Grant{
			Kind:       rec.Kind,
			Name:       rec.Name,
			Count:      rec.Count,
			Used:       rec.Used,
			Expires:    rec.Expires,
			ID:         rec.ID,
			DeviceName: rec.DeviceName,
			LastUsedAt: rec.LastUsedAt,
			Alias:      rec.Alias,
		})
	}
	sortGrants(out)
	return out
}

// validateNewGrant 校验新授权参数的合法性。
func validateNewGrant(g Grant) error {
	if g.Count < 0 || g.Used < 0 || g.Expires < 0 || g.LastUsedAt < 0 {
		return errors.New("grants: 次数与时间不能为负数")
	}
	if g.Count > 0 && g.Used > g.Count {
		return errors.New("grants: 已用次数不能超过总次数")
	}
	if err := validateFieldSizes(g.Kind, g.Name, g.DeviceName, g.Token, g.ID); err != nil {
		return err
	}
	return validateAlias(g.Alias, g.Token)
}

// validateAlias 校验可选短链别名格式，并禁止别名与自定令牌组合。
func validateAlias(alias, token string) error {
	if alias == "" {
		return nil
	}
	if token != "" {
		return errors.New("grants: 短链别名必须使用随机令牌")
	}
	if !validAlias(alias) {
		return errors.New("grants: 短链别名格式无效")
	}
	return nil
}

// validAlias 判断别名是否为 3-32 位小写字母数字连字符且首尾为字母数字。
func validAlias(alias string) bool {
	if len(alias) < minAliasBytes || len(alias) > maxAliasBytes {
		return false
	}
	if !aliasEdge(alias[0]) || !aliasEdge(alias[len(alias)-1]) {
		return false
	}
	for i := 1; i < len(alias)-1; i++ {
		if !aliasChar(alias[i]) {
			return false
		}
	}
	return true
}

// aliasEdge 判断字节是否为别名允许的字母或数字边界字符。
func aliasEdge(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// aliasChar 判断字节是否为别名允许的字母、数字或连字符。
func aliasChar(c byte) bool {
	return aliasEdge(c) || c == '-'
}

// validateFieldSizes 校验授权文本字段的字节长度上限。
func validateFieldSizes(kind, name, deviceName, token, id string) error {
	if len(kind) > maxKindBytes || len(name) > maxNameBytes {
		return errors.New("grants: 授权类别或名称超过长度限制")
	}
	if len(deviceName) > maxDeviceNameBytes {
		return errors.New("grants: 设备名称超过长度限制")
	}
	if len(token) > maxTokenBytes {
		return errors.New("grants: 令牌超过长度限制")
	}
	if len(id) > maxIDBytes {
		return errors.New("grants: 授权 ID 超过长度限制")
	}
	return nil
}

// chooseToken 在调用方提供明文时直接使用，否则生成不冲突的随机令牌。
func (s *Store) chooseToken(provided string) (string, error) {
	if provided != "" {
		if _, exists := s.grants[hashToken(provided)]; exists {
			return "", errors.New("grants: 令牌已存在")
		}
		return provided, nil
	}
	for i := 0; i < 8; i++ {
		token, err := randomToken()
		if err != nil {
			return "", err
		}
		if _, exists := s.grants[hashToken(token)]; !exists {
			return token, nil
		}
	}
	return "", errors.New("grants: 无法生成唯一随机令牌")
}

// chooseID 在调用方提供 ID 时校验唯一性，否则生成独立随机授权 ID。
func (s *Store) chooseID(provided string) (string, error) {
	if provided != "" {
		if _, rec := s.findByIDLocked(provided); rec != nil {
			return "", errors.New("grants: 授权 ID 已存在")
		}
		return provided, nil
	}
	for i := 0; i < 8; i++ {
		id, err := randomID()
		if err != nil {
			return "", err
		}
		if _, rec := s.findByIDLocked(id); rec == nil {
			return id, nil
		}
	}
	return "", errors.New("grants: 无法生成唯一授权 ID")
}

// randomToken 生成 URL 安全的随机令牌字符串。
func randomToken() (string, error) {
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("grants: 生成随机令牌失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// randomID 生成 URL 安全的随机非敏感授权 ID。
func randomID() (string, error) {
	buf := make([]byte, idBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("grants: 生成授权 ID 失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// insertLocked 在持锁状态下插入记录并持久化，失败时回滚内存状态。
func (s *Store) insertLocked(rec *record) error {
	if len(s.grants) >= maxRecords {
		return errors.New("grants: 授权记录数量超过上限")
	}
	if rec.Alias != "" {
		if _, exists := s.aliases[rec.Alias]; exists {
			return errors.New("grants: 短链别名已存在")
		}
	}
	s.relinkLocked(rec.Digest, rec)
	if err := s.persistLocked(); err != nil {
		s.unlinkLocked(rec.Digest, rec)
		return err
	}
	return nil
}

// usable 判断授权在给定 Unix 秒时间是否仍可核销。
func usable(rec *record, now int64) bool {
	if rec.Expires > 0 && now >= rec.Expires {
		return false
	}
	return rec.Count == 0 || rec.Used < rec.Count
}

// hashToken 计算令牌的 SHA-256 十六进制摘要。
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// sortGrants 按类别、名称和过期时间稳定排序授权列表。
func sortGrants(list []Grant) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Kind != list[j].Kind {
			return list[i].Kind < list[j].Kind
		}
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].Expires < list[j].Expires
	})
}

// load 读取并校验持久化文件，文件不存在时保持空存储。
func (s *Store) load() error {
	f, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("grants: 打开存储文件失败: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("grants: 读取存储文件信息失败: %w", err)
	}
	if info.Size() > maxStoreBytes {
		return errors.New("grants: 存储文件超过大小限制")
	}
	return s.decode(f)
}

// decode 从读取器解析存储文件并填充内存索引。
func (s *Store) decode(r io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(r, maxStoreBytes+1))
	if err != nil {
		return fmt.Errorf("grants: 读取存储文件失败: %w", err)
	}
	if int64(len(data)) > maxStoreBytes {
		return errors.New("grants: 存储文件超过大小限制")
	}
	var df diskFile
	if err := json.Unmarshal(data, &df); err != nil {
		return fmt.Errorf("grants: 解析存储文件失败: %w", err)
	}
	if err := validateDiskFile(&df); err != nil {
		return err
	}
	return s.loadRecords(df.Grants)
}

// validateDiskFile 校验存储文件版本与记录数量上限。
func validateDiskFile(df *diskFile) error {
	if df.Version != 0 && df.Version != storeVersion {
		return fmt.Errorf("grants: 不支持的存储版本 %d", df.Version)
	}
	if len(df.Grants) > maxRecords {
		return errors.New("grants: 存储记录数量超过上限")
	}
	return nil
}

// loadRecords 校验记录唯一性并写入内存索引。
func (s *Store) loadRecords(records []*record) error {
	ids := make(map[string]struct{}, len(records))
	for _, rec := range records {
		if err := validateRecord(rec); err != nil {
			return err
		}
		if _, dup := s.grants[rec.Digest]; dup {
			return errors.New("grants: 存储中存在重复令牌摘要")
		}
		if err := addRecordID(ids, rec); err != nil {
			return err
		}
		if err := s.addRecordAlias(rec); err != nil {
			return err
		}
		s.grants[rec.Digest] = rec
	}
	return nil
}

// addRecordAlias 校验并登记记录别名，确保同一存储内别名唯一。
func (s *Store) addRecordAlias(rec *record) error {
	if rec.Alias == "" {
		return nil
	}
	if _, dup := s.aliases[rec.Alias]; dup {
		return errors.New("grants: 存储中存在重复短链别名")
	}
	s.aliases[rec.Alias] = rec.Digest
	return nil
}

// addRecordID 检查授权 ID 是否重复并登记到已用集合。
func addRecordID(ids map[string]struct{}, rec *record) error {
	if rec.ID == "" {
		return nil
	}
	if _, dup := ids[rec.ID]; dup {
		return errors.New("grants: 存储中存在重复授权 ID")
	}
	ids[rec.ID] = struct{}{}
	return nil
}

// ensureIDs 为旧版缺失授权 ID 的记录补发随机 ID 并原子持久化迁移结果。
func (s *Store) ensureIDs() error {
	changed := false
	for _, rec := range s.grants {
		if rec.ID != "" {
			continue
		}
		id, err := s.chooseID("")
		if err != nil {
			return err
		}
		rec.ID = id
		changed = true
	}
	if !changed {
		return nil
	}
	return s.persistLocked()
}

// validateRecord 校验单条持久化记录字段是否合法。
func validateRecord(rec *record) error {
	if rec == nil || rec.Digest == "" {
		return errors.New("grants: 存储记录缺少令牌摘要")
	}
	if rec.Count < 0 || rec.Used < 0 || rec.Expires < 0 || rec.LastUsedAt < 0 {
		return errors.New("grants: 存储记录包含负数")
	}
	if rec.Count > 0 && rec.Used > rec.Count {
		return errors.New("grants: 存储记录已用次数超过总次数")
	}
	if err := validateFieldSizes(rec.Kind, rec.Name, rec.DeviceName, "", rec.ID); err != nil {
		return err
	}
	return validateStoredAlias(rec.Alias)
}

// validateStoredAlias 校验持久化记录中的可选别名格式。
func validateStoredAlias(alias string) error {
	if alias != "" && !validAlias(alias) {
		return errors.New("grants: 存储记录短链别名格式无效")
	}
	return nil
}

// persistLocked 在持锁状态下将当前记录同步原子写入磁盘。
func (s *Store) persistLocked() error {
	data, err := s.encodeLocked()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".grants-*.tmp")
	if err != nil {
		return fmt.Errorf("grants: 创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	if err := writeTemp(tmp, data, tmpName); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("grants: 替换存储文件失败: %w", err)
	}
	return syncDir(s.dir)
}

// encodeLocked 将持锁状态编码为磁盘格式的 JSON 数据。
func (s *Store) encodeLocked() ([]byte, error) {
	if len(s.grants) > maxRecords {
		return nil, errors.New("grants: 授权记录数量超过上限")
	}
	df := diskFile{Version: storeVersion, Grants: make([]*record, 0, len(s.grants))}
	for _, rec := range s.grants {
		df.Grants = append(df.Grants, rec)
	}
	sort.Slice(df.Grants, func(i, j int) bool {
		return df.Grants[i].Digest < df.Grants[j].Digest
	})
	data, err := json.Marshal(df)
	if err != nil {
		return nil, fmt.Errorf("grants: 编码存储数据失败: %w", err)
	}
	if len(data) > maxStoreBytes {
		return nil, errors.New("grants: 编码后的存储数据超过大小限制")
	}
	return data, nil
}

// writeTemp 写入并同步临时文件，随后关闭句柄；失败时清理临时文件。
func writeTemp(f *os.File, data []byte, name string) error {
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		_ = os.Remove(name)
		return fmt.Errorf("grants: 设置临时文件权限失败: %w", err)
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(name)
		return fmt.Errorf("grants: 写入存储文件失败: %w", werr)
	}
	return nil
}

// syncDir 同步目录元数据，确保重命名结果持久化；不支持时忽略。
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("grants: 打开存储目录失败: %w", err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) {
		return fmt.Errorf("grants: 同步存储目录失败: %w", err)
	}
	return nil
}
