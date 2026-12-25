package server

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/script-hub-org/script-hub/internal/config"
)

const backendPublicOriginEnv = "STEPOUT_PUBLIC_ORIGIN"

// backendState 保存可热更新的旧 Backend 兼容凭据与公开分享源，由 backendMu 保护。
type backendState struct {
	key          string
	host         string
	publicOrigin string
}

// backendSettingsFile 描述 stepout-spaces.json 的磁盘结构，兼容既有双空间字段。
type backendSettingsFile struct {
	SubStoreKey  string `json:"subStoreKey"`
	SubStoreHost string `json:"subStoreHost"`
	PublicOrigin string `json:"publicOrigin,omitempty"`
}

// backendPayload 描述 /api/v1/backend 的裸 JSON 响应，仅暴露独立 Backend 凭据。
type backendPayload struct {
	Host         string `json:"host"`
	Key          string `json:"key"`
	Enabled      bool   `json:"enabled"`
	PublicOrigin string `json:"publicOrigin"`
}

// backendUpdate 描述 PUT /api/v1/backend 的请求体。
type backendUpdate struct {
	Key          *string `json:"key"`
	Host         *string `json:"host"`
	PublicOrigin *string `json:"publicOrigin"`
	Rotate       bool    `json:"rotate"`
}

// backendSettingsPath 返回旧空间配置文件在管理数据目录下的完整路径。
func backendSettingsPath(cfg *config.Config) string {
	return filepath.Join(cfg.ManagerDataDir, "stepout-spaces.json")
}

// loadBackendState 读取旧空间配置并兼容环境变量，只保留独立 Backend 凭据与公开源。
func loadBackendState(cfg *config.Config) (backendState, error) {
	state := backendState{key: strings.TrimSpace(cfg.SubStoreKey), host: strings.TrimSpace(cfg.SubStoreHost)}
	saved, err := readBackendSettingsFile(cfg)
	if err != nil {
		return state, err
	}
	if saved != nil {
		state.key = strings.TrimSpace(saved.SubStoreKey)
		state.host = strings.TrimSpace(saved.SubStoreHost)
	}
	state.publicOrigin = resolvedPublicOrigin(saved, cfg)
	if err := validateBackendState(state, cfg); err != nil {
		return state, err
	}
	return state, nil
}

// readBackendSettingsFile 读取可选的 stepout-spaces.json，文件不存在时返回空。
func readBackendSettingsFile(cfg *config.Config) (*backendSettingsFile, error) {
	raw, err := os.ReadFile(backendSettingsPath(cfg))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var saved backendSettingsFile
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, err
	}
	return &saved, nil
}

// resolvedPublicOrigin 按配置文件优先、环境变量其次的顺序解析公开分享源。
func resolvedPublicOrigin(saved *backendSettingsFile, cfg *config.Config) string {
	origin := ""
	if saved != nil {
		origin = saved.PublicOrigin
	}
	if strings.TrimSpace(origin) == "" {
		origin = os.Getenv(backendPublicOriginEnv)
	}
	normalized, ok := validPublicOrigin(origin, cfg)
	if !ok {
		return ""
	}
	return normalized
}

// validateBackendState 校验独立 Backend 密钥与旧域名配置，拒绝与主密钥、管理域或 Hub 域冲突。
func validateBackendState(state backendState, cfg *config.Config) error {
	if state.key != "" && !validBackendKey(state.key, cfg.ManagerBackendKey) {
		return errors.New("invalid Sub-Store Backend key")
	}
	if strings.TrimSpace(state.host) == "" {
		if state.key != "" {
			return errors.New("Sub-Store requires a distinct host")
		}
		return nil
	}
	return validateBackendHost(state.host, cfg)
}

// validateBackendHost 校验旧 Backend 域名为纯主机名且不与管理域或 Hub 域冲突。
func validateBackendHost(raw string, cfg *config.Config) error {
	trimmed := strings.TrimSpace(raw)
	if !validLegacyHost(trimmed) {
		return errors.New("invalid Sub-Store Backend host")
	}
	normalized := normalizeHost(trimmed)
	if normalized == normalizeHost(cfg.StudioHost) {
		return errors.New("Sub-Store host must differ from studio host")
	}
	if hub := normalizeHost(cfg.HubHost); hub != "" && normalized == hub {
		return errors.New("Sub-Store host must differ from hub host")
	}
	return nil
}

// validLegacyHost 判断旧 Backend 域名是否为无协议、无路径凭据的主机与可选端口。
func validLegacyHost(raw string) bool {
	if raw == "" || hasControlOrSpace(raw) || strings.Contains(raw, "://") || strings.ContainsAny(raw, "/?#@") {
		return false
	}
	authority := strings.ToLower(raw)
	host := authority
	if strings.Contains(authority, ":") {
		parsedHost, port, err := net.SplitHostPort(authority)
		if err != nil || parsedHost == "" || port == "" {
			return false
		}
		if _, err := strconv.Atoi(port); err != nil {
			return false
		}
		host = parsedHost
	}
	return host != ""
}

// validBackendKey 校验旧 Backend 密钥长度、URL-safe 字符集及与主密钥的隔离。
func validBackendKey(key, mainKey string) bool {
	if len(key) < 32 || len(key) > 128 || key == mainKey {
		return false
	}
	return strings.Trim(key, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == ""
}

// randomBackendKey 生成 48 字符 URL-safe 随机旧 Backend 密钥。
func randomBackendKey() (string, error) {
	return randomURLSafeKey(36)
}

// randomURLSafeKey 生成指定随机字节数对应的 URL-safe 编码密钥。
func randomURLSafeKey(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// validPublicOrigin 校验公开分享源为空回退或精确可信工作台同源，拒绝无关域、凭据与路径。
func validPublicOrigin(raw string, cfg *config.Config) (string, bool) {
	if raw == "" {
		return "", true
	}
	text := strings.TrimSpace(raw)
	if text == "" || text != raw || hasControlOrSpace(text) {
		return "", false
	}
	parsed, err := url.Parse(text)
	if err != nil || !isBareOriginURL(parsed) {
		return "", false
	}
	trusted, ok := trustedWorkbenchOrigin(cfg)
	if !ok {
		return "", false
	}
	normalized := strings.ToLower(parsed.Scheme + "://" + parsed.Host)
	if normalized != trusted {
		return "", false
	}
	return normalized, true
}

// trustedWorkbenchOrigin 从可信 StudioHost 配置派生精确工作台来源，回环主机允许 HTTP。
func trustedWorkbenchOrigin(cfg *config.Config) (string, bool) {
	if cfg == nil {
		return "", false
	}
	authority, host, ok := parsePasskeyAuthority(cfg.StudioHost)
	if !ok {
		return "", false
	}
	scheme := "https"
	if isPasskeyLoopbackHost(host) {
		scheme = "http"
	}
	return scheme + "://" + authority, true
}

// hasControlOrSpace 判断文本是否含空白或控制字符，避免注入畸形来源。
func hasControlOrSpace(text string) bool {
	for _, r := range text {
		if r <= 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// isBareOriginURL 判断解析结果是否为无路径、无用户信息、无查询片段的纯源。
func isBareOriginURL(parsed *url.URL) bool {
	if parsed == nil || parsed.User != nil || parsed.Host == "" {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return false
	}
	return parsed.RawQuery == "" && parsed.Fragment == ""
}

// backendSnapshot 在锁内返回当前旧 Backend 与公开分享源快照。
func (s *Server) backendSnapshot() backendState {
	s.backendMu.RLock()
	defer s.backendMu.RUnlock()
	return s.backend
}

// backendEndpoint 在锁内返回当前旧 Backend 密钥与域名，用于兼容路由判定。
func (s *Server) backendEndpoint() (string, string) {
	s.backendMu.RLock()
	defer s.backendMu.RUnlock()
	return s.backend.key, s.backend.host
}

// setBackendState 在写锁内替换当前旧 Backend 状态，不触碰业务存储与调度器。
func (s *Server) setBackendState(state backendState) {
	s.backendMu.Lock()
	defer s.backendMu.Unlock()
	s.backend = state
}

// backendPayloadFor 根据当前状态构造不泄露主密钥的响应体。
func (s *Server) backendPayloadFor(state backendState) backendPayload {
	return backendPayload{
		Host:         state.host,
		Key:          state.key,
		Enabled:      state.key != "" && normalizeHost(state.host) != normalizeHost(s.cfg.StudioHost) && state.host != "",
		PublicOrigin: state.publicOrigin,
	}
}

// handleBackendRoute 处理仅主管理员可用的 Backend 凭据读取与热轮换接口。
func (s *Server) handleBackendRoute(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/v1/backend" {
		return false
	}
	if r.URL.RawPath != "" || r.URL.Opaque != "" {
		http.NotFound(w, r)
		return true
	}
	if !sameOriginRequest(r) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return true
	}
	switch r.Method {
	case http.MethodGet:
		s.writeBackendPayload(w, http.StatusOK, s.backendSnapshot())
	case http.MethodPut:
		s.updateBackend(w, r)
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
	return true
}

// writeBackendPayload 输出裸 JSON 响应并禁止缓存。
func (s *Server) writeBackendPayload(w http.ResponseWriter, status int, state backendState) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(s.backendPayloadFor(state))
}

// decodeBackendUpdate 严格解析请求体并拒绝未知字段、多文档与超限内容。
func decodeBackendUpdate(r *http.Request) (backendUpdate, error) {
	var in backendUpdate
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return in, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return in, errors.New("invalid backend update")
	}
	return in, nil
}

// updateBackend 校验并持久化热轮换结果，随后原子替换内存状态而不重建存储。
func (s *Server) updateBackend(w http.ResponseWriter, r *http.Request) {
	in, err := decodeBackendUpdate(r)
	if err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	next, err := s.applyBackendUpdate(in)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := saveBackendSettings(s.cfg, next); err != nil {
		http.Error(w, "failed to persist backend settings", http.StatusInternalServerError)
		return
	}
	s.setBackendState(next)
	s.writeBackendPayload(w, http.StatusOK, next)
}

// applyBackendUpdate 合并旧状态与请求体并校验新密钥、主机与公开源。
func (s *Server) applyBackendUpdate(in backendUpdate) (backendState, error) {
	next := s.backendSnapshot()
	keyChanged, err := applyBackendKey(&next, in)
	if err != nil {
		return next, err
	}
	hostChanged, err := applyBackendHost(&next, in.Host, s.cfg)
	if err != nil {
		return next, err
	}
	originChanged, err := applyBackendOrigin(&next, in.PublicOrigin, s.cfg)
	if err != nil {
		return next, err
	}
	if !keyChanged && !hostChanged && !originChanged {
		return next, errors.New("empty backend update")
	}
	if err := validateBackendState(next, s.cfg); err != nil {
		return next, err
	}
	return next, nil
}

// applyBackendKey 按 rotate 或显式密钥生成下一个旧 Backend 密钥状态。
func applyBackendKey(next *backendState, in backendUpdate) (bool, error) {
	if in.Rotate && in.Key != nil {
		return false, errors.New("rotate and key cannot be combined")
	}
	if in.Rotate {
		key, err := randomBackendKey()
		if err != nil {
			return false, err
		}
		next.key = key
		return true, nil
	}
	if in.Key == nil {
		return false, nil
	}
	next.key = strings.TrimSpace(*in.Key)
	return true, nil
}

// applyBackendHost 校验并写入新的旧 Backend 域名，拒绝空值、畸形主机与保留域。
func applyBackendHost(next *backendState, host *string, cfg *config.Config) (bool, error) {
	if host == nil {
		return false, nil
	}
	trimmed := strings.TrimSpace(*host)
	if trimmed == "" {
		return false, errors.New("invalid backend host")
	}
	if err := validateBackendHost(trimmed, cfg); err != nil {
		return false, err
	}
	next.host = trimmed
	return true, nil
}

// applyBackendOrigin 校验并写入新的公开分享源，空串表示清除。
func applyBackendOrigin(next *backendState, origin *string, cfg *config.Config) (bool, error) {
	if origin == nil {
		return false, nil
	}
	normalized, ok := validPublicOrigin(*origin, cfg)
	if !ok {
		return false, errors.New("invalid public origin")
	}
	next.publicOrigin = normalized
	return true, nil
}

// saveBackendSettings 以 0600 权限和原子替换方式持久化旧 Backend 配置。
func saveBackendSettings(cfg *config.Config, state backendState) error {
	path := backendSettingsPath(cfg)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stepout-spaces-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := writeBackendTemp(tmp, backendSettingsFile{
		SubStoreKey: state.key, SubStoreHost: state.host, PublicOrigin: state.publicOrigin,
	}); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// writeBackendTemp 设置受限权限、写入 JSON 并同步落盘。
func writeBackendTemp(tmp *os.File, doc backendSettingsFile) error {
	if err := tmp.Chmod(0600); err != nil {
		return err
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	return tmp.Sync()
}
