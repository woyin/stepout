package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/script-hub-org/script-hub/internal/config"
)

const (
	scopedAdminPath        = "/api/v1/api-tokens"
	scopedTokenFileName    = "stepout-api-tokens.json"
	scopedTokenFileLimit   = 512 << 10
	scopedTokenMaxEntries  = 256
	scopedTokenFileMode    = 0600
	scopedTokenDirMode     = 0700
	scopedTokenMaxNameLen  = 128
	scopedTokenRequestMax  = 16 << 10
	scopedTokenDaysMax     = 365
	scopedTokenPrefix      = "stp_"
	scopedTokenKeyDomain   = "stepout-api-token-key-v1"
	scopedTokenValueDomain = "stepout-api-token-v1"
)

var (
	errScopedStoreFull    = errors.New("scoped token store full")
	errScopedStoreCorrupt = errors.New("scoped token store corrupt")
	errScopedNotFound     = errors.New("scoped token not found")
	errScopedInvalid      = errors.New("invalid scoped token request")
	scopedResourcePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// scopedTokenInput 描述管理员签发自动化令牌的请求体。
type scopedTokenInput struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	ResourceID string `json:"resourceId"`
	Permission string `json:"permission"`
	Days       int    `json:"days"`
}

// scopedTokenRecord 描述持久化的令牌元数据，仅保存凭据摘要而非明文。
type scopedTokenRecord struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	ResourceID string `json:"resourceId"`
	Permission string `json:"permission"`
	Role       string `json:"role"`
	KeyDigest  string `json:"keyDigest"`
	Digest     string `json:"digest"`
	CreatedAt  int64  `json:"createdAt"`
	ExpiresAt  int64  `json:"expiresAt"`
	LastUsedAt int64  `json:"lastUsedAt,omitempty"`
	Used       bool   `json:"used,omitempty"`
}

// scopedTokenFile 描述落盘的令牌文件结构。
type scopedTokenFile struct {
	Version int                 `json:"version"`
	Tokens  []scopedTokenRecord `json:"tokens"`
}

// scopedTokenView 描述令牌列表接口返回的裸数组元素。
type scopedTokenView struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	ResourceID string  `json:"resourceId"`
	Permission string  `json:"permission"`
	ExpiresAt  string  `json:"expiresAt"`
	LastUsedAt *string `json:"lastUsedAt"`
	Used       bool    `json:"used"`
}

// scopedIssued 描述签发接口返回的裸凭据响应。
type scopedIssued struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

// scopedTokenStore 以互斥锁保护有界令牌记录并原子持久化。
type scopedTokenStore struct {
	mu      sync.Mutex
	path    string
	records map[string]scopedTokenRecord
	corrupt bool
}

// scopedTokensPath 返回令牌存储文件在管理数据目录下的完整路径。
func scopedTokensPath(cfg *config.Config) string {
	return filepath.Join(cfg.ManagerDataDir, scopedTokenFileName)
}

// newScopedTokenStore 创建令牌存储并尝试恢复既有记录。
func newScopedTokenStore(cfg *config.Config) *scopedTokenStore {
	st := &scopedTokenStore{path: scopedTokensPath(cfg), records: map[string]scopedTokenRecord{}}
	st.load()
	return st
}

// scopedKeyDigest 计算管理密钥的带域摘要，用于轮换隔离。
func scopedKeyDigest(key string) string {
	sum := sha256.Sum256([]byte(scopedTokenKeyDomain + "\x00" + key))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// scopedTokenDigest 计算高熵令牌的摘要，落盘与索引均只使用摘要。
func scopedTokenDigest(token string) string {
	sum := sha256.Sum256([]byte(scopedTokenValueDomain + "\x00" + token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// newScopedCredential 生成随机标识、高熵令牌及其摘要。
func newScopedCredential() (string, string, string, error) {
	idRaw := make([]byte, 16)
	tokenRaw := make([]byte, 32)
	if _, err := rand.Read(idRaw); err != nil {
		return "", "", "", err
	}
	if _, err := rand.Read(tokenRaw); err != nil {
		return "", "", "", err
	}
	id := hex.EncodeToString(idRaw)
	token := scopedTokenPrefix + base64.RawURLEncoding.EncodeToString(tokenRaw)
	return id, token, scopedTokenDigest(token), nil
}

// validScopedName 校验名称非空、长度有界且不含控制字符。
func validScopedName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > scopedTokenMaxNameLen {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validScopedKind 校验令牌资源类型仅允许订阅或文件。
func validScopedKind(kind string) bool {
	return kind == "subscriptions" || kind == "files"
}

// validScopedPermission 校验权限仅允许只读或读写。
func validScopedPermission(permission string) bool {
	return permission == "read" || permission == "write"
}

// validScopedResourceID 校验资源标识长度与安全字符集。
func validScopedResourceID(id string) bool {
	return scopedResourcePattern.MatchString(id)
}

// validScopedRecord 判断持久化记录是否仍有效且字段合法。
func validScopedRecord(rec scopedTokenRecord, now int64) bool {
	if rec.ExpiresAt <= now {
		return false
	}
	return validScopedRecordFields(rec)
}

// validScopedRecordFields 校验持久化记录的固定字段。
func validScopedRecordFields(rec scopedTokenRecord) bool {
	if rec.ID == "" || rec.Digest == "" || rec.KeyDigest == "" {
		return false
	}
	if rec.Role != sessionRoleMain && rec.Role != sessionRoleSubstore {
		return false
	}
	if !validScopedName(rec.Name) || !validScopedKind(rec.Kind) || !validScopedPermission(rec.Permission) {
		return false
	}
	return validScopedResourceID(rec.ResourceID)
}

// load 读取有界令牌文件，损坏时标记并拒绝后续读写。
func (st *scopedTokenStore) load() {
	raw, err := readScopedTokenFile(st.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("自动化令牌存储读取失败: %v", err)
			st.corrupt = true
		}
		return
	}
	var saved scopedTokenFile
	if err := json.Unmarshal(raw, &saved); err != nil {
		log.Printf("自动化令牌存储解析失败: %v", err)
		st.corrupt = true
		return
	}
	if saved.Version != 1 {
		log.Printf("自动化令牌存储版本不支持: %d", saved.Version)
		st.corrupt = true
		return
	}
	st.loadRecords(saved.Tokens)
}

// loadRecords 过滤过期、非法和重复记录并装入内存索引。
func (st *scopedTokenStore) loadRecords(rows []scopedTokenRecord) {
	now := time.Now().Unix()
	for _, rec := range rows {
		if len(st.records) >= scopedTokenMaxEntries {
			break
		}
		if !validScopedRecord(rec, now) {
			continue
		}
		if _, exists := st.records[rec.Digest]; exists {
			continue
		}
		st.records[rec.Digest] = rec
	}
}

// readScopedTokenFile 以大小上限读取令牌文件，超限时拒绝解析。
func readScopedTokenFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, scopedTokenFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > scopedTokenFileLimit {
		return nil, fmt.Errorf("scoped token store exceeds limit")
	}
	return raw, nil
}

// saveLocked 以 0600 权限和原子替换方式持久化令牌文件。
func (st *scopedTokenStore) saveLocked() error {
	if st.corrupt {
		return errScopedStoreCorrupt
	}
	if st.path == "" {
		return errors.New("scoped token store path empty")
	}
	data, err := st.marshalLocked()
	if err != nil {
		return err
	}
	return writeScopedTokenFileAtomic(st.path, data)
}

// marshalLocked 按创建时间与标识稳定排序后序列化令牌文件。
func (st *scopedTokenStore) marshalLocked() ([]byte, error) {
	rows := make([]scopedTokenRecord, 0, len(st.records))
	for _, rec := range st.records {
		rows = append(rows, rec)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedAt != rows[j].CreatedAt {
			return rows[i].CreatedAt < rows[j].CreatedAt
		}
		return rows[i].ID < rows[j].ID
	})
	return json.Marshal(scopedTokenFile{Version: 1, Tokens: rows})
}

// writeScopedTokenFileAtomic 在受限目录创建临时文件并原子替换目标文件。
func writeScopedTokenFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, scopedTokenDirMode); err != nil {
		return err
	}
	if err := os.Chmod(dir, scopedTokenDirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stepout-api-tokens-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := writeScopedTemp(tmp, data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// writeScopedTemp 设置临时文件权限、写入内容并同步落盘。
func writeScopedTemp(tmp *os.File, data []byte) error {
	if err := tmp.Chmod(scopedTokenFileMode); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	return tmp.Sync()
}

// snapshotLocked 复制当前令牌记录以支持写盘失败回滚。
func (st *scopedTokenStore) snapshotLocked() map[string]scopedTokenRecord {
	snapshot := make(map[string]scopedTokenRecord, len(st.records))
	for digest, rec := range st.records {
		snapshot[digest] = rec
	}
	return snapshot
}

// restoreLocked 在写盘失败后恢复令牌记录快照。
func (st *scopedTokenStore) restoreLocked(snapshot map[string]scopedTokenRecord) {
	st.records = snapshot
}

// pruneLocked 删除已过期令牌记录并返回是否有改动。
func (st *scopedTokenStore) pruneLocked(now time.Time) bool {
	cutoff := now.Unix()
	changed := false
	for digest, rec := range st.records {
		if rec.ExpiresAt <= cutoff {
			delete(st.records, digest)
			changed = true
		}
	}
	return changed
}

// prepareCreateLocked 检查存储状态、清理过期记录并校验容量上限。
func (st *scopedTokenStore) prepareCreateLocked(now time.Time) error {
	if st.corrupt {
		return errScopedStoreCorrupt
	}
	st.pruneLocked(now)
	if len(st.records) >= scopedTokenMaxEntries {
		return errScopedStoreFull
	}
	return nil
}

// create 生成并持久化新令牌，写盘失败时回滚并仅返回一次明文。
func (st *scopedTokenStore) create(in scopedTokenInput, role, keyDigest string, now time.Time) (string, string, error) {
	id, token, digest, err := newScopedCredential()
	if err != nil {
		return "", "", err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.prepareCreateLocked(now); err != nil {
		return "", "", err
	}
	rec := scopedTokenRecord{
		ID: id, Name: in.Name, Kind: in.Kind, ResourceID: in.ResourceID,
		Permission: in.Permission, Role: role, KeyDigest: keyDigest, Digest: digest,
		CreatedAt: now.Unix(), ExpiresAt: now.Add(time.Duration(in.Days) * 24 * time.Hour).Unix(),
	}
	snapshot := st.snapshotLocked()
	st.records[digest] = rec
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return "", "", err
	}
	return id, token, nil
}

// lookup 按摘要查找未过期令牌，存储损坏时返回错误。
func (st *scopedTokenStore) lookup(token string, now time.Time) (scopedTokenRecord, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return scopedTokenRecord{}, errScopedStoreCorrupt
	}
	st.pruneLocked(now)
	rec, ok := st.records[scopedTokenDigest(token)]
	if !ok || rec.ExpiresAt <= now.Unix() {
		return scopedTokenRecord{}, errScopedNotFound
	}
	return rec, nil
}

// touch 记录令牌最近一次成功使用时间与已使用标记。
func (st *scopedTokenStore) touch(digest string, now time.Time) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return errScopedStoreCorrupt
	}
	rec, ok := st.records[digest]
	if !ok {
		return errScopedNotFound
	}
	snapshot := st.snapshotLocked()
	rec.Used = true
	rec.LastUsedAt = now.Unix()
	st.records[digest] = rec
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return err
	}
	return nil
}

// list 返回指定空间和密钥代际下未过期的令牌视图。
func (st *scopedTokenStore) list(role, keyDigest string, now time.Time) ([]scopedTokenView, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return nil, errScopedStoreCorrupt
	}
	st.pruneLocked(now)
	rows := make([]scopedTokenView, 0)
	for _, rec := range st.records {
		if rec.Role != role || rec.KeyDigest != keyDigest {
			continue
		}
		rows = append(rows, scopedTokenViewFromRecord(rec))
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows, nil
}

// scopedTokenViewFromRecord 将持久化记录转换为接口视图。
func scopedTokenViewFromRecord(rec scopedTokenRecord) scopedTokenView {
	view := scopedTokenView{
		ID: rec.ID, Name: rec.Name, Kind: rec.Kind, ResourceID: rec.ResourceID,
		Permission: rec.Permission, ExpiresAt: time.Unix(rec.ExpiresAt, 0).UTC().Format(time.RFC3339),
		Used: rec.Used,
	}
	if rec.LastUsedAt > 0 {
		text := time.Unix(rec.LastUsedAt, 0).UTC().Format(time.RFC3339)
		view.LastUsedAt = &text
	}
	return view
}

// revoke 撤销指定空间和密钥代际下的令牌，写盘失败时回滚。
func (st *scopedTokenStore) revoke(id, role, keyDigest string, now time.Time) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.corrupt {
		return errScopedStoreCorrupt
	}
	st.pruneLocked(now)
	digest := st.findDigestLocked(id, role, keyDigest)
	if digest == "" {
		return errScopedNotFound
	}
	snapshot := st.snapshotLocked()
	delete(st.records, digest)
	if err := st.saveLocked(); err != nil {
		st.restoreLocked(snapshot)
		return err
	}
	return nil
}

// findDigestLocked 在锁内按标识、角色与密钥代际定位令牌摘要。
func (st *scopedTokenStore) findDigestLocked(id, role, keyDigest string) string {
	for digest, rec := range st.records {
		if rec.ID == id && rec.Role == role && rec.KeyDigest == keyDigest {
			return digest
		}
	}
	return ""
}

// decodeScopedInput 限制请求体大小并严格解析单个 JSON 文档。
func decodeScopedInput(w http.ResponseWriter, r *http.Request) (scopedTokenInput, bool) {
	var in scopedTokenInput
	r.Body = http.MaxBytesReader(w, r.Body, scopedTokenRequestMax)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return in, false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return in, false
	}
	return in, true
}

// validateScopedInput 校验签发请求的名称、类型、权限与期限范围。
func validateScopedInput(in *scopedTokenInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if !validScopedName(in.Name) || !validScopedKind(in.Kind) {
		return errScopedInvalid
	}
	if !validScopedPermission(in.Permission) || in.Days < 1 || in.Days > scopedTokenDaysMax {
		return errScopedInvalid
	}
	if !validScopedResourceID(in.ResourceID) {
		return errScopedInvalid
	}
	return nil
}

// handleScopedAdmin 处理管理员自动化令牌列表、签发与撤销路由。
func (s *Server) handleScopedAdmin(w http.ResponseWriter, r *http.Request, role string) bool {
	path := r.URL.Path
	if path != scopedAdminPath && !strings.HasPrefix(path, scopedAdminPath+"/") {
		return false
	}
	if r.URL.RawPath != "" || r.URL.Opaque != "" {
		http.NotFound(w, r)
		return true
	}
	if path == scopedAdminPath {
		s.handleScopedCollection(w, r, role)
		return true
	}
	id := strings.TrimPrefix(path, scopedAdminPath+"/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return true
	}
	s.handleScopedDelete(w, r, role, id)
	return true
}

// handleScopedCollection 按方法分发令牌列表与签发请求。
func (s *Server) handleScopedCollection(w http.ResponseWriter, r *http.Request, role string) {
	switch r.Method {
	case http.MethodGet:
		s.handleScopedList(w, r, role)
	case http.MethodPost:
		s.handleScopedCreate(w, r, role)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleScopedList 返回当前角色空间的令牌裸数组。
func (s *Server) handleScopedList(w http.ResponseWriter, r *http.Request, role string) {
	key := s.scopedRoleKey(role)
	if key == "" {
		http.NotFound(w, r)
		return
	}
	if s.apiTokens == nil {
		writeScopedUnavailable(w)
		return
	}
	rows, err := s.apiTokens.list(role, scopedKeyDigest(key), time.Now())
	if err != nil {
		writeScopedUnavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rows)
}

// handleScopedCreate 校验同源写入并签发仅返回一次明文的令牌。
func (s *Server) handleScopedCreate(w http.ResponseWriter, r *http.Request, role string) {
	if !sameOriginRequest(r) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return
	}
	key := s.scopedRoleKey(role)
	if key == "" {
		http.NotFound(w, r)
		return
	}
	in, ok := decodeScopedInput(w, r)
	if !ok {
		return
	}
	if err := validateScopedInput(&in); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if s.apiTokens == nil {
		writeScopedUnavailable(w)
		return
	}
	id, token, err := s.apiTokens.create(in, role, scopedKeyDigest(key), time.Now())
	if err != nil {
		writeScopedUnavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(scopedIssued{ID: id, Token: token})
}

// handleScopedDelete 校验同源写入并撤销当前角色空间内的指定令牌。
func (s *Server) handleScopedDelete(w http.ResponseWriter, r *http.Request, role, id string) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOriginRequest(r) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return
	}
	key := s.scopedRoleKey(role)
	if key == "" {
		http.NotFound(w, r)
		return
	}
	if s.apiTokens == nil {
		writeScopedUnavailable(w)
		return
	}
	err := s.apiTokens.revoke(id, role, scopedKeyDigest(key), time.Now())
	if errors.Is(err, errScopedNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeScopedUnavailable(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeScopedUnavailable 返回可重试的 503 响应，存储故障时失败关闭。
func writeScopedUnavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "1")
	http.Error(w, "scoped token store unavailable", http.StatusServiceUnavailable)
}
