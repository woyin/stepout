package server

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	passkeyPath            = "/api/v1/passkeys"
	passkeyBodyLimit       = 64 << 10
	passkeySmallBodyLimit  = 8 << 10
	passkeyMaxNameBytes    = 128
	passkeyKindRegister    = "register"
	passkeyKindLogin       = "login"
	passkeySpaceHeaderName = "X-Stepout-Space"
)

var (
	errPasskeyTooLarge    = errors.New("passkey request too large")
	errPasskeyBadJSON     = errors.New("passkey invalid json")
	errPasskeyContentType = errors.New("passkey invalid content type")
)

// passkeyOrigin 描述固定由 StudioHost 派生的依赖方标识与期望来源。
type passkeyOrigin struct {
	rpID      string
	authority string
	origin    string
	loopback  bool
}

// passkeyUser 实现 webauthn.User，仅代表唯一的主空间主管理员。
type passkeyUser struct {
	id    []byte
	name  string
	creds []webauthn.Credential
}

// WebAuthnID 返回稳定的主管理员用户句柄。
func (u *passkeyUser) WebAuthnID() []byte { return u.id }

// WebAuthnName 返回展示用账户名。
func (u *passkeyUser) WebAuthnName() string { return u.name }

// WebAuthnDisplayName 返回更友好的账户显示名。
func (u *passkeyUser) WebAuthnDisplayName() string { return "Stepout 管理员" }

// WebAuthnCredentials 返回当前已注册凭据列表。
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// passkeyRegisterBeginRequest 描述注册开始接口请求体。
type passkeyRegisterBeginRequest struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// passkeyFinishRequest 描述注册或登录完成接口请求体。
type passkeyFinishRequest struct {
	ChallengeID string          `json:"challengeId"`
	Credential  json.RawMessage `json:"credential"`
	Remember    bool            `json:"remember"`
}

// passkeyLoginBeginRequest 描述公开登录开始接口的空请求体。
type passkeyLoginBeginRequest struct{}

// passkeyBeginResponse 描述开始接口返回的一次性挑战标识与浏览器选项。
type passkeyBeginResponse struct {
	ChallengeID string `json:"challengeId"`
	PublicKey   any    `json:"publicKey"`
}

// isPasskeyPath 判断路径是否属于 Passkey 管理或公开端点。
func isPasskeyPath(path string) bool {
	return path == passkeyPath || strings.HasPrefix(path, passkeyPath+"/")
}

// passkeyOriginConfig 从 StudioHost 派生固定 RP 与严格来源，未配置时禁用。
func (s *Server) passkeyOriginConfig() (passkeyOrigin, bool) {
	if s.cfg.StudioHost == "" || s.cfg.ManagerBackendKey == "" {
		return passkeyOrigin{}, false
	}
	authority, host, ok := parsePasskeyAuthority(s.cfg.StudioHost)
	if !ok {
		return passkeyOrigin{}, false
	}
	loopback := isPasskeyLoopbackHost(host)
	scheme := "https"
	if loopback {
		scheme = "http"
	}
	return passkeyOrigin{
		rpID: host, authority: authority, origin: scheme + "://" + authority, loopback: loopback,
	}, true
}

// parsePasskeyAuthority 规范化 StudioHost 并拆分主机与可选端口。
func parsePasskeyAuthority(raw string) (string, string, bool) {
	authority := strings.ToLower(strings.TrimSpace(raw))
	if authority == "" || strings.Contains(authority, "://") ||
		strings.ContainsAny(authority, "/?#@") {
		return "", "", false
	}
	host := authority
	if h, _, err := net.SplitHostPort(authority); err == nil {
		host = h
	}
	if host == "" {
		return "", "", false
	}
	return authority, host, true
}

// isPasskeyLoopbackHost 判断主机是否为允许 HTTP 的本机地址。
func isPasskeyLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// passkeyWebAuthn 使用固定 RP 配置构造强制用户验证的 WebAuthn 实例。
func (s *Server) passkeyWebAuthn(o passkeyOrigin) (*webauthn.WebAuthn, error) {
	cfg := &webauthn.Config{
		RPID:          o.rpID,
		RPDisplayName: "Stepout",
		RPOrigins:     []string{o.origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			UserVerification: protocol.VerificationRequired,
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
		},
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyChallengeTTL},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyChallengeTTL},
		},
	}
	return webauthn.New(cfg)
}

// passkeyRequestAmbiguous 拒绝带查询串、原始路径、重复头或子站空间头的请求。
func passkeyRequestAmbiguous(r *http.Request) bool {
	if r.URL.RawPath != "" || r.URL.Opaque != "" || r.URL.RawQuery != "" {
		return true
	}
	if len(r.Header.Values("Authorization")) > 1 {
		return true
	}
	if len(r.Header.Values(passkeySpaceHeaderName)) > 1 {
		return true
	}
	return r.Header.Get(passkeySpaceHeaderName) != ""
}

// passkeyRequestMatchesOrigin 严格校验主机、HTTPS（仅本机允许 HTTP）与 Origin 头。
func passkeyRequestMatchesOrigin(r *http.Request, o passkeyOrigin, requireOrigin bool) bool {
	if requestHost(r.Host) != o.rpID {
		return false
	}
	if o.authority != o.rpID && !strings.EqualFold(r.Host, o.authority) {
		return false
	}
	if !o.loopback && !requestIsHTTPS(r) {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return !requireOrigin
	}
	return strings.EqualFold(strings.TrimSpace(origin), o.origin)
}

// passkeyMethod 仅允许指定方法，否则返回 405 与 Allow 头。
func passkeyMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

// writePasskeyError 输出纯文本错误响应。
func writePasskeyError(w http.ResponseWriter, status int, msg string) {
	http.Error(w, msg, status)
}

// writePasskeyJSON 输出 JSON 响应。
func writePasskeyJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writePasskeyDecodeError 将请求体解码错误映射为对应状态码。
func writePasskeyDecodeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errPasskeyTooLarge):
		writePasskeyError(w, http.StatusRequestEntityTooLarge, "request too large")
	case errors.Is(err, errPasskeyContentType):
		writePasskeyError(w, http.StatusUnsupportedMediaType, "unsupported media type")
	default:
		writePasskeyError(w, http.StatusBadRequest, "invalid request")
	}
}

// writePasskeyStoreError 将凭据存储错误映射为对应状态码。
func writePasskeyStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errPasskeyDuplicate):
		writePasskeyError(w, http.StatusConflict, "passkey already exists")
	case errors.Is(err, errPasskeyStoreFull):
		writePasskeyError(w, http.StatusConflict, "passkey limit reached")
	case errors.Is(err, errPasskeyNotFound):
		writePasskeyError(w, http.StatusNotFound, "passkey not found")
	default:
		writePasskeyError(w, http.StatusServiceUnavailable, "passkey store unavailable")
	}
}

// decodePasskeyBody 以大小上限严格解码单个 JSON 对象，拒绝未知字段与尾随内容。
func decodePasskeyBody(r *http.Request, limit int64, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" &&
		!strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return errPasskeyContentType
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return errPasskeyBadJSON
	}
	if int64(len(raw)) > limit {
		return errPasskeyTooLarge
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errPasskeyBadJSON
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errPasskeyBadJSON
	}
	return nil
}

// validPasskeyName 校验凭据名称非空、字节数受限且不含控制字符。
func validPasskeyName(name string) bool {
	if len(name) == 0 || len(name) > passkeyMaxNameBytes || strings.TrimSpace(name) == "" {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// validPasskeyID 校验凭据标识仅含 URL 安全字符且长度受限。
func validPasskeyID(id string) bool {
	if id == "" || len(id) > 512 {
		return false
	}
	return strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == ""
}

// passkeyUserID 返回跨重启稳定的主管理员用户句柄字节。
func passkeyUserID() []byte {
	sum := sha256.Sum256([]byte("stepout-main-admin-user-v1"))
	return sum[:]
}

// buildPasskeyUser 根据已存凭据构造 webauthn.User。
func buildPasskeyUser(records []passkeyRecord) *passkeyUser {
	creds := make([]webauthn.Credential, 0, len(records))
	for _, rec := range records {
		creds = append(creds, rec.Credential)
	}
	return &passkeyUser{id: passkeyUserID(), name: "main", creds: creds}
}

// passkeyPreflight 校验请求来源，失败时写出 403。
func passkeyPreflight(w http.ResponseWriter, r *http.Request, o passkeyOrigin, requireOrigin bool) bool {
	if passkeyRequestMatchesOrigin(r, o, requireOrigin) {
		return true
	}
	writePasskeyError(w, http.StatusForbidden, "cross-origin request rejected")
	return false
}

// handlePasskeyPublic 在鉴权前处理公开登录端点与需重新核对主密钥的注册开始端点。
func (s *Server) handlePasskeyPublic(w http.ResponseWriter, r *http.Request) bool {
	if !isPasskeyPath(r.URL.Path) {
		return false
	}
	o, ok := s.passkeyOriginConfig()
	if !ok || s.passkeys == nil || s.passkeyChallenges == nil {
		http.NotFound(w, r)
		return true
	}
	if passkeyRequestAmbiguous(r) {
		writePasskeyError(w, http.StatusBadRequest, "ambiguous request")
		return true
	}
	sub := strings.TrimPrefix(r.URL.Path, passkeyPath+"/")
	switch sub {
	case "register/begin":
		s.handlePasskeyRegisterBegin(w, r, o)
		return true
	case "login/begin":
		s.handlePasskeyLoginBegin(w, r, o)
		return true
	case "login/finish":
		s.handlePasskeyLoginFinish(w, r, o)
		return true
	}
	return false
}

// handlePasskeyAdmin 处理仅主管理员可访问的列表、删除与注册完成端点。
func (s *Server) handlePasskeyAdmin(w http.ResponseWriter, r *http.Request) {
	o, ok := s.passkeyOriginConfig()
	if !ok || s.passkeys == nil || s.passkeyChallenges == nil {
		http.NotFound(w, r)
		return
	}
	if passkeyRequestAmbiguous(r) {
		writePasskeyError(w, http.StatusBadRequest, "ambiguous request")
		return
	}
	if r.URL.Path == passkeyPath {
		s.handlePasskeyList(w, r, o)
		return
	}
	sub := strings.TrimPrefix(r.URL.Path, passkeyPath+"/")
	if sub == "register/finish" {
		s.handlePasskeyRegisterFinish(w, r, o)
		return
	}
	s.handlePasskeyDelete(w, r, o, sub)
}

// handlePasskeyList 返回裸数组形式的脱敏凭据列表。
func (s *Server) handlePasskeyList(w http.ResponseWriter, r *http.Request, o passkeyOrigin) {
	if !passkeyMethod(w, r, http.MethodGet) || !passkeyPreflight(w, r, o, false) {
		return
	}
	views, err := s.passkeys.list()
	if err != nil {
		writePasskeyStoreError(w, err)
		return
	}
	writePasskeyJSON(w, http.StatusOK, views)
}

// handlePasskeyDelete 按凭据标识撤销 Passkey。
func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request, o passkeyOrigin, id string) {
	if !validPasskeyID(id) {
		http.NotFound(w, r)
		return
	}
	if !passkeyMethod(w, r, http.MethodDelete) || !passkeyPreflight(w, r, o, true) {
		return
	}
	found, err := s.passkeys.delete(id)
	if err != nil {
		writePasskeyStoreError(w, err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePasskeyRegisterBegin 核对主密钥后开始注册并返回浏览器直接可用的选项。
func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request, o passkeyOrigin) {
	if !passkeyMethod(w, r, http.MethodPost) || !passkeyPreflight(w, r, o, true) {
		return
	}
	var in passkeyRegisterBeginRequest
	if err := decodePasskeyBody(r, passkeySmallBodyLimit, &in); err != nil {
		writePasskeyDecodeError(w, err)
		return
	}
	if !validPasskeyName(in.Name) {
		writePasskeyError(w, http.StatusBadRequest, "invalid name")
		return
	}
	if subtle.ConstantTimeCompare([]byte(in.Key), []byte(s.cfg.ManagerBackendKey)) != 1 {
		writePasskeyError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	records, err := s.passkeys.snapshot()
	if err != nil {
		writePasskeyStoreError(w, err)
		return
	}
	if len(records) >= passkeyMaxCredentials {
		writePasskeyError(w, http.StatusConflict, "passkey limit reached")
		return
	}
	creation, session, err := s.beginPasskeyRegistration(o, records)
	if err != nil {
		writePasskeyError(w, http.StatusServiceUnavailable, "passkey unavailable")
		return
	}
	id, err := s.passkeyChallenges.put(passkeyKindRegister, strings.TrimSpace(in.Name), *session, time.Now())
	if err != nil {
		writePasskeyError(w, http.StatusTooManyRequests, "too many pending passkey requests")
		return
	}
	writePasskeyJSON(w, http.StatusOK, passkeyBeginResponse{ChallengeID: id, PublicKey: creation.Response})
}

// beginPasskeyRegistration 构造注册选项并排除已注册凭据。
func (s *Server) beginPasskeyRegistration(o passkeyOrigin, records []passkeyRecord) (*protocol.CredentialCreation, *webauthn.SessionData, error) {
	wa, err := s.passkeyWebAuthn(o)
	if err != nil {
		return nil, nil, err
	}
	exclusions := make([]protocol.CredentialDescriptor, 0, len(records))
	for _, rec := range records {
		exclusions = append(exclusions, rec.Credential.Descriptor())
	}
	return wa.BeginRegistration(
		buildPasskeyUser(records),
		webauthn.WithExclusions(exclusions),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementPreferred),
	)
}

// handlePasskeyRegisterFinish 在已主鉴权的前提下验证并持久化新凭据。
func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request, o passkeyOrigin) {
	if !passkeyMethod(w, r, http.MethodPost) || !passkeyPreflight(w, r, o, true) {
		return
	}
	in, ok := decodePasskeyFinish(w, r)
	if !ok {
		return
	}
	ch, ok := s.passkeyChallenges.take(in.ChallengeID, passkeyKindRegister, time.Now())
	if !ok {
		writePasskeyError(w, http.StatusBadRequest, "invalid or expired challenge")
		return
	}
	cred, status := s.verifyPasskeyRegistration(o, ch, in.Credential)
	if status != 0 {
		writePasskeyError(w, status, "registration verification failed")
		return
	}
	view, err := s.passkeys.add(ch.name, *cred, time.Now())
	if err != nil {
		writePasskeyStoreError(w, err)
		return
	}
	writePasskeyJSON(w, http.StatusOK, map[string]any{
		"ok": true, "id": view.ID, "name": view.Name, "createdAt": view.CreatedAt,
	})
}

// verifyPasskeyRegistration 解析浏览器凭据并执行完整注册验证。
func (s *Server) verifyPasskeyRegistration(o passkeyOrigin, ch passkeyChallenge, raw json.RawMessage) (*webauthn.Credential, int) {
	wa, err := s.passkeyWebAuthn(o)
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(raw)
	if err != nil {
		return nil, http.StatusBadRequest
	}
	records, err := s.passkeys.snapshot()
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	cred, err := wa.CreateCredential(buildPasskeyUser(records), ch.session, parsed)
	if err != nil {
		return nil, http.StatusBadRequest
	}
	return cred, 0
}

// handlePasskeyLoginBegin 公开开始登录并返回浏览器直接可用的断言选项。
func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request, o passkeyOrigin) {
	if !passkeyMethod(w, r, http.MethodPost) || !passkeyPreflight(w, r, o, true) {
		return
	}
	var in passkeyLoginBeginRequest
	if err := decodePasskeyBody(r, passkeySmallBodyLimit, &in); err != nil {
		writePasskeyDecodeError(w, err)
		return
	}
	assertion, session, err := s.beginPasskeyLogin(o)
	if err != nil {
		writePasskeyError(w, http.StatusBadRequest, "no passkey available")
		return
	}
	id, err := s.passkeyChallenges.put(passkeyKindLogin, "", *session, time.Now())
	if err != nil {
		writePasskeyError(w, http.StatusTooManyRequests, "too many pending passkey requests")
		return
	}
	writePasskeyJSON(w, http.StatusOK, passkeyBeginResponse{ChallengeID: id, PublicKey: assertion.Response})
}

// beginPasskeyLogin 读取已存凭据并构造登录断言选项。
func (s *Server) beginPasskeyLogin(o passkeyOrigin) (*protocol.CredentialAssertion, *webauthn.SessionData, error) {
	records, err := s.passkeys.snapshot()
	if err != nil {
		return nil, nil, err
	}
	if len(records) == 0 {
		return nil, nil, errPasskeyNotFound
	}
	wa, err := s.passkeyWebAuthn(o)
	if err != nil {
		return nil, nil, err
	}
	return wa.BeginLogin(buildPasskeyUser(records))
}

// handlePasskeyLoginFinish 验证断言、更新计数器并签发既有主管理员会话 Cookie。
func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request, o passkeyOrigin) {
	if !passkeyMethod(w, r, http.MethodPost) || !passkeyPreflight(w, r, o, true) {
		return
	}
	in, ok := decodePasskeyFinish(w, r)
	if !ok {
		return
	}
	ch, ok := s.passkeyChallenges.take(in.ChallengeID, passkeyKindLogin, time.Now())
	if !ok {
		writePasskeyError(w, http.StatusBadRequest, "invalid or expired challenge")
		return
	}
	validated, status := s.verifyPasskeyLogin(o, ch, in.Credential)
	if status != 0 {
		writePasskeyError(w, status, "passkey verification failed")
		return
	}
	if err := s.passkeys.update(*validated); err != nil {
		writePasskeyStoreError(w, err)
		return
	}
	if err := s.setSessionCookie(w, r, sessionRoleMain, in.Remember); err != nil {
		writeSessionUnavailable(w)
		return
	}
	writePasskeyJSON(w, http.StatusOK, map[string]any{"ok": true, "role": sessionRoleMain})
}

// verifyPasskeyLogin 解析断言并执行完整登录验证。
func (s *Server) verifyPasskeyLogin(o passkeyOrigin, ch passkeyChallenge, raw json.RawMessage) (*webauthn.Credential, int) {
	wa, err := s.passkeyWebAuthn(o)
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	records, err := s.passkeys.snapshot()
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(raw)
	if err != nil {
		return nil, http.StatusUnauthorized
	}
	validated, err := wa.ValidateLogin(buildPasskeyUser(records), ch.session, parsed)
	if err != nil {
		return nil, http.StatusUnauthorized
	}
	return validated, 0
}

// decodePasskeyFinish 严格解码完成接口请求并校验必需字段。
func decodePasskeyFinish(w http.ResponseWriter, r *http.Request) (passkeyFinishRequest, bool) {
	var in passkeyFinishRequest
	if err := decodePasskeyBody(r, passkeyBodyLimit, &in); err != nil {
		writePasskeyDecodeError(w, err)
		return in, false
	}
	if in.ChallengeID == "" || len(in.Credential) == 0 {
		writePasskeyError(w, http.StatusBadRequest, "invalid request")
		return in, false
	}
	return in, true
}
