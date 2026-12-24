package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/script-hub-org/script-hub/internal/config"
)

const (
	passkeyMaxCredentials = 32
	passkeyFileLimit      = 512 << 10
	passkeyFileMode       = 0600
	passkeyStoreName      = "stepout-passkeys.json"
)

var (
	errPasskeyStoreCorrupt = errors.New("passkey store corrupt")
	errPasskeyStoreFull    = errors.New("passkey store full")
	errPasskeyDuplicate    = errors.New("passkey already exists")
	errPasskeyNotFound     = errors.New("passkey not found")
)

// passkeyRecord 描述单个已注册凭据及其展示元数据。
type passkeyRecord struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	CreatedAt  time.Time           `json:"createdAt"`
	Credential webauthn.Credential `json:"credential"`
}

// passkeyFile 描述持久化到磁盘的凭据文件结构。
type passkeyFile struct {
	Version   int             `json:"version"`
	KeyDigest string          `json:"keyDigest"`
	Records   []passkeyRecord `json:"records"`
}

// passkeyView 描述列表接口返回的脱敏凭据条目。
type passkeyView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// passkeyStore 保存并原子持久化有界凭据，所有访问由互斥锁保护。
type passkeyStore struct {
	mu        sync.Mutex
	path      string
	keyDigest string
	records   []passkeyRecord
	corrupt   bool
}

// passkeyKeyDigest 计算主管理密钥摘要，用于在密钥轮换后使旧凭据失效。
func passkeyKeyDigest(key string) string {
	sum := sha256.Sum256([]byte("stepout-passkey-key-v1|" + key))
	return hex.EncodeToString(sum[:])
}

// newPasskeyStore 创建凭据存储并尝试从磁盘恢复与当前密钥匹配的记录。
func newPasskeyStore(cfg *config.Config) *passkeyStore {
	path := ""
	if cfg.ManagerDataDir != "" {
		path = filepath.Join(cfg.ManagerDataDir, passkeyStoreName)
	}
	st := &passkeyStore{path: path, keyDigest: passkeyKeyDigest(cfg.ManagerBackendKey)}
	st.load()
	return st
}

// load 读取有界凭据文件，密钥摘要不匹配时视为轮换失效而不覆盖原文件。
func (st *passkeyStore) load() {
	if st.path == "" {
		return
	}
	raw, err := readPasskeyFile(st.path)
	if err != nil {
		if !os.IsNotExist(err) {
			st.corrupt = true
		}
		return
	}
	var saved passkeyFile
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Version != 1 {
		st.corrupt = true
		return
	}
	if saved.KeyDigest != st.keyDigest {
		return
	}
	for _, rec := range saved.Records {
		if !validPasskeyRecord(rec) {
			continue
		}
		if len(st.records) >= passkeyMaxCredentials {
			break
		}
		st.records = append(st.records, rec)
	}
}

// validPasskeyRecord 判断持久化凭据记录字段是否完整且长度受限。
func validPasskeyRecord(rec passkeyRecord) bool {
	if rec.ID == "" || len(rec.ID) > 512 || len(rec.Credential.ID) == 0 {
		return false
	}
	return validPasskeyName(rec.Name)
}

// readPasskeyFile 以大小上限读取凭据文件，超限时拒绝解析。
func readPasskeyFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, passkeyFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > passkeyFileLimit {
		return nil, errPasskeyStoreCorrupt
	}
	return raw, nil
}

// snapshot 返回当前凭据记录的深拷贝切片，存储损坏时返回错误。
func (st *passkeyStore) snapshot() ([]passkeyRecord, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return nil, errPasskeyStoreCorrupt
	}
	out := make([]passkeyRecord, len(st.records))
	copy(out, st.records)
	return out, nil
}

// list 返回按创建时间排序的脱敏凭据列表，空列表序列化为 JSON 数组。
func (st *passkeyStore) list() ([]passkeyView, error) {
	records, err := st.snapshot()
	if err != nil {
		return nil, err
	}
	views := make([]passkeyView, 0, len(records))
	for _, rec := range records {
		views = append(views, passkeyView{ID: rec.ID, Name: rec.Name, CreatedAt: rec.CreatedAt})
	}
	sort.Slice(views, func(i, j int) bool {
		if !views[i].CreatedAt.Equal(views[j].CreatedAt) {
			return views[i].CreatedAt.Before(views[j].CreatedAt)
		}
		return views[i].ID < views[j].ID
	})
	return views, nil
}

// add 追加新凭据并原子落盘，写盘失败时回滚内存状态。
func (st *passkeyStore) add(name string, cred webauthn.Credential, now time.Time) (passkeyView, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return passkeyView{}, errPasskeyStoreCorrupt
	}
	if len(st.records) >= passkeyMaxCredentials {
		return passkeyView{}, errPasskeyStoreFull
	}
	id := base64.RawURLEncoding.EncodeToString(cred.ID)
	if passkeyRecordIndex(st.records, id) >= 0 {
		return passkeyView{}, errPasskeyDuplicate
	}
	rec := passkeyRecord{ID: id, Name: name, CreatedAt: now.UTC(), Credential: cred}
	old := st.cloneRecordsLocked()
	st.records = append(st.records, rec)
	if err := st.saveLocked(); err != nil {
		st.records = old
		return passkeyView{}, err
	}
	return passkeyView{ID: rec.ID, Name: rec.Name, CreatedAt: rec.CreatedAt}, nil
}

// delete 按凭据标识删除记录并原子落盘，写盘失败时回滚内存状态。
func (st *passkeyStore) delete(id string) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return false, errPasskeyStoreCorrupt
	}
	idx := passkeyRecordIndex(st.records, id)
	if idx < 0 {
		return false, nil
	}
	old := st.cloneRecordsLocked()
	st.records = append(st.records[:idx], st.records[idx+1:]...)
	if err := st.saveLocked(); err != nil {
		st.records = old
		return false, err
	}
	return true, nil
}

// update 以验证后更新的凭据替换同名记录并原子落盘，写盘失败时回滚。
func (st *passkeyStore) update(cred webauthn.Credential) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return errPasskeyStoreCorrupt
	}
	idx := passkeyRecordIndex(st.records, base64.RawURLEncoding.EncodeToString(cred.ID))
	if idx < 0 {
		return errPasskeyNotFound
	}
	old := st.cloneRecordsLocked()
	st.records[idx].Credential = cred
	if err := st.saveLocked(); err != nil {
		st.records = old
		return err
	}
	return nil
}

// passkeyRecordIndex 按凭据标识查找记录下标，未找到返回 -1。
func passkeyRecordIndex(records []passkeyRecord, id string) int {
	for i := range records {
		if records[i].ID == id {
			return i
		}
	}
	return -1
}

// cloneRecordsLocked 复制当前凭据记录切片以支持写盘失败回滚。
func (st *passkeyStore) cloneRecordsLocked() []passkeyRecord {
	out := make([]passkeyRecord, len(st.records))
	copy(out, st.records)
	return out
}

// saveLocked 序列化并以 0600 权限原子替换凭据文件。
func (st *passkeyStore) saveLocked() error {
	if st.corrupt {
		return errPasskeyStoreCorrupt
	}
	if st.path == "" {
		return errors.New("passkey store path empty")
	}
	data, err := json.Marshal(passkeyFile{Version: 1, KeyDigest: st.keyDigest, Records: st.records})
	if err != nil {
		return err
	}
	return writePasskeyFileAtomic(st.path, data)
}

// writePasskeyFileAtomic 在受限目录中写入临时文件并原子替换目标文件。
func writePasskeyFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stepout-passkeys-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := writePasskeyTemp(tmp, data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// writePasskeyTemp 设置临时文件权限、写入内容并同步落盘。
func writePasskeyTemp(tmp *os.File, data []byte) error {
	if err := tmp.Chmod(passkeyFileMode); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	return tmp.Sync()
}
