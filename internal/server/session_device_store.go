package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/script-hub-org/script-hub/internal/config"
)

const (
	sessionMaxEntries = 256
	sessionFileLimit  = 512 << 10
	sessionFileMode   = 0600
)

var (
	errSessionStoreFull    = errors.New("session store full")
	errSessionStoreCorrupt = errors.New("session store corrupt")
)

// sessionRecord 描述单个登录会话的有界元数据，不保存明文凭据。
type sessionRecord struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	Device    string `json:"device"`
	Revoked   bool   `json:"revoked,omitempty"`
	Legacy    bool   `json:"legacy,omitempty"`
}

// sessionFile 描述持久化到磁盘的会话文件结构。
type sessionFile struct {
	Version  int             `json:"version"`
	Sessions []sessionRecord `json:"sessions"`
}

// sessionView 描述会话列表接口返回的单个会话。
type sessionView struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Current   bool      `json:"current"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Device    string    `json:"device"`
}

// sessionListResponse 描述会话列表接口的响应结构。
type sessionListResponse struct {
	Sessions         []sessionView `json:"sessions"`
	CurrentSessionID string        `json:"currentSessionId,omitempty"`
}

// sessionStore 保存并原子持久化有界会话元数据，所有访问由互斥锁保护。
type sessionStore struct {
	mu      sync.Mutex
	path    string
	records map[string]sessionRecord
	corrupt bool
}

// newSessionStore 创建会话存储并尝试从磁盘恢复已有记录。
func newSessionStore(cfg *config.Config) *sessionStore {
	path := filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json")
	st := &sessionStore{path: path, records: map[string]sessionRecord{}}
	st.load()
	return st
}

// load 读取有界会话文件并过滤过期或非法记录，解析失败时标记损坏且不覆盖原文件。
func (st *sessionStore) load() {
	raw, err := readSessionFile(st.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("会话存储读取失败: %v", err)
			st.corrupt = true
		}
		return
	}
	var saved sessionFile
	if err := json.Unmarshal(raw, &saved); err != nil {
		log.Printf("会话存储解析失败: %v", err)
		st.corrupt = true
		return
	}
	if saved.Version != 1 {
		log.Printf("会话存储版本不支持: %d", saved.Version)
		st.corrupt = true
		return
	}
	now := time.Now().Unix()
	for _, rec := range saved.Sessions {
		if !validSessionRecord(rec, now) {
			continue
		}
		if len(st.records) >= sessionMaxEntries {
			break
		}
		st.records[rec.ID] = rec
	}
}

// validSessionRecord 判断持久化会话记录是否仍有效且角色合法。
func validSessionRecord(rec sessionRecord, now int64) bool {
	if rec.ID == "" || rec.ExpiresAt <= now {
		return false
	}
	return rec.Role == sessionRoleMain || rec.Role == sessionRoleSubstore
}

// readSessionFile 以大小上限读取会话文件，超限时拒绝解析。
func readSessionFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, sessionFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > sessionFileLimit {
		return nil, fmt.Errorf("session store exceeds limit")
	}
	return raw, nil
}

// saveLocked 以 0600 权限和原子替换方式持久化会话文件，损坏存储拒绝覆盖。
func (st *sessionStore) saveLocked() error {
	if st.corrupt {
		return errSessionStoreCorrupt
	}
	if st.path == "" {
		return errors.New("session store path empty")
	}
	data, err := st.marshalLocked()
	if err != nil {
		return err
	}
	return writeSessionFileAtomic(st.path, data)
}

// marshalLocked 按创建时间与标识排序后序列化会话文件。
func (st *sessionStore) marshalLocked() ([]byte, error) {
	rows := make([]sessionRecord, 0, len(st.records))
	for _, rec := range st.records {
		rows = append(rows, rec)
	}
	sort.Slice(rows, func(i, j int) bool {
		return sessionRecordLess(rows[i], rows[j])
	})
	return json.Marshal(sessionFile{Version: 1, Sessions: rows})
}

// sessionRecordLess 定义会话记录的稳定排序规则。
func sessionRecordLess(a, b sessionRecord) bool {
	if a.CreatedAt != b.CreatedAt {
		return a.CreatedAt < b.CreatedAt
	}
	return a.ID < b.ID
}

// writeSessionFileAtomic 在目标目录创建受限临时文件并原子替换目标文件。
func writeSessionFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stepout-sessions-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := writeSessionTemp(tmp, data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// writeSessionTemp 设置临时文件权限、写入内容并同步落盘。
func writeSessionTemp(tmp *os.File, data []byte) error {
	if err := tmp.Chmod(sessionFileMode); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	return tmp.Sync()
}

// snapshotLocked 复制当前会话记录以支持写盘失败回滚。
func (st *sessionStore) snapshotLocked() map[string]sessionRecord {
	snapshot := make(map[string]sessionRecord, len(st.records))
	for id, rec := range st.records {
		snapshot[id] = rec
	}
	return snapshot
}

// restoreLocked 在写盘失败后恢复会话记录快照。
func (st *sessionStore) restoreLocked(snapshot map[string]sessionRecord) {
	st.records = snapshot
}

// pruneLocked 删除已过期会话记录并返回是否有改动。
func (st *sessionStore) pruneLocked(now time.Time) bool {
	cutoff := now.Unix()
	changed := false
	for id, rec := range st.records {
		if rec.ExpiresAt <= cutoff {
			delete(st.records, id)
			changed = true
		}
	}
	return changed
}

// create 生成随机会话标识并持久化对应元数据，写盘失败回滚。
func (st *sessionStore) create(role string, exp int64, device string, now time.Time) ([]byte, error) {
	raw, err := newSessionID()
	if err != nil {
		return nil, err
	}
	key := sessionRecordID(raw)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return nil, errSessionStoreCorrupt
	}
	st.pruneLocked(now)
	if len(st.records) >= sessionMaxEntries {
		return nil, errSessionStoreFull
	}
	snapshot := st.snapshotLocked()
	st.records[key] = sessionRecord{
		ID: key, Role: role, CreatedAt: now.Unix(), ExpiresAt: exp,
		Device: shortDeviceDescription(device),
	}
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return nil, err
	}
	return raw, nil
}

// validateExisting 仅校验已存在的新格式会话记录，不创建或重建记录。
func (st *sessionStore) validateExisting(key, role string, exp int64, now time.Time) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return false
	}
	st.pruneLocked(now)
	rec, ok := st.records[key]
	if !ok {
		return false
	}
	return !rec.Revoked && rec.Role == role && rec.ExpiresAt == exp
}

// migrateLegacy 仅将合法旧格式令牌迁移为持久化会话，不重建已撤销记录。
func (st *sessionStore) migrateLegacy(key, role string, exp int64, now time.Time, device string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return false
	}
	st.pruneLocked(now)
	if rec, ok := st.records[key]; ok {
		if rec.Revoked || rec.Role != role || rec.ExpiresAt != exp {
			return false
		}
		return true
	}
	if len(st.records) >= sessionMaxEntries {
		return false
	}
	snapshot := st.snapshotLocked()
	st.records[key] = sessionRecord{
		ID: key, Role: role, CreatedAt: legacyCreatedAt(exp, now), ExpiresAt: exp,
		Device: shortDeviceDescription(device), Legacy: true,
	}
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return false
	}
	return true
}

// legacyCreatedAt 按 30 天有效期反推旧令牌的近似创建时间。
func legacyCreatedAt(exp int64, now time.Time) int64 {
	created := exp - int64(sessionTTL/time.Second)
	if created <= 0 || created > now.Unix() {
		return now.Unix()
	}
	return created
}

// revoke 撤销会话；新格式删除记录释放额度，旧格式保留撤销墓碑至过期，写盘失败回滚。
func (st *sessionStore) revoke(key, role string, exp int64, now time.Time, device string, legacy bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return errSessionStoreCorrupt
	}
	st.pruneLocked(now)
	if !legacy {
		return st.revokeNewLocked(key, role)
	}
	return st.revokeLegacyLocked(key, role, exp, now, device)
}

// revokeNewLocked 删除已存在的新格式会话并在写盘失败时回滚。
func (st *sessionStore) revokeNewLocked(key, role string) error {
	rec, ok := st.records[key]
	if !ok || rec.Role != role {
		return nil
	}
	snapshot := st.snapshotLocked()
	delete(st.records, key)
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return err
	}
	return nil
}

// revokeLegacyLocked 将旧格式会话标记为撤销墓碑，必要时淘汰最旧记录，失败回滚。
func (st *sessionStore) revokeLegacyLocked(key, role string, exp int64, now time.Time, device string) error {
	rec, ok := st.records[key]
	if ok {
		return st.revokeExistingLegacyLocked(key, rec, role)
	}
	snapshot := st.snapshotLocked()
	if len(st.records) >= sessionMaxEntries && !st.evictOldestLocked() {
		return errSessionStoreFull
	}
	st.records[key] = sessionRecord{
		ID: key, Role: role, CreatedAt: legacyCreatedAt(exp, now), ExpiresAt: exp,
		Device: shortDeviceDescription(device), Revoked: true, Legacy: true,
	}
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return err
	}
	return nil
}

// revokeExistingLegacyLocked 更新已存在旧会话的撤销墓碑，写盘失败回滚。
func (st *sessionStore) revokeExistingLegacyLocked(key string, rec sessionRecord, role string) error {
	if rec.Role != role || rec.Revoked {
		return nil
	}
	snapshot := st.snapshotLocked()
	rec.Revoked = true
	rec.Legacy = true
	st.records[key] = rec
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return err
	}
	return nil
}

// evictOldestLocked 淘汰最旧未撤销记录，绝不淘汰撤销墓碑。
func (st *sessionStore) evictOldestLocked() bool {
	var oldestID string
	var oldest int64
	for id, rec := range st.records {
		if rec.Revoked {
			continue
		}
		if oldestID == "" || rec.CreatedAt < oldest || (rec.CreatedAt == oldest && id < oldestID) {
			oldestID, oldest = id, rec.CreatedAt
		}
	}
	if oldestID == "" {
		return false
	}
	delete(st.records, oldestID)
	return true
}

// revokeByID 按同角色会话摘要撤销；新格式删除记录，旧格式保留墓碑，失败回滚。
func (st *sessionStore) revokeByID(id, role string, now time.Time) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return false, errSessionStoreCorrupt
	}
	st.pruneLocked(now)
	rec, ok := st.records[id]
	if !ok || rec.Role != role {
		return false, nil
	}
	if rec.Revoked {
		return true, nil
	}
	snapshot := st.snapshotLocked()
	if rec.Legacy {
		rec.Revoked = true
		st.records[id] = rec
	} else {
		delete(st.records, id)
	}
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return true, err
	}
	return true, nil
}

// list 返回指定角色未撤销且未过期的会话视图列表，存储损坏时返回错误。
func (st *sessionStore) list(role, currentID string, now time.Time) ([]sessionView, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return nil, errSessionStoreCorrupt
	}
	st.pruneLocked(now)
	rows := make([]sessionView, 0)
	for _, rec := range st.records {
		if rec.Role != role || rec.Revoked {
			continue
		}
		rows = append(rows, sessionView{
			ID: rec.ID, Role: rec.Role, Current: rec.ID == currentID,
			CreatedAt: time.Unix(rec.CreatedAt, 0).UTC(),
			ExpiresAt: time.Unix(rec.ExpiresAt, 0).UTC(),
			Device:    rec.Device,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].CreatedAt.After(rows[j].CreatedAt)
	})
	return rows, nil
}
