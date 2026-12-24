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
	// tokenBytes 是自动生成令牌的随机字节数。
	tokenBytes = 32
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
}

// record 是磁盘与内存中保存的授权记录，仅保存令牌摘要而不保存明文。
type record struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Digest  string `json:"digest"`
	Count   int    `json:"count"`
	Used    int    `json:"used"`
	Expires int64  `json:"expires"`
}

// diskFile 是授权存储的磁盘文件结构。
type diskFile struct {
	Version int       `json:"version"`
	Grants  []*record `json:"grants"`
}

// Store 是并发安全、持久化的限次令牌授权存储。
type Store struct {
	mu     sync.Mutex
	dir    string
	path   string
	grants map[string]*record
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
		dir:    dir,
		path:   filepath.Join(dir, storeFileName),
		grants: make(map[string]*record),
	}
	if err := s.load(); err != nil {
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
	rec := &record{
		Kind:    g.Kind,
		Name:    g.Name,
		Digest:  hashToken(token),
		Count:   g.Count,
		Used:    g.Used,
		Expires: g.Expires,
	}
	if err := s.insertLocked(rec); err != nil {
		return Grant{}, err
	}
	result := g
	result.Token = token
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
	if !usable(rec, time.Now().Unix()) {
		return false
	}
	oldUsed := rec.Used
	rec.Used++
	if err := s.persistLocked(); err != nil {
		rec.Used = oldUsed
		return false
	}
	return true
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
	delete(s.grants, digest)
	if err := s.persistLocked(); err != nil {
		s.grants[digest] = rec
		return err
	}
	return nil
}

// List 返回所有授权的脱敏副本，Token 字段始终为空且不暴露内部状态。
func (s *Store) List() []Grant {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Grant, 0, len(s.grants))
	for _, rec := range s.grants {
		out = append(out, Grant{
			Kind:    rec.Kind,
			Name:    rec.Name,
			Count:   rec.Count,
			Used:    rec.Used,
			Expires: rec.Expires,
		})
	}
	sortGrants(out)
	return out
}

// validateNewGrant 校验新授权参数的合法性。
func validateNewGrant(g Grant) error {
	if g.Count < 0 || g.Used < 0 || g.Expires < 0 {
		return errors.New("grants: 次数与过期时间不能为负数")
	}
	if g.Count > 0 && g.Used > g.Count {
		return errors.New("grants: 已用次数不能超过总次数")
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

// randomToken 生成 URL 安全的随机令牌字符串。
func randomToken() (string, error) {
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("grants: 生成随机令牌失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// insertLocked 在持锁状态下插入记录并持久化，失败时回滚内存状态。
func (s *Store) insertLocked(rec *record) error {
	s.grants[rec.Digest] = rec
	if err := s.persistLocked(); err != nil {
		delete(s.grants, rec.Digest)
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
	if df.Version != 0 && df.Version != storeVersion {
		return fmt.Errorf("grants: 不支持的存储版本 %d", df.Version)
	}
	for _, rec := range df.Grants {
		if err := validateRecord(rec); err != nil {
			return err
		}
		if _, dup := s.grants[rec.Digest]; dup {
			return errors.New("grants: 存储中存在重复令牌摘要")
		}
		s.grants[rec.Digest] = rec
	}
	return nil
}

// validateRecord 校验单条持久化记录字段是否合法。
func validateRecord(rec *record) error {
	if rec == nil || rec.Digest == "" {
		return errors.New("grants: 存储记录缺少令牌摘要")
	}
	if rec.Count < 0 || rec.Used < 0 || rec.Expires < 0 {
		return errors.New("grants: 存储记录包含负数")
	}
	if rec.Count > 0 && rec.Used > rec.Count {
		return errors.New("grants: 存储记录已用次数超过总次数")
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
