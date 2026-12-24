package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	sessionIDBytes      = 16
	sessionMACBytes     = sha256.Size
	sessionDeviceMaxLen = 80
)

// newSessionID 生成 16 字节随机独立会话标识。
func newSessionID() ([]byte, error) {
	raw := make([]byte, sessionIDBytes)
	_, err := rand.Read(raw)
	return raw, err
}

// sessionRecordID 计算会话标识摘要作为存储主键，避免落盘明文凭据。
func sessionRecordID(raw []byte) string {
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// sessionLegacyID 计算旧令牌摘要作为迁移会话的存储主键。
func sessionLegacyID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// signDeviceSessionToken 生成兼容 role|exp 载荷并携带随机会话标识与完整 HMAC 签名的新令牌。
func signDeviceSessionToken(secret, role string, rawID []byte, exp int64) string {
	payload := role + "|" + strconv.FormatInt(exp, 10)
	sig := make([]byte, 0, sessionIDBytes+sessionMACBytes)
	sig = append(sig, rawID...)
	mac := hmac.New(sha256.New, deriveSessionKey(secret))
	mac.Write([]byte(payload + "|" + base64.RawURLEncoding.EncodeToString(rawID)))
	sig = append(sig, mac.Sum(nil)...)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(sig)
}

// verifyDeviceSignature 校验新令牌的随机会话标识与完整 HMAC 签名。
func verifyDeviceSignature(secret, payload string, sig []byte) ([]byte, bool) {
	if len(sig) != sessionIDBytes+sessionMACBytes {
		return nil, false
	}
	rawID := append([]byte(nil), sig[:sessionIDBytes]...)
	mac := hmac.New(sha256.New, deriveSessionKey(secret))
	mac.Write([]byte(payload + "|" + base64.RawURLEncoding.EncodeToString(rawID)))
	expected := mac.Sum(nil)
	return rawID, subtle.ConstantTimeCompare(expected, sig[sessionIDBytes:]) == 1
}

// sessionPayloadExpiry 从已解析载荷中提取过期时间戳。
func sessionPayloadExpiry(payload string) (int64, bool) {
	parts := strings.Split(payload, "|")
	if len(parts) != 2 {
		return 0, false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return exp, true
}

// detectBrowser 从 User-Agent 提取简短浏览器名称。
func detectBrowser(ua string) string {
	lower := strings.ToLower(ua)
	switch {
	case strings.Contains(lower, "edg/"):
		return "Edge"
	case strings.Contains(lower, "chrome/"):
		return "Chrome"
	case strings.Contains(lower, "firefox/"):
		return "Firefox"
	case strings.Contains(lower, "safari/"):
		return "Safari"
	case strings.Contains(lower, "curl/"):
		return "curl"
	}
	return ""
}

// detectOS 从 User-Agent 提取简短操作系统名称。
func detectOS(ua string) string {
	lower := strings.ToLower(ua)
	switch {
	case strings.Contains(lower, "windows"):
		return "Windows"
	case strings.Contains(lower, "android"):
		return "Android"
	case strings.Contains(lower, "iphone"), strings.Contains(lower, "ipad"):
		return "iOS"
	case strings.Contains(lower, "mac os x"), strings.Contains(lower, "macintosh"):
		return "macOS"
	case strings.Contains(lower, "linux"):
		return "Linux"
	}
	return ""
}

// sanitizeDevice 过滤控制字符并截断未知 User-Agent。
func sanitizeDevice(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r < 32 || r == 127 {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= sessionDeviceMaxLen {
			break
		}
	}
	text := strings.TrimSpace(b.String())
	if text == "" {
		return "unknown device"
	}
	return text
}

// truncateDevice 按字符数截断设备说明，避免存储无限增长。
func truncateDevice(text string) string {
	runes := []rune(text)
	if len(runes) <= sessionDeviceMaxLen {
		return text
	}
	return string(runes[:sessionDeviceMaxLen])
}

// shortDeviceDescription 根据 User-Agent 生成简短设备说明。
func shortDeviceDescription(ua string) string {
	trimmed := strings.TrimSpace(ua)
	if trimmed == "" {
		return "unknown device"
	}
	browser := detectBrowser(trimmed)
	osName := detectOS(trimmed)
	desc := sanitizeDevice(trimmed)
	switch {
	case browser != "" && osName != "":
		desc = browser + " / " + osName
	case browser != "":
		desc = browser
	case osName != "":
		desc = osName
	}
	return truncateDevice(desc)
}

// validateSessionAuth 校验 Cookie 签名、角色、过期时间与会话记录存在性及撤销状态。
func (s *Server) validateSessionAuth(r *http.Request) (string, string, bool) {
	token, ok := sessionCookieToken(r)
	if !ok {
		return "", "", false
	}
	now := time.Now()
	role, payload, sig, ok := parseSessionToken(token, now)
	if !ok {
		return "", "", false
	}
	secret := s.sessionSecretForRole(role)
	if secret == "" {
		return "", "", false
	}
	exp, ok := sessionPayloadExpiry(payload)
	if !ok {
		return "", "", false
	}
	return s.validateSessionCredential(secret, role, payload, sig, exp, now, r.UserAgent(), token)
}

// sessionCookieToken 读取请求携带的非空会话 Cookie 值。
func sessionCookieToken(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return "", false
	}
	return cookie.Value, true
}

// validateSessionCredential 校验新格式设备会话或迁移旧格式令牌。
func (s *Server) validateSessionCredential(secret, role, payload string, sig []byte, exp int64, now time.Time, ua, token string) (string, string, bool) {
	if len(sig) == sessionIDBytes+sessionMACBytes {
		rawID, valid := verifyDeviceSignature(secret, payload, sig)
		if !valid {
			return "", "", false
		}
		key := sessionRecordID(rawID)
		if !s.sessions.validateExisting(key, role, exp, now) {
			return "", "", false
		}
		return role, key, true
	}
	if len(sig) != sha256.Size || !verifySessionSignature(secret, payload, sig) {
		return "", "", false
	}
	key := sessionLegacyID(token)
	if !s.sessions.migrateLegacy(key, role, exp, now, ua) {
		return "", "", false
	}
	return role, key, true
}

// revokeSessionFromRequest 在退出时撤销请求携带的合法会话令牌并返回写盘错误。
func (s *Server) revokeSessionFromRequest(r *http.Request) error {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	now := time.Now()
	role, payload, sig, ok := parseSessionToken(cookie.Value, now)
	if !ok {
		return nil
	}
	secret := s.sessionSecretForRole(role)
	if secret == "" {
		return nil
	}
	exp, ok := sessionPayloadExpiry(payload)
	if !ok {
		return nil
	}
	if len(sig) == sessionIDBytes+sessionMACBytes {
		rawID, valid := verifyDeviceSignature(secret, payload, sig)
		if !valid {
			return nil
		}
		return s.sessions.revoke(sessionRecordID(rawID), role, exp, now, r.UserAgent(), false)
	}
	if len(sig) != sha256.Size || !verifySessionSignature(secret, payload, sig) {
		return nil
	}
	return s.sessions.revoke(sessionLegacyID(cookie.Value), role, exp, now, r.UserAgent(), true)
}

// clearSessionCookie 下发立即过期的会话 Cookie。
func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	cookie := &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: requestIsHTTPS(r),
	}
	http.SetCookie(w, cookie)
}

// writeSessionUnavailable 返回可重试的 503 响应并附带 Retry-After。
func writeSessionUnavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "1")
	http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
}

// writeSessions 输出当前角色的会话列表 JSON，存储不可用时返回 503。
func (s *Server) writeSessions(w http.ResponseWriter, role, currentID string) {
	rows, err := s.sessions.list(role, currentID, time.Now())
	if err != nil {
		writeSessionUnavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(sessionListResponse{
		Sessions:         rows,
		CurrentSessionID: currentID,
	})
}

// handleSessionRoute 处理已鉴权会话列表与撤销接口，返回是否已处理。
func (s *Server) handleSessionRoute(w http.ResponseWriter, r *http.Request, role, currentID string) bool {
	if r.URL.Path == "/api/v1/auth/sessions" {
		s.handleSessionList(w, r, role, currentID)
		return true
	}
	id, ok := strings.CutPrefix(r.URL.Path, "/api/v1/auth/sessions/")
	if !ok {
		return false
	}
	s.handleSessionDelete(w, r, role, currentID, id)
	return true
}

// handleSessionList 处理会话列表请求并校验请求方法。
func (s *Server) handleSessionList(w http.ResponseWriter, r *http.Request, role, currentID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.writeSessions(w, role, currentID)
}

// handleSessionDelete 处理按标识撤销会话请求，校验标识、方法、来源与角色归属。
func (s *Server) handleSessionDelete(w http.ResponseWriter, r *http.Request, role, currentID, id string) {
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOriginRequest(r) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return
	}
	found, err := s.sessions.revokeByID(id, role, time.Now())
	if err != nil {
		writeSessionUnavailable(w)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	if id == currentID {
		clearSessionCookie(w, r)
	}
	w.WriteHeader(http.StatusNoContent)
}
