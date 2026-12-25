package manager

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// PersonalLinkKindSub 表示个人链接绑定到不可变订阅 ID。
const PersonalLinkKindSub = "sub"

// PersonalLinkKindCol 表示个人链接绑定到组合订阅的稳定身份。
const PersonalLinkKindCol = "col"

const (
	// personalLinkDirName 是管理数据目录下独占的个人凭据子目录。
	personalLinkDirName = "personal-links"
	// personalLinkFileName 是个人链接映射的本地持久化文件。
	personalLinkFileName = "links.json"
	// personalLinkKeyFileName 是独立随机密钥文件名，权限固定 0600。
	personalLinkKeyFileName = "key.bin"
	// personalLinkVersion 是当前持久化结构版本。
	personalLinkVersion = 1
	// personalLinkPrefix 是个人只读链接的固定路径前缀。
	personalLinkPrefix = "/share/p/"
	// personalLinkGroupPrefix 是组合稳定身份在内部资源键中的命名空间前缀。
	personalLinkGroupPrefix = "gid:"
	// personalLinkOpaqueBytes 是不透明地址标识的随机字节数。
	personalLinkOpaqueBytes = 16
	// personalLinkTokenBytes 是每资源独立令牌的原始随机字节数。
	personalLinkTokenBytes = 32
	// personalLinkTokenChars 是 32 字节随机值 base64url 编码后的长度。
	personalLinkTokenChars = 43
	// personalLinkKeyBytes 是 AES-256-GCM 密钥长度。
	personalLinkKeyBytes = 32
	// personalLinkNonceBytes 是 GCM 随机 nonce 长度。
	personalLinkNonceBytes = 12
	// personalLinkGCMTagBytes 是 GCM 认证标签长度。
	personalLinkGCMTagBytes = 16
	// personalLinkSealedTokenBytes 是 nonce、密文与标签的总字节数。
	personalLinkSealedTokenBytes = personalLinkNonceBytes + personalLinkTokenChars + personalLinkGCMTagBytes
	// personalLinkMaxLinks 是单存储允许的最大个人链接数量。
	personalLinkMaxLinks = 4096
	// personalLinkMaxFileBytes 是本地映射文件的读取与写入上限。
	personalLinkMaxFileBytes = 4 << 20
	// personalLinkMaxResourceBytes 是组合名称的最大字节数。
	personalLinkMaxResourceBytes = 256
	// personalLinkRegistryLimit 是进程内复用的最大存储实例数量。
	personalLinkRegistryLimit = 16
	// personalLinkLockStripes 是按路径分片的同步锁数量。
	personalLinkLockStripes = 32
)

// ErrPersonalLinkStorage 表示存储不可用、损坏或关闭式校验失败。
var ErrPersonalLinkStorage = errors.New("personal link storage unavailable")

// ErrPersonalLinkInput 表示资源标识、类型或组合名称不合法。
var ErrPersonalLinkInput = errors.New("invalid personal link input")

// ErrPersonalLinkNotFound 表示不透明标识不存在或已撤销失效。
var ErrPersonalLinkNotFound = errors.New("personal link not found")

// ErrPersonalLinkInvalid 表示令牌格式错误或校验不匹配。
var ErrPersonalLinkInvalid = errors.New("personal link invalid")

// ErrPersonalLinkLimit 表示个人链接数量超过存储上限。
var ErrPersonalLinkLimit = errors.New("personal link limit exceeded")

// errPersonalLinkKeyMissing 是内部密钥缺失标记，对外统一映射为存储错误。
var errPersonalLinkKeyMissing = errors.New("personal link key missing")

var (
	// personalLinkOpaqueID 校验 16 字节随机不透明标识的 base64url 形式。
	personalLinkOpaqueID = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)
	// personalLinkTokenValue 校验 32 字节随机令牌的 base64url 形式。
	personalLinkTokenValue = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	// personalLinkSubID 校验订阅不可变 32 位小写十六进制 ID。
	personalLinkSubID = regexp.MustCompile(`^[a-f0-9]{32}$`)
	// personalLinkGroupID 校验组合持久稳定 32 位小写十六进制身份。
	personalLinkGroupID = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

// PersonalLink 表示可交付给显式复制调用方的个人长期只读链接。
type PersonalLink struct {
	// OpaqueID 是与资源身份无关的随机地址标识。
	OpaqueID string
	// Token 是每资源独立的高熵明文令牌，仅返回给调用方。
	Token string
	// Kind 为资源类型 sub 或 col。
	Kind string
	// Resource 是订阅不可变 ID 或组合名称，仅用于本地只读映射。
	Resource string
	// Path 是不含查询串的只读基础地址。
	Path string
}

// PersonalLinkBinding 是令牌验证通过后的只读资源绑定结果。
type PersonalLinkBinding struct {
	// Kind 为资源类型 sub 或 col。
	Kind string
	// Resource 是订阅不可变 ID 或组合名称。
	Resource string
	// Incarnation 是组合的本地稳定身份，订阅绑定为空。
	Incarnation string
}

// personalLinkRecord 是本地持久化的单条个人链接映射。
type personalLinkRecord struct {
	OpaqueID    string `json:"opaqueId"`
	Kind        string `json:"kind"`
	Resource    string `json:"resource"`
	Incarnation string `json:"incarnation,omitempty"`
	SealedToken string `json:"sealedToken"`
	CreatedAt   int64  `json:"createdAt"`
	RotatedAt   int64  `json:"rotatedAt,omitempty"`
}

// personalLinkFile 是本地持久化文件结构，无明文令牌字段。
type personalLinkFile struct {
	Version     int                  `json:"version"`
	Links       []personalLinkRecord `json:"links"`
	Collections map[string]string    `json:"collections,omitempty"`
}

// PersonalLinks 管理单个管理数据目录下的个人长期只读凭据。
type PersonalLinks struct {
	mu        sync.Mutex
	dir       string
	linksPath string
	keyPath   string
	maxLinks  int
}

// personalLinkStripeLocks 固定数量的分片锁，实现按路径有界并发互斥。
var personalLinkStripeLocks [personalLinkLockStripes]sync.Mutex

// personalLinkRegistry 按数据目录有界复用存储实例。
var personalLinkRegistry = struct {
	mu    sync.Mutex
	order []string
	items map[string]*PersonalLinks
}{items: map[string]*PersonalLinks{}}

// personalLinkStorageDir 计算并规范数据目录下独占的个人凭据目录。
func personalLinkStorageDir(dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("%w: 数据目录为空", ErrPersonalLinkStorage)
	}
	abs, err := filepath.Abs(filepath.Clean(dataDir))
	if err != nil {
		return "", fmt.Errorf("%w: 数据目录无效", ErrPersonalLinkStorage)
	}
	return filepath.Join(abs, personalLinkDirName), nil
}

// personalLinkLockFor 返回指定文件路径对应的分片互斥锁。
func personalLinkLockFor(path string) *sync.Mutex {
	sum := sha256.Sum256([]byte(path))
	return &personalLinkStripeLocks[int(sum[0])%personalLinkLockStripes]
}

// OpenPersonalLinks 只读打开已有存储并在按需创建前不产生任何文件。
func OpenPersonalLinks(dataDir string) (*PersonalLinks, error) {
	dir, err := personalLinkStorageDir(dataDir)
	if err != nil {
		return nil, err
	}
	s := &PersonalLinks{
		dir:       dir,
		linksPath: filepath.Join(dir, personalLinkFileName),
		keyPath:   filepath.Join(dir, personalLinkKeyFileName),
		maxLinks:  personalLinkMaxLinks,
	}
	if err = s.validateExisting(); err != nil {
		return nil, err
	}
	return s, nil
}

// PersonalLinksFor 按数据目录返回有界缓存的存储实例，便于同进程共享。
func PersonalLinksFor(dataDir string) (*PersonalLinks, error) {
	dir, err := personalLinkStorageDir(dataDir)
	if err != nil {
		return nil, err
	}
	personalLinkRegistry.mu.Lock()
	defer personalLinkRegistry.mu.Unlock()
	if s, ok := personalLinkRegistry.items[dir]; ok {
		return s, nil
	}
	s, err := OpenPersonalLinks(dataDir)
	if err != nil {
		return nil, err
	}
	personalLinkRegistry.items[dir] = s
	personalLinkRegistry.order = append(personalLinkRegistry.order, dir)
	if len(personalLinkRegistry.order) > personalLinkRegistryLimit {
		oldest := personalLinkRegistry.order[0]
		personalLinkRegistry.order = personalLinkRegistry.order[1:]
		delete(personalLinkRegistry.items, oldest)
	}
	return s, nil
}

// validateExisting 预检已有存储文件与密钥，任何异常都在打开时关闭式报错。
func (s *PersonalLinks) validateExisting() error {
	lock := personalLinkLockFor(s.linksPath)
	lock.Lock()
	defer lock.Unlock()
	if _, err := s.loadStateLocked(); err != nil {
		return err
	}
	return nil
}

// loadStateLocked 在持有文件分片锁时读取并严格校验磁盘状态。
func (s *PersonalLinks) loadStateLocked() (personalLinkFile, error) {
	empty := personalLinkFile{Version: personalLinkVersion, Links: []personalLinkRecord{}, Collections: map[string]string{}}
	info, err := os.Lstat(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("%w: 无法访问存储目录", ErrPersonalLinkStorage)
	}
	if err = personalLinkCheckDir(info); err != nil {
		return empty, err
	}
	state, err := s.loadLinksLocked()
	if err != nil {
		return empty, err
	}
	if err = s.checkKeyConsistency(len(state.Links) > 0); err != nil {
		return empty, err
	}
	return state, nil
}

// loadLinksLocked 读取本地映射文件，缺失视为空状态，异常一律关闭式拒绝。
func (s *PersonalLinks) loadLinksLocked() (personalLinkFile, error) {
	empty := personalLinkFile{Version: personalLinkVersion, Links: []personalLinkRecord{}, Collections: map[string]string{}}
	info, err := os.Lstat(s.linksPath)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("%w: 无法访问映射文件", ErrPersonalLinkStorage)
	}
	if err = personalLinkCheckRegular(info, personalLinkMaxFileBytes); err != nil {
		return empty, err
	}
	raw, err := os.ReadFile(s.linksPath)
	if err != nil || int64(len(raw)) > personalLinkMaxFileBytes {
		return empty, fmt.Errorf("%w: 读取映射文件失败", ErrPersonalLinkStorage)
	}
	state, err := personalLinkDecodeFile(raw)
	if err != nil {
		return empty, err
	}
	return state, nil
}

// personalLinkDecodeFile 严格解码映射文件，拒绝未知字段、多文档与结构异常。
func personalLinkDecodeFile(raw []byte) (personalLinkFile, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var state personalLinkFile
	if err := dec.Decode(&state); err != nil {
		return personalLinkFile{}, fmt.Errorf("%w: 映射文件损坏", ErrPersonalLinkStorage)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return personalLinkFile{}, fmt.Errorf("%w: 映射文件包含多文档", ErrPersonalLinkStorage)
	}
	if err := personalLinkValidateFile(state); err != nil {
		return personalLinkFile{}, err
	}
	if state.Links == nil {
		state.Links = []personalLinkRecord{}
	}
	if state.Collections == nil {
		state.Collections = map[string]string{}
	}
	return state, nil
}

// personalLinkValidateFile 校验版本、数量上限、重名记录与组合身份一致性。
func personalLinkValidateFile(state personalLinkFile) error {
	if state.Version != personalLinkVersion || len(state.Links) > personalLinkMaxLinks || len(state.Collections) > personalLinkMaxLinks {
		return fmt.Errorf("%w: 映射文件版本或数量异常", ErrPersonalLinkStorage)
	}
	if err := personalLinkValidateCollections(state.Collections); err != nil {
		return err
	}
	seenOpaque := map[string]struct{}{}
	seenBinding := map[string]struct{}{}
	for i := range state.Links {
		if err := personalLinkValidateRecord(state.Links[i], state.Collections); err != nil {
			return err
		}
		rec := state.Links[i]
		if _, dup := seenOpaque[rec.OpaqueID]; dup {
			return fmt.Errorf("%w: 不透明标识重复", ErrPersonalLinkStorage)
		}
		seenOpaque[rec.OpaqueID] = struct{}{}
		binding := rec.Kind + "\x00" + rec.Resource
		if _, dup := seenBinding[binding]; dup {
			return fmt.Errorf("%w: 资源绑定重复", ErrPersonalLinkStorage)
		}
		seenBinding[binding] = struct{}{}
	}
	return nil
}

// personalLinkValidateCollections 校验组合身份映射的名称与随机身份格式。
func personalLinkValidateCollections(collections map[string]string) error {
	for name, incarnation := range collections {
		if personalLinkValidateResource(PersonalLinkKindCol, name) != nil || !personalLinkOpaqueID.MatchString(incarnation) {
			return fmt.Errorf("%w: 组合身份映射异常", ErrPersonalLinkStorage)
		}
	}
	return nil
}

// personalLinkValidateRecord 校验单条记录的标识、资源、密文与绑定。
func personalLinkValidateRecord(rec personalLinkRecord, collections map[string]string) error {
	if !personalLinkOpaqueID.MatchString(rec.OpaqueID) {
		return fmt.Errorf("%w: 记录标识异常", ErrPersonalLinkStorage)
	}
	if personalLinkValidateResource(rec.Kind, rec.Resource) != nil {
		return fmt.Errorf("%w: 记录资源异常", ErrPersonalLinkStorage)
	}
	if err := personalLinkValidateSealed(rec); err != nil {
		return err
	}
	return personalLinkValidateBinding(rec, collections)
}

// personalLinkValidateSealed 校验令牌密文可解码长度与时间戳范围。
func personalLinkValidateSealed(rec personalLinkRecord) error {
	sealed, err := base64.RawURLEncoding.DecodeString(rec.SealedToken)
	if err == nil && len(sealed) == personalLinkSealedTokenBytes && rec.CreatedAt >= 0 && rec.RotatedAt >= 0 {
		return nil
	}
	return fmt.Errorf("%w: 记录密文异常", ErrPersonalLinkStorage)
}

// personalLinkValidateBinding 校验订阅不携带组合身份，组合身份必须与映射一致。
func personalLinkValidateBinding(rec personalLinkRecord, collections map[string]string) error {
	if rec.Kind == PersonalLinkKindSub {
		if rec.Incarnation != "" {
			return fmt.Errorf("%w: 订阅记录不应携带组合身份", ErrPersonalLinkStorage)
		}
		return nil
	}
	if !personalLinkOpaqueID.MatchString(rec.Incarnation) {
		return fmt.Errorf("%w: 组合身份格式异常", ErrPersonalLinkStorage)
	}
	if collections[rec.Resource] != rec.Incarnation {
		return fmt.Errorf("%w: 组合身份不一致", ErrPersonalLinkStorage)
	}
	return nil
}

// checkKeyConsistency 校验密钥文件；存在记录时密钥必须存在且有效。
func (s *PersonalLinks) checkKeyConsistency(require bool) error {
	_, err := s.loadKey(false)
	if errors.Is(err, errPersonalLinkKeyMissing) {
		if require {
			return fmt.Errorf("%w: 密钥文件缺失", ErrPersonalLinkStorage)
		}
		return nil
	}
	return err
}

// loadKey 读取 32 字节随机密钥；create 为真时按需创建独立 0600 密钥文件。
func (s *PersonalLinks) loadKey(create bool) ([]byte, error) {
	info, err := os.Lstat(s.keyPath)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return nil, errPersonalLinkKeyMissing
		}
		return s.createKey()
	}
	if err != nil {
		return nil, fmt.Errorf("%w: 无法访问密钥文件", ErrPersonalLinkStorage)
	}
	if err = personalLinkCheckRegular(info, personalLinkKeyBytes); err != nil {
		return nil, err
	}
	if info.Size() != personalLinkKeyBytes {
		return nil, fmt.Errorf("%w: 密钥长度异常", ErrPersonalLinkStorage)
	}
	raw, err := os.ReadFile(s.keyPath)
	if err != nil || len(raw) != personalLinkKeyBytes {
		return nil, fmt.Errorf("%w: 读取密钥失败", ErrPersonalLinkStorage)
	}
	return raw, nil
}

// createKey 按需创建存储目录与独立随机 AES-256 密钥文件。
func (s *PersonalLinks) createKey() ([]byte, error) {
	if err := s.ensureDir(); err != nil {
		return nil, err
	}
	key := make([]byte, personalLinkKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("%w: 随机源不可用", ErrPersonalLinkStorage)
	}
	if err := personalLinkWriteAtomic(s.dir, s.keyPath, ".personal-link-key-", key); err != nil {
		return nil, err
	}
	return key, nil
}

// ensureDir 在首次显式创建时按 0700 建立独占子目录，已存在时严格校验权限。
func (s *PersonalLinks) ensureDir() error {
	info, err := os.Lstat(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(s.dir, 0o700); err != nil {
			return fmt.Errorf("%w: 创建存储目录失败", ErrPersonalLinkStorage)
		}
		if err = os.Chmod(s.dir, 0o700); err != nil {
			return fmt.Errorf("%w: 设置存储目录权限失败", ErrPersonalLinkStorage)
		}
		info, err = os.Lstat(s.dir)
	}
	if err != nil {
		return fmt.Errorf("%w: 无法访问存储目录", ErrPersonalLinkStorage)
	}
	return personalLinkCheckDir(info)
}

// personalLinkCheckDir 校验路径是真实目录且无组或其他用户权限。
func personalLinkCheckDir(info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: 存储目录类型或权限不安全", ErrPersonalLinkStorage)
	}
	return nil
}

// personalLinkCheckRegular 校验路径是普通文件、无符号链接、权限不放宽且不超过上限。
func personalLinkCheckRegular(info os.FileInfo, maxBytes int64) error {
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: 存储文件类型或权限不安全", ErrPersonalLinkStorage)
	}
	if info.Size() < 0 || info.Size() > maxBytes {
		return fmt.Errorf("%w: 存储文件超过上限", ErrPersonalLinkStorage)
	}
	return nil
}

// personalLinkWriteAtomic 使用同目录临时文件写入并同步后原子替换目标文件。
func personalLinkWriteAtomic(dir, path, pattern string, data []byte) error {
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("%w: 创建临时文件失败", ErrPersonalLinkStorage)
	}
	name := tmp.Name()
	if err = personalLinkWriteTemp(tmp, name, data); err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%w: 原子替换文件失败", ErrPersonalLinkStorage)
	}
	return personalLinkSyncDir(dir)
}

// personalLinkWriteTemp 设置 0600 后写入、同步并关闭临时文件，失败时清理。
func personalLinkWriteTemp(f *os.File, name string, data []byte) error {
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		_ = os.Remove(name)
		return fmt.Errorf("%w: 设置临时文件权限失败", ErrPersonalLinkStorage)
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%w: 写入临时文件失败", ErrPersonalLinkStorage)
	}
	return nil
}

// personalLinkSyncDir 同步目录元数据，平台不支持时忽略。
func personalLinkSyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("%w: 打开目录失败", ErrPersonalLinkStorage)
	}
	defer d.Close()
	if err = d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) {
		return fmt.Errorf("%w: 同步目录失败", ErrPersonalLinkStorage)
	}
	return nil
}

// persistLocked 在持锁状态下原子写回映射文件并维持 0600 权限与大小上限。
func (s *PersonalLinks) persistLocked(state personalLinkFile) error {
	state.Version = personalLinkVersion
	if state.Links == nil {
		state.Links = []personalLinkRecord{}
	}
	if state.Collections == nil {
		state.Collections = map[string]string{}
	}
	if len(state.Links) > personalLinkMaxLinks || len(state.Collections) > personalLinkMaxLinks {
		return fmt.Errorf("%w: 映射数量超过上限", ErrPersonalLinkStorage)
	}
	if err := personalLinkValidateFile(state); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil || len(data) > personalLinkMaxFileBytes {
		return fmt.Errorf("%w: 映射文件编码失败或超过上限", ErrPersonalLinkStorage)
	}
	if err = s.ensureDir(); err != nil {
		return err
	}
	return personalLinkWriteAtomic(s.dir, s.linksPath, ".personal-links-", data)
}

// personalLinkValidateResource 校验资源类型及其不可变标识或组合名称。
func personalLinkValidateResource(kind, resource string) error {
	switch kind {
	case PersonalLinkKindSub:
		if !personalLinkSubID.MatchString(resource) {
			return ErrPersonalLinkInput
		}
	case PersonalLinkKindCol:
		if !personalLinkValidName(resource) {
			return ErrPersonalLinkInput
		}
	default:
		return ErrPersonalLinkInput
	}
	return nil
}

// personalLinkValidName 校验组合名称长度、UTF-8 合法性与控制字符。
func personalLinkValidName(name string) bool {
	if len(name) == 0 || len(name) > personalLinkMaxResourceBytes || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// personalLinkLimit 返回当前存储实例生效的链接数量上限。
func (s *PersonalLinks) linkLimit() int {
	if s.maxLinks <= 0 || s.maxLinks > personalLinkMaxLinks {
		return personalLinkMaxLinks
	}
	return s.maxLinks
}

// personalLinkRandom 使用 crypto/rand 生成指定字节数的 base64url 随机值。
func personalLinkRandom(byteCount int) (string, error) {
	buf := make([]byte, byteCount)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("%w: 随机源不可用", ErrPersonalLinkStorage)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// personalLinkAAD 生成绑定地址、类型、资源与组合身份的附加认证数据。
func personalLinkAAD(rec personalLinkRecord) []byte {
	return []byte("stepout/personal-link/v1\x00" + rec.OpaqueID + "\x00" + rec.Kind + "\x00" + rec.Resource + "\x00" + rec.Incarnation)
}

// personalLinkSeal 用 AES-GCM 密封明文令牌，返回包含随机 nonce 的 base64url 密文。
func personalLinkSeal(key []byte, rec personalLinkRecord, token string) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("%w: 密钥初始化失败", ErrPersonalLinkStorage)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || gcm.NonceSize() != personalLinkNonceBytes || gcm.Overhead() != personalLinkGCMTagBytes {
		return "", fmt.Errorf("%w: 加密参数异常", ErrPersonalLinkStorage)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", fmt.Errorf("%w: 随机源不可用", ErrPersonalLinkStorage)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(token), personalLinkAAD(rec))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// personalLinkUnseal 校验并解密令牌密文，任何失败都返回统一无效错误。
func personalLinkUnseal(key []byte, rec personalLinkRecord) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(rec.SealedToken)
	if err != nil || len(raw) != personalLinkSealedTokenBytes {
		return "", ErrPersonalLinkInvalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", ErrPersonalLinkInvalid
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || gcm.NonceSize() != personalLinkNonceBytes {
		return "", ErrPersonalLinkInvalid
	}
	plain, err := gcm.Open(nil, raw[:personalLinkNonceBytes], raw[personalLinkNonceBytes:], personalLinkAAD(rec))
	if err != nil || len(plain) != personalLinkTokenChars {
		return "", ErrPersonalLinkInvalid
	}
	token := string(plain)
	if !personalLinkTokenValue.MatchString(token) {
		return "", ErrPersonalLinkInvalid
	}
	return token, nil
}

// personalLinkFromRecord 组装返回给调用方的链接对象与固定路径。
func personalLinkFromRecord(rec personalLinkRecord, token string) PersonalLink {
	return PersonalLink{
		OpaqueID: rec.OpaqueID,
		Token:    token,
		Kind:     rec.Kind,
		Resource: rec.Resource,
		Path:     personalLinkPrefix + rec.OpaqueID + "/" + token,
	}
}

// personalLinkFindByOpaque 在记录列表中查找不透明标识对应下标。
func personalLinkFindByOpaque(state *personalLinkFile, opaqueID string) (int, bool) {
	for i := range state.Links {
		if state.Links[i].OpaqueID == opaqueID {
			return i, true
		}
	}
	return -1, false
}

// personalLinkFindByResource 在记录列表中查找资源绑定的下标。
func personalLinkFindByResource(state *personalLinkFile, kind, resource string) (int, bool) {
	for i := range state.Links {
		if state.Links[i].Kind == kind && state.Links[i].Resource == resource {
			return i, true
		}
	}
	return -1, false
}

// personalLinkKeyFailure 把内部密钥缺失转换为对外存储错误。
func personalLinkKeyFailure(err error) error {
	if errors.Is(err, errPersonalLinkKeyMissing) {
		return fmt.Errorf("%w: 密钥文件缺失", ErrPersonalLinkStorage)
	}
	return err
}

// personalLinkForRecord 读取密钥并解密已有记录，失败时关闭式拒绝而非重新生成。
func (s *PersonalLinks) personalLinkForRecord(rec personalLinkRecord) (PersonalLink, error) {
	key, err := s.loadKey(false)
	if err != nil {
		return PersonalLink{}, personalLinkKeyFailure(err)
	}
	token, err := personalLinkUnseal(key, rec)
	if err != nil {
		return PersonalLink{}, fmt.Errorf("%w: 现有凭据校验失败", ErrPersonalLinkStorage)
	}
	return personalLinkFromRecord(rec, token), nil
}

// EnsureSubscription 按需获取订阅个人链接，重复调用始终返回同一地址。
func (s *PersonalLinks) EnsureSubscription(recordID string) (PersonalLink, error) {
	if err := personalLinkValidateResource(PersonalLinkKindSub, recordID); err != nil {
		return PersonalLink{}, err
	}
	return s.ensureLink(PersonalLinkKindSub, recordID)
}

// EnsureCollection 按需获取组合个人链接，重复调用始终返回同一地址。
func (s *PersonalLinks) EnsureCollection(name string) (PersonalLink, error) {
	if err := personalLinkValidateResource(PersonalLinkKindCol, name); err != nil {
		return PersonalLink{}, err
	}
	return s.ensureLink(PersonalLinkKindCol, name)
}

// personalLinkCollectionResource 生成组合稳定身份对应的内部资源键。
func personalLinkCollectionResource(identity string) string {
	return personalLinkGroupPrefix + identity
}

// EnsureCollectionIdentity 按持久稳定组合身份获取个人链接，重复调用返回同一地址。
func (s *PersonalLinks) EnsureCollectionIdentity(identity string) (PersonalLink, error) {
	if !personalLinkGroupID.MatchString(identity) {
		return PersonalLink{}, ErrPersonalLinkInput
	}
	return s.EnsureCollection(personalLinkCollectionResource(identity))
}

// ensureLink 在并发互斥下返回已有链接或首次显式创建新链接。
func (s *PersonalLinks) ensureLink(kind, resource string) (PersonalLink, error) {
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return PersonalLink{}, err
	}
	if idx, ok := personalLinkFindByResource(&state, kind, resource); ok {
		return s.personalLinkForRecord(state.Links[idx])
	}
	return s.createPersonalLink(&state, kind, resource)
}

// createPersonalLink 为新资源或显式失效后的组合生成独立高熵令牌并持久化密文。
func (s *PersonalLinks) createPersonalLink(state *personalLinkFile, kind, resource string) (PersonalLink, error) {
	if len(state.Links) >= s.linkLimit() {
		return PersonalLink{}, ErrPersonalLinkLimit
	}
	key, err := s.loadKey(true)
	if err != nil {
		return PersonalLink{}, personalLinkKeyFailure(err)
	}
	incarnation, err := personalLinkIncarnationFor(state, kind, resource)
	if err != nil {
		return PersonalLink{}, err
	}
	opaqueID, err := personalLinkRandom(personalLinkOpaqueBytes)
	if err != nil {
		return PersonalLink{}, err
	}
	token, err := personalLinkRandom(personalLinkTokenBytes)
	if err != nil {
		return PersonalLink{}, err
	}
	rec := personalLinkRecord{
		OpaqueID:    opaqueID,
		Kind:        kind,
		Resource:    resource,
		Incarnation: incarnation,
		CreatedAt:   time.Now().Unix(),
	}
	sealed, err := personalLinkSeal(key, rec, token)
	if err != nil {
		return PersonalLink{}, err
	}
	rec.SealedToken = sealed
	state.Links = append(state.Links, rec)
	if err = s.persistLocked(*state); err != nil {
		return PersonalLink{}, err
	}
	return personalLinkFromRecord(rec, token), nil
}

// personalLinkIncarnationFor 返回或生成组合的持久化稳定身份，订阅返回空。
func personalLinkIncarnationFor(state *personalLinkFile, kind, resource string) (string, error) {
	if kind != PersonalLinkKindCol {
		return "", nil
	}
	if state.Collections == nil {
		state.Collections = map[string]string{}
	}
	if inc, ok := state.Collections[resource]; ok && personalLinkOpaqueID.MatchString(inc) {
		return inc, nil
	}
	inc, err := personalLinkRandom(personalLinkOpaqueBytes)
	if err != nil {
		return "", err
	}
	state.Collections[resource] = inc
	return inc, nil
}

// Resolve 校验不透明标识与令牌并返回只读资源绑定，任何不匹配一律关闭式拒绝。
func (s *PersonalLinks) Resolve(opaqueID, token string) (PersonalLinkBinding, error) {
	if !personalLinkOpaqueID.MatchString(opaqueID) || !personalLinkTokenValue.MatchString(token) {
		return PersonalLinkBinding{}, ErrPersonalLinkInvalid
	}
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return PersonalLinkBinding{}, err
	}
	idx, ok := personalLinkFindByOpaque(&state, opaqueID)
	if !ok {
		return PersonalLinkBinding{}, ErrPersonalLinkNotFound
	}
	rec := state.Links[idx]
	key, err := s.loadKey(false)
	if err != nil {
		return PersonalLinkBinding{}, personalLinkKeyFailure(err)
	}
	expected, err := personalLinkUnseal(key, rec)
	if err != nil {
		return PersonalLinkBinding{}, ErrPersonalLinkInvalid
	}
	if subtle.ConstantTimeCompare([]byte(expected), []byte(token)) != 1 {
		return PersonalLinkBinding{}, ErrPersonalLinkInvalid
	}
	return PersonalLinkBinding{Kind: rec.Kind, Resource: rec.Resource, Incarnation: rec.Incarnation}, nil
}

// Rotate 为已有资源显式换新令牌与不透明标识，旧地址立即失效。
func (s *PersonalLinks) Rotate(kind, resource string) (PersonalLink, error) {
	if err := personalLinkValidateResource(kind, resource); err != nil {
		return PersonalLink{}, err
	}
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return PersonalLink{}, err
	}
	idx, ok := personalLinkFindByResource(&state, kind, resource)
	if !ok {
		return PersonalLink{}, ErrPersonalLinkNotFound
	}
	return s.rotateRecord(&state, idx)
}

// rotateRecord 校验旧记录可解密后替换为新的不透明标识与随机令牌。
func (s *PersonalLinks) rotateRecord(state *personalLinkFile, idx int) (PersonalLink, error) {
	old := state.Links[idx]
	key, err := s.loadKey(false)
	if err != nil {
		return PersonalLink{}, personalLinkKeyFailure(err)
	}
	if _, err = personalLinkUnseal(key, old); err != nil {
		return PersonalLink{}, fmt.Errorf("%w: 现有凭据校验失败", ErrPersonalLinkStorage)
	}
	opaqueID, err := personalLinkRandom(personalLinkOpaqueBytes)
	if err != nil {
		return PersonalLink{}, err
	}
	token, err := personalLinkRandom(personalLinkTokenBytes)
	if err != nil {
		return PersonalLink{}, err
	}
	rec := personalLinkRecord{
		OpaqueID:    opaqueID,
		Kind:        old.Kind,
		Resource:    old.Resource,
		Incarnation: old.Incarnation,
		CreatedAt:   old.CreatedAt,
		RotatedAt:   time.Now().Unix(),
	}
	sealed, err := personalLinkSeal(key, rec, token)
	if err != nil {
		return PersonalLink{}, err
	}
	rec.SealedToken = sealed
	state.Links[idx] = rec
	if err = s.persistLocked(*state); err != nil {
		return PersonalLink{}, err
	}
	return personalLinkFromRecord(rec, token), nil
}

// Revoke 按不透明标识显式撤销单个链接；找不到时返回 false 且不写盘。
func (s *PersonalLinks) Revoke(opaqueID string) (bool, error) {
	if !personalLinkOpaqueID.MatchString(opaqueID) {
		return false, ErrPersonalLinkInput
	}
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return false, err
	}
	idx, ok := personalLinkFindByOpaque(&state, opaqueID)
	if !ok {
		return false, nil
	}
	state.Links = append(state.Links[:idx], state.Links[idx+1:]...)
	if err = s.persistLocked(state); err != nil {
		return false, err
	}
	return true, nil
}

// RevokeResource 按资源类型与标识显式撤销链接，保留组合身份供下次重新签发。
func (s *PersonalLinks) RevokeResource(kind, resource string) (bool, error) {
	if err := personalLinkValidateResource(kind, resource); err != nil {
		return false, err
	}
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return false, err
	}
	idx, ok := personalLinkFindByResource(&state, kind, resource)
	if !ok {
		return false, nil
	}
	state.Links = append(state.Links[:idx], state.Links[idx+1:]...)
	if err = s.persistLocked(state); err != nil {
		return false, err
	}
	return true, nil
}

// InvalidateSubscription 供删除/恢复生命周期调用，移除订阅链接并禁止旧地址复用。
func (s *PersonalLinks) InvalidateSubscription(recordID string) error {
	if err := personalLinkValidateResource(PersonalLinkKindSub, recordID); err != nil {
		return err
	}
	return s.invalidateResource(PersonalLinkKindSub, recordID)
}

// InvalidateCollection 供组合删除/改名/重建调用，移除链接与稳定身份防止同名继承。
func (s *PersonalLinks) InvalidateCollection(name string) error {
	if err := personalLinkValidateResource(PersonalLinkKindCol, name); err != nil {
		return err
	}
	return s.invalidateResource(PersonalLinkKindCol, name)
}

// InvalidateCollectionIdentity 按组合持久稳定身份失效个人链接，防止删除重建继承。
func (s *PersonalLinks) InvalidateCollectionIdentity(identity string) error {
	if !personalLinkGroupID.MatchString(identity) {
		return ErrPersonalLinkInput
	}
	return s.invalidateResource(PersonalLinkKindCol, personalLinkCollectionResource(identity))
}

// ResourceKeys 返回指定类型当前存在个人链接的资源键集合，用于生命周期核对。
func (s *PersonalLinks) ResourceKeys(kind string) ([]string, error) {
	if kind != PersonalLinkKindSub && kind != PersonalLinkKindCol {
		return nil, ErrPersonalLinkInput
	}
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var keys []string
	for i := range state.Links {
		if state.Links[i].Kind != kind || seen[state.Links[i].Resource] {
			continue
		}
		seen[state.Links[i].Resource] = true
		keys = append(keys, state.Links[i].Resource)
	}
	return keys, nil
}

// InvalidateResources 批量失效指定类型的资源键链接，单次持锁原子落盘。
func (s *PersonalLinks) InvalidateResources(kind string, resources []string) error {
	set, err := personalLinkResourceSet(kind, resources)
	if err != nil || len(set) == 0 {
		return err
	}
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return err
	}
	kept := filterPersonalLinks(state.Links, kind, set)
	changed := len(kept) != len(state.Links)
	if kind == PersonalLinkKindCol && pruneCollectionIdentities(state.Collections, set) {
		changed = true
	}
	if !changed {
		return nil
	}
	state.Links = kept
	return s.persistLocked(state)
}

// personalLinkResourceSet 校验并去重待失效资源键集合。
func personalLinkResourceSet(kind string, resources []string) (map[string]bool, error) {
	set := make(map[string]bool, len(resources))
	for _, resource := range resources {
		if err := personalLinkValidateResource(kind, resource); err != nil {
			return nil, err
		}
		set[resource] = true
	}
	return set, nil
}

// filterPersonalLinks 过滤掉指定类型与资源键集合匹配的链接记录。
func filterPersonalLinks(links []personalLinkRecord, kind string, set map[string]bool) []personalLinkRecord {
	kept := make([]personalLinkRecord, 0, len(links))
	for i := range links {
		if links[i].Kind == kind && set[links[i].Resource] {
			continue
		}
		kept = append(kept, links[i])
	}
	return kept
}

// pruneCollectionIdentities 删除指定组合资源键的稳定身份映射并返回是否有变更。
func pruneCollectionIdentities(collections map[string]string, set map[string]bool) bool {
	changed := false
	for resource := range set {
		if _, exists := collections[resource]; exists {
			delete(collections, resource)
			changed = true
		}
	}
	return changed
}

// InvalidateResource 按类型与标识失效链接，并清理组合稳定身份。
func (s *PersonalLinks) InvalidateResource(kind, resource string) error {
	if err := personalLinkValidateResource(kind, resource); err != nil {
		return err
	}
	return s.invalidateResource(kind, resource)
}

// invalidateResource 在持锁状态下移除匹配链接；组合同时删除身份映射以隔离重建同名。
func (s *PersonalLinks) invalidateResource(kind, resource string) error {
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return err
	}
	kept := make([]personalLinkRecord, 0, len(state.Links))
	for i := range state.Links {
		if state.Links[i].Kind == kind && state.Links[i].Resource == resource {
			continue
		}
		kept = append(kept, state.Links[i])
	}
	changed := len(kept) != len(state.Links)
	if kind == PersonalLinkKindCol {
		if _, exists := state.Collections[resource]; exists {
			delete(state.Collections, resource)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	state.Links = kept
	return s.persistLocked(state)
}

// InvalidateAll 在整站恢复等场景显式失效全部个人链接与组合身份。
func (s *PersonalLinks) InvalidateAll() error {
	lock := personalLinkLockFor(s.linksPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	state, err := s.loadStateLocked()
	if err != nil {
		return err
	}
	if len(state.Links) == 0 && len(state.Collections) == 0 {
		return nil
	}
	state.Links = []personalLinkRecord{}
	state.Collections = map[string]string{}
	return s.persistLocked(state)
}
