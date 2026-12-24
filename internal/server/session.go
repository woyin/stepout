package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	sessionCookieName    = "stepout_session"
	sessionRememberAge   = 30 * 86400
	sessionTTL           = 30 * 24 * time.Hour
	sessionRoleMain      = "main"
	sessionRoleSubstore  = "substore"
	sessionDomainContext = "stepout-session-v1"
)

// loginRequest 描述登录接口的 JSON 请求体。
type loginRequest struct {
	Key      string `json:"key"`
	Remember bool   `json:"remember"`
}

// deriveSessionKey 使用对应后端密钥派生独立的 HMAC 签名密钥。
func deriveSessionKey(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(sessionDomainContext))
	return mac.Sum(nil)
}

// signSessionToken 生成 role|exp 载荷并追加 HMAC-SHA256 签名。
func signSessionToken(secret, role string, exp int64) string {
	payload := role + "|" + strconv.FormatInt(exp, 10)
	mac := hmac.New(sha256.New, deriveSessionKey(secret))
	mac.Write([]byte(payload))
	sig := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(sig)
}

// parseSessionToken 解析并校验 Cookie 令牌的结构、角色与过期时间。
func parseSessionToken(token string, now time.Time) (string, string, []byte, bool) {
	payload, sig, ok := decodeSessionTokenParts(token)
	if !ok {
		return "", "", nil, false
	}
	role, ok := parseSessionClaims(payload, now)
	if !ok {
		return "", "", nil, false
	}
	return role, payload, sig, true
}

// decodeSessionTokenParts 严格解码令牌载荷与签名并校验签名长度。
func decodeSessionTokenParts(token string) (string, []byte, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return "", nil, false
	}
	strict := base64.RawURLEncoding.Strict()
	rawPayload, err := strict.DecodeString(parts[0])
	if err != nil {
		return "", nil, false
	}
	sig, err := strict.DecodeString(parts[1])
	if err != nil || (len(sig) != sha256.Size && len(sig) != sessionIDBytes+sessionMACBytes) {
		return "", nil, false
	}
	return string(rawPayload), sig, true
}

// parseSessionClaims 校验令牌载荷中的角色与过期时间。
func parseSessionClaims(payload string, now time.Time) (string, bool) {
	fields := strings.Split(payload, "|")
	if len(fields) != 2 {
		return "", false
	}
	role := fields[0]
	if role != sessionRoleMain && role != sessionRoleSubstore {
		return "", false
	}
	exp, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || exp <= now.Unix() {
		return "", false
	}
	return role, true
}

// verifySessionSignature 以常量时间比较载荷签名，拒绝篡改令牌。
func verifySessionSignature(secret, payload string, sig []byte) bool {
	mac := hmac.New(sha256.New, deriveSessionKey(secret))
	mac.Write([]byte(payload))
	return subtle.ConstantTimeCompare(mac.Sum(nil), sig) == 1
}

// requestIsHTTPS 判断请求是否经 TLS 或 HTTPS 代理到达。
func requestIsHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// sameOriginRequest 校验存在 Origin 头时的协议、主机与路径同源性。
func sameOriginRequest(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := "http"
	if requestIsHTTPS(r) {
		scheme = "https"
	}
	return u.Host == r.Host && u.Scheme == scheme
}

// handleAuthRoute 在鉴权前分发登录与退出接口，返回是否已处理。
func (s *Server) handleAuthRoute(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/api/v1/auth/login":
		s.handleLogin(w, r)
		return true
	case "/api/v1/auth/logout":
		s.handleLogout(w, r)
		return true
	}
	return false
}

// handleLogin 校验密钥与同源 Origin，签发无状态会话 Cookie。
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOriginRequest(r) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return
	}
	var in loginRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	role := s.loginRole(in.Key)
	if role == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := s.setSessionCookie(w, r, role, in.Remember); err != nil {
		writeSessionUnavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "role": role})
}

// loginRole 按主密钥或当前子站密钥确定登录角色，未匹配返回空串。
func (s *Server) loginRole(key string) string {
	if key == "" {
		return ""
	}
	if s.cfg.ManagerBackendKey != "" &&
		subtle.ConstantTimeCompare([]byte(key), []byte(s.cfg.ManagerBackendKey)) == 1 {
		return sessionRoleMain
	}
	subKey, _, secondary := s.spaceSnapshot()
	if secondary != nil && subKey != "" &&
		subtle.ConstantTimeCompare([]byte(key), []byte(subKey)) == 1 {
		return sessionRoleSubstore
	}
	return ""
}

// handleLogout 撤销服务端会话、清除 Cookie 并返回无内容响应。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOriginRequest(r) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return
	}
	if err := s.revokeSessionFromRequest(r); err != nil {
		writeSessionUnavailable(w)
		return
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// setSessionCookie 创建服务端会话并按 remember 设置会话级或 30 天持久化 Cookie。
func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, role string, remember bool) error {
	secret := s.sessionSecretForRole(role)
	if secret == "" {
		return nil
	}
	now := time.Now()
	exp := now.Add(sessionTTL).Unix()
	rawID, err := s.sessions.create(role, exp, r.UserAgent(), now)
	if err != nil {
		return err
	}
	cookie := &http.Cookie{
		Name: sessionCookieName, Value: signDeviceSessionToken(secret, role, rawID, exp),
		Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: requestIsHTTPS(r),
	}
	if remember {
		cookie.MaxAge = sessionRememberAge
	}
	http.SetCookie(w, cookie)
	return nil
}

// sessionSecretForRole 返回角色对应的当前后端密钥，轮换后旧会话自然失效。
func (s *Server) sessionSecretForRole(role string) string {
	switch role {
	case sessionRoleMain:
		return s.cfg.ManagerBackendKey
	case sessionRoleSubstore:
		key, _, secondary := s.spaceSnapshot()
		if secondary == nil {
			return ""
		}
		return key
	}
	return ""
}

// validateSessionCookie 校验会话 Cookie 并返回角色与当前会话摘要。
func (s *Server) validateSessionCookie(r *http.Request) (string, bool) {
	role, _, ok := s.validateSessionAuth(r)
	return role, ok
}

// bearerToken 从 Authorization 头提取非空 Bearer 令牌。
func bearerToken(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return "", false
	}
	return token, true
}

// authenticatePrivate 优先校验 Bearer 令牌，缺失时回退到会话 Cookie。
func (s *Server) authenticatePrivate(w http.ResponseWriter, r *http.Request) bool {
	if token, ok := bearerToken(r); ok {
		return s.authorizeToken(w, r, token)
	}
	role, currentID, ok := s.validateSessionAuth(r)
	if !ok {
		return false
	}
	if s.handleSessionRoute(w, r, role, currentID) {
		return true
	}
	return s.dispatchPrivate(w, r, role)
}

// authorizeToken 用常量时间比较 Bearer 令牌并分发对应管理处理器。
func (s *Server) authorizeToken(w http.ResponseWriter, r *http.Request, token string) bool {
	if s.rejectNonMainPasskeyToken(w, r, token) {
		return true
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.ManagerBackendKey)) == 1 {
		if s.handleSessionRoute(w, r, sessionRoleMain, "") {
			return true
		}
		if s.handleMainPrivate(w, r) {
			return true
		}
	}
	key, _, secondary := s.spaceSnapshot()
	if secondary != nil && key != "" &&
		subtle.ConstantTimeCompare([]byte(token), []byte(key)) == 1 {
		if s.handleSessionRoute(w, r, sessionRoleSubstore, "") {
			return true
		}
		if s.handleScopedAdmin(w, r, sessionRoleSubstore) {
			return true
		}
		secondary.Studio(w, r)
		return true
	}
	return s.authorizeScopedToken(w, r, token)
}

// rejectNonMainPasskeyToken 拒绝非主管理密钥对 Passkey 路由的访问。
func (s *Server) rejectNonMainPasskeyToken(w http.ResponseWriter, r *http.Request, token string) bool {
	if !isPasskeyPath(r.URL.Path) {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.ManagerBackendKey)) == 1 {
		return false
	}
	http.Error(w, "forbidden", http.StatusForbidden)
	return true
}

// dispatchPrivate 按会话角色分发主管理员或子空间处理器。
func (s *Server) dispatchPrivate(w http.ResponseWriter, r *http.Request, role string) bool {
	if isPasskeyPath(r.URL.Path) && role != sessionRoleMain {
		http.Error(w, "forbidden", http.StatusForbidden)
		return true
	}
	if role == sessionRoleMain {
		return s.handleMainPrivate(w, r)
	}
	if role != sessionRoleSubstore {
		return false
	}
	_, _, secondary := s.spaceSnapshot()
	if secondary == nil {
		http.NotFound(w, r)
		return true
	}
	if s.handleScopedAdmin(w, r, sessionRoleSubstore) {
		return true
	}
	secondary.Studio(w, r)
	return true
}
