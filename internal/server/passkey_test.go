package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

const passkeyTestOrigin = "https://" + adminSite

// passkeyTestAuth 模拟浏览器虚拟认证器，使用真实 ECDSA 密钥签名。
type passkeyTestAuth struct {
	credID  []byte
	priv    *ecdsa.PrivateKey
	counter uint32
}

// newPasskeyTestAuth 生成测试用 P-256 凭据密钥与随机凭据标识。
func newPasskeyTestAuth(t *testing.T) *passkeyTestAuth {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	credID := make([]byte, 32)
	if _, err := rand.Read(credID); err != nil {
		t.Fatal(err)
	}
	return &passkeyTestAuth{credID: credID, priv: priv}
}

// cborHead 编码 CBOR 主类型与长度前缀。
func cborHead(major byte, n int) []byte {
	if n < 24 {
		return []byte{major<<5 | byte(n)}
	}
	if n < 256 {
		return []byte{major<<5 | 24, byte(n)}
	}
	return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
}

// cborBytes 编码 CBOR 字节串。
func cborBytes(b []byte) []byte {
	out := cborHead(2, len(b))
	return append(out, b...)
}

// cborText 编码 CBOR 文本串。
func cborText(s string) []byte {
	out := cborHead(3, len(s))
	return append(out, []byte(s)...)
}

// cborInt 编码 CBOR 有符号整数。
func cborInt(v int) []byte {
	if v >= 0 {
		return cborHead(0, v)
	}
	return cborHead(1, -1-v)
}

// cosePublicKey 编码 P-256 COSE 公钥映射。
func (a *passkeyTestAuth) cosePublicKey() []byte {
	x := a.priv.PublicKey.X.FillBytes(make([]byte, 32))
	y := a.priv.PublicKey.Y.FillBytes(make([]byte, 32))
	out := cborHead(5, 5)
	for _, pair := range [][2]int{{1, 2}, {3, -7}, {-1, 1}} {
		out = append(out, cborInt(pair[0])...)
		out = append(out, cborInt(pair[1])...)
	}
	out = append(out, cborInt(-2)...)
	out = append(out, cborBytes(x)...)
	out = append(out, cborInt(-3)...)
	out = append(out, cborBytes(y)...)
	return out
}

// attestationObject 编码 fmt=none 的 CBOR 证明对象。
func attestationObject(authData []byte) []byte {
	out := cborHead(5, 3)
	out = append(out, cborText("fmt")...)
	out = append(out, cborText("none")...)
	out = append(out, cborText("attStmt")...)
	out = append(out, cborHead(5, 0)...)
	out = append(out, cborText("authData")...)
	out = append(out, cborBytes(authData)...)
	return out
}

// b64 返回无填充 base64url 编码。
func b64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// clientData 构造浏览器 clientDataJSON 字节。
func clientData(typ, challenge, origin string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false,
	})
	return raw
}

// registrationCredential 生成浏览器 create() 的 toJSON 结果。
func (a *passkeyTestAuth) registrationCredential(rpID, origin, challenge string) map[string]any {
	rpHash := sha256.Sum256([]byte(rpID))
	authData := append([]byte{}, rpHash[:]...)
	authData = append(authData, 0x45, 0, 0, 0, 0)
	authData = append(authData, make([]byte, 16)...)
	authData = append(authData, byte(len(a.credID)>>8), byte(len(a.credID)))
	authData = append(authData, a.credID...)
	authData = append(authData, a.cosePublicKey()...)
	return map[string]any{
		"id": b64(a.credID), "rawId": b64(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64(clientData("webauthn.create", challenge, origin)),
			"attestationObject": b64(attestationObject(authData)),
		},
		"clientExtensionResults": map[string]any{},
	}
}

// loginCredential 生成浏览器 get() 的 toJSON 结果并递增计数器。
func (a *passkeyTestAuth) loginCredential(rpID, origin, challenge string) map[string]any {
	a.counter++
	rpHash := sha256.Sum256([]byte(rpID))
	authData := append([]byte{}, rpHash[:]...)
	authData = append(authData, 0x05, byte(a.counter>>24), byte(a.counter>>16), byte(a.counter>>8), byte(a.counter))
	cd := clientData("webauthn.get", challenge, origin)
	cdHash := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, authData...), cdHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.priv, digest[:])
	if err != nil {
		panic(err)
	}
	return map[string]any{
		"id": b64(a.credID), "rawId": b64(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64(cd),
			"authenticatorData": b64(authData),
			"signature":         b64(sig),
			"userHandle":        b64(passkeyUserID()),
		},
		"clientExtensionResults": map[string]any{},
	}
}

// passkeyHTTP 发送带 Host、Origin 与可选 TLS 的请求。
func passkeyHTTP(t *testing.T, s *Server, host, method, path, origin, bearer string, body any, secure bool) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	switch v := body.(type) {
	case nil:
		reader = strings.NewReader("")
	case string:
		reader = strings.NewReader(v)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		reader = strings.NewReader(string(raw))
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = host
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if secure {
		req.TLS = &tls.ConnectionState{}
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// passkeyBeginResult 描述开始接口响应结构。
type passkeyBeginResult struct {
	ChallengeID string         `json:"challengeId"`
	PublicKey   map[string]any `json:"publicKey"`
}

// decodePasskeyBegin 解析开始接口响应并校验挑战标识与公开密钥选项。
func decodePasskeyBegin(t *testing.T, w *httptest.ResponseRecorder) passkeyBeginResult {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("begin status=%d body=%s", w.Code, w.Body.String())
	}
	var out passkeyBeginResult
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.ChallengeID == "" || out.PublicKey == nil {
		t.Fatalf("missing begin fields: %s", w.Body.String())
	}
	return out
}

// registerPasskey 完成一次完整注册并返回测试认证器与凭据标识。
func registerPasskey(t *testing.T, s *Server, host, origin string, secure bool, name string) (*passkeyTestAuth, string) {
	t.Helper()
	auth := newPasskeyTestAuth(t)
	begin := decodePasskeyBegin(t, passkeyHTTP(t, s, host, "POST", "/api/v1/passkeys/register/begin", origin,
		"", map[string]any{"name": name, "key": managerTestKey}, secure))
	challenge, _ := begin.PublicKey["challenge"].(string)
	rp := begin.PublicKey["rp"].(map[string]any)
	rpID, _ := rp["id"].(string)
	cred := auth.registrationCredential(rpID, origin, challenge)
	w := passkeyHTTP(t, s, host, "POST", "/api/v1/passkeys/register/finish", origin, managerTestKey,
		map[string]any{"challengeId": begin.ChallengeID, "credential": cred, "remember": true}, secure)
	if w.Code != http.StatusOK {
		t.Fatalf("register finish status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("bad register finish body: %s", w.Body.String())
	}
	return auth, out.ID
}

// loginPasskey 完成一次登录并返回响应与 Cookie。
func loginPasskey(t *testing.T, s *Server, host, origin string, secure bool, auth *passkeyTestAuth, remember bool) (*httptest.ResponseRecorder, *http.Cookie) {
	t.Helper()
	begin := decodePasskeyBegin(t, passkeyHTTP(t, s, host, "POST", "/api/v1/passkeys/login/begin", origin,
		"", map[string]any{}, secure))
	challenge, _ := begin.PublicKey["challenge"].(string)
	rpID, _ := begin.PublicKey["rpId"].(string)
	cred := auth.loginCredential(rpID, origin, challenge)
	w := passkeyHTTP(t, s, host, "POST", "/api/v1/passkeys/login/finish", origin, "",
		map[string]any{"challengeId": begin.ChallengeID, "credential": cred, "remember": remember}, secure)
	cookies := w.Result().Cookies()
	if len(cookies) == 0 {
		return w, nil
	}
	return w, cookies[0]
}

// TestPasskeyDisabledWithoutStudioHost 验证未配置 StudioHost 时 Passkey 完全禁用。
func TestPasskeyDisabledWithoutStudioHost(t *testing.T) {
	cfg := managerConfig(t)
	cfg.StudioHost = ""
	s := New(cfg)
	if s.startupErr != nil {
		t.Fatal(s.startupErr)
	}
	defer s.Shutdown(context.Background())
	w := passkeyHTTP(t, s, "localhost", "POST", "/api/v1/passkeys/login/begin", "http://localhost", "", map[string]any{}, false)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled login begin status=%d", w.Code)
	}
	w = passkeyHTTP(t, s, "localhost", "GET", "/api/v1/passkeys", "", managerTestKey, nil, false)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled list status=%d", w.Code)
	}
	cfg2 := managerConfig(t)
	cfg2.StudioHost = "https://stepout.example"
	s2 := New(cfg2)
	defer s2.Shutdown(context.Background())
	if _, ok := s2.passkeyOriginConfig(); ok {
		t.Fatal("scheme in StudioHost should be rejected")
	}
}

// TestPasskeyRegisterListLoginRestart 覆盖完整注册、列表、登录、持久化重启与删除流程。
func TestPasskeyRegisterListLoginRestart(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	auth, id := registerPasskey(t, s, adminSite, passkeyTestOrigin, true, "主密钥")
	if _, err := os.Stat(filepath.Join(cfg.ManagerDataDir, passkeyStoreName)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(cfg.ManagerDataDir, passkeyStoreName))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("store mode wrong: %v err=%v", info, err)
	}
	dirInfo, _ := os.Stat(cfg.ManagerDataDir)
	if dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("dir mode wrong: %v", dirInfo.Mode().Perm())
	}
	w := passkeyHTTP(t, s, adminSite, "GET", "/api/v1/passkeys", "", managerTestKey, nil, true)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	var views []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &views); err != nil || len(views) != 1 {
		t.Fatalf("unexpected list: %s", w.Body.String())
	}
	if views[0]["id"] != id || views[0]["name"] != "主密钥" || views[0]["createdAt"] == nil {
		t.Fatalf("unexpected view: %v", views[0])
	}
	if strings.Contains(w.Body.String(), "credential") || strings.Contains(w.Body.String(), "publicKey") {
		t.Fatalf("list leaked credential: %s", w.Body.String())
	}
	loginW, cookie := loginPasskey(t, s, adminSite, passkeyTestOrigin, true, auth, true)
	if loginW.Code != http.StatusOK || cookie == nil || !cookie.HttpOnly || cookie.MaxAge != 30*86400 {
		t.Fatalf("login status=%d cookie=%+v body=%s", loginW.Code, cookie, loginW.Body.String())
	}
	spaces := passkeyHTTP(t, s, adminSite, "GET", "/api/v1/subscriptions", "", "", nil, true)
	if spaces.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated subscriptions status=%d", spaces.Code)
	}
	spacesReq := httptest.NewRequest("GET", "/api/v1/subscriptions", nil)
	spacesReq.Host = adminSite
	spacesReq.TLS = &tls.ConnectionState{}
	spacesReq.AddCookie(cookie)
	spacesRec := httptest.NewRecorder()
	s.ServeHTTP(spacesRec, spacesReq)
	if spacesRec.Code != http.StatusOK {
		t.Fatalf("cookie session status=%d body=%s", spacesRec.Code, spacesRec.Body.String())
	}
	s.Shutdown(context.Background())
	s = openApp(t, cfg)
	loginW, cookie = loginPasskey(t, s, adminSite, passkeyTestOrigin, true, auth, false)
	if loginW.Code != http.StatusOK || cookie == nil || cookie.MaxAge != 0 {
		t.Fatalf("restart login status=%d body=%s", loginW.Code, loginW.Body.String())
	}
	del := passkeyHTTP(t, s, adminSite, "DELETE", "/api/v1/passkeys/"+id, passkeyTestOrigin, managerTestKey, nil, true)
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", del.Code, del.Body.String())
	}
	w = passkeyHTTP(t, s, adminSite, "GET", "/api/v1/passkeys", "", managerTestKey, nil, true)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("list after delete: %s", w.Body.String())
	}
	w = passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/login/begin", passkeyTestOrigin, "", map[string]any{}, true)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("login begin after delete status=%d", w.Code)
	}
}

// TestPasskeyRejectsCrossOriginAndUnauthorized 覆盖来源、方法、鉴权隔离与请求限制。
func TestPasskeyRejectsCrossOriginAndUnauthorized(t *testing.T) {
	s := openApp(t, managerConfig(t))
	cases := []struct {
		host, method, path, origin, bearer string
		body                               any
		secure                             bool
		want                               int
	}{
		{adminSite, "POST", "/api/v1/passkeys/login/begin", "https://evil.example", "", map[string]any{}, true, 403},
		{adminSite, "POST", "/api/v1/passkeys/login/begin", "", "", map[string]any{}, true, 403},
		{adminSite, "POST", "/api/v1/passkeys/login/begin", passkeyTestOrigin, "", map[string]any{}, false, 403},
		{adminSite, "POST", "/api/v1/passkeys/register/begin", "https://evil.example", "", map[string]any{"name": "a", "key": managerTestKey}, true, 403},
		{adminSite, "GET", "/api/v1/passkeys/register/begin", passkeyTestOrigin, "", nil, true, 405},
		{adminSite, "POST", "/api/v1/passkeys/login/begin", passkeyTestOrigin, "", map[string]any{"x": 1}, true, 400},
		{adminSite, "POST", "/api/v1/passkeys/login/begin", passkeyTestOrigin, "", "{", true, 400},
		{adminSite, "POST", "/api/v1/passkeys/login/begin?x=1", passkeyTestOrigin, "", map[string]any{}, true, 400},
		{adminSite, "POST", "/api/v1/passkeys", passkeyTestOrigin, managerTestKey, map[string]any{}, true, 405},
		{adminSite, "DELETE", "/api/v1/passkeys/unknown", passkeyTestOrigin, managerTestKey, nil, true, 404},
		{adminSite, "GET", "/api/v1/passkeys", "", altKey, nil, true, 403},
		{adminSite, "GET", "/api/v1/passkeys", "", "stp_fake", nil, true, 403},
		{adminSite, "POST", "/api/v1/passkeys/register/begin", passkeyTestOrigin, "", map[string]any{"name": "a", "key": "wrong"}, true, 401},
		{adminSite, "POST", "/api/v1/passkeys/register/begin", passkeyTestOrigin, "", map[string]any{"name": "bad\x00", "key": managerTestKey}, true, 400},
		{adminSite, "POST", "/api/v1/passkeys/register/finish", passkeyTestOrigin, "", map[string]any{"challengeId": "x", "credential": map[string]any{}}, true, 401},
		{adminSite, "POST", "/api/v1/passkeys/register/finish", passkeyTestOrigin, altKey, map[string]any{"challengeId": "x", "credential": map[string]any{}}, true, 403},
	}
	for _, tc := range cases {
		w := passkeyHTTP(t, s, tc.host, tc.method, tc.path, tc.origin, tc.bearer, tc.body, tc.secure)
		if w.Code != tc.want {
			t.Fatalf("%s %s got %d want %d body=%s", tc.method, tc.path, w.Code, tc.want, w.Body.String())
		}
	}
	if w, legacyCookie := sessionLogin(t, s, altKey, true); w.Code != http.StatusUnauthorized || legacyCookie != nil {
		t.Fatalf("legacy key login status=%d cookie=%v", w.Code, legacyCookie != nil)
	}
	legacyRole := &http.Cookie{Name: sessionCookieName, Value: signSessionToken(managerTestKey, sessionRoleSubstore, time.Now().Add(time.Hour).Unix())}
	req := httptest.NewRequest("GET", "/api/v1/passkeys", nil)
	req.Host = adminSite
	req.TLS = &tls.ConnectionState{}
	req.AddCookie(legacyRole)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("legacy role session status=%d", rec.Code)
	}
	req = httptest.NewRequest("GET", "/api/v1/passkeys", nil)
	req.Host = adminSite
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Authorization", "Bearer "+managerTestKey)
	req.Header.Set("X-Stepout-Space", "substore")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("main key substore header status=%d", rec.Code)
	}
}

// TestPasskeyChallengeReplayAndExpiry 覆盖一次性挑战防重放、类型不符与过期拒绝。
func TestPasskeyChallengeReplayAndExpiry(t *testing.T) {
	s := openApp(t, managerConfig(t))
	auth, _ := registerPasskey(t, s, adminSite, passkeyTestOrigin, true, "replay")
	begin := decodePasskeyBegin(t, passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/login/begin", passkeyTestOrigin, "", map[string]any{}, true))
	challenge, _ := begin.PublicKey["challenge"].(string)
	rpID, _ := begin.PublicKey["rpId"].(string)
	cred := auth.loginCredential(rpID, passkeyTestOrigin, challenge)
	body := map[string]any{"challengeId": begin.ChallengeID, "credential": cred, "remember": false}
	first := passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/login/finish", passkeyTestOrigin, "", body, true)
	if first.Code != http.StatusOK {
		t.Fatalf("first login status=%d body=%s", first.Code, first.Body.String())
	}
	replay := passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/login/finish", passkeyTestOrigin, "", body, true)
	if replay.Code != http.StatusBadRequest {
		t.Fatalf("replay status=%d", replay.Code)
	}
	begin = decodePasskeyBegin(t, passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/login/begin", passkeyTestOrigin, "", map[string]any{}, true))
	challenge, _ = begin.PublicKey["challenge"].(string)
	cred = auth.loginCredential(rpID, passkeyTestOrigin, challenge)
	s.passkeyChallenges.mu.Lock()
	item := s.passkeyChallenges.items[begin.ChallengeID]
	item.expires = time.Now().Add(-time.Second)
	s.passkeyChallenges.items[begin.ChallengeID] = item
	s.passkeyChallenges.mu.Unlock()
	expired := passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/login/finish", passkeyTestOrigin, "",
		map[string]any{"challengeId": begin.ChallengeID, "credential": cred, "remember": false}, true)
	if expired.Code != http.StatusBadRequest {
		t.Fatalf("expired status=%d", expired.Code)
	}
	regBegin := decodePasskeyBegin(t, passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/register/begin", passkeyTestOrigin, "",
		map[string]any{"name": "second", "key": managerTestKey}, true))
	mismatch := passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/login/finish", passkeyTestOrigin, "",
		map[string]any{"challengeId": regBegin.ChallengeID, "credential": cred, "remember": false}, true)
	if mismatch.Code != http.StatusBadRequest {
		t.Fatalf("kind mismatch status=%d", mismatch.Code)
	}
}

// TestPasskeyKeyRotationInvalidates 验证主密钥轮换后旧凭据立即失效。
func TestPasskeyKeyRotationInvalidates(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	registerPasskey(t, s, adminSite, passkeyTestOrigin, true, "rotate")
	s.Shutdown(context.Background())
	cfg.ManagerBackendKey = "rotated-key-0123456789abcdefghijklmnopqrstuvwxyz"
	s = openApp(t, cfg)
	w := passkeyHTTP(t, s, adminSite, "GET", "/api/v1/passkeys", "", cfg.ManagerBackendKey, nil, true)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("rotated list status=%d body=%s", w.Code, w.Body.String())
	}
	w = passkeyHTTP(t, s, adminSite, "POST", "/api/v1/passkeys/login/begin", passkeyTestOrigin, "", map[string]any{}, true)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("rotated login begin status=%d", w.Code)
	}
	w = passkeyHTTP(t, s, adminSite, "GET", "/api/v1/passkeys", "", managerTestKey, nil, true)
	if w.Code != http.StatusForbidden {
		t.Fatalf("old key status=%d", w.Code)
	}
}

// TestPasskeyLoopbackAllowsHTTP 验证仅 localhost 可使用 HTTP 完成完整流程。
func TestPasskeyLoopbackAllowsHTTP(t *testing.T) {
	cfg := managerConfig(t)
	cfg.StudioHost = "localhost"
	cfg.SubStoreKey = ""
	cfg.SubStoreHost = ""
	s := New(cfg)
	if s.startupErr != nil {
		t.Fatal(s.startupErr)
	}
	defer s.Shutdown(context.Background())
	auth, _ := registerPasskey(t, s, "localhost", "http://localhost", false, "本地")
	w, cookie := loginPasskey(t, s, "localhost", "http://localhost", false, auth, false)
	if w.Code != http.StatusOK || cookie == nil {
		t.Fatalf("loopback login status=%d body=%s", w.Code, w.Body.String())
	}
}

// TestPasskeyStoreLimitAndConcurrency 覆盖凭据数量上限、并发写入与落盘恢复。
func TestPasskeyStoreLimitAndConcurrency(t *testing.T) {
	cfg := managerConfig(t)
	st := newPasskeyStore(cfg)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cred := webauthn.Credential{ID: []byte(fmt.Sprintf("concurrent-cred-%d", i))}
			if _, err := st.add(fmt.Sprintf("name-%d", i), cred, time.Now()); err != nil {
				t.Errorf("add %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	reloaded := newPasskeyStore(cfg)
	records, err := reloaded.snapshot()
	if err != nil || len(records) != 8 {
		t.Fatalf("reload count=%d err=%v", len(records), err)
	}
	if _, err := st.add("dup", webauthn.Credential{ID: []byte("concurrent-cred-0")}, time.Now()); !errors.Is(err, errPasskeyDuplicate) {
		t.Fatalf("duplicate err=%v", err)
	}
	for i := 8; i < passkeyMaxCredentials; i++ {
		cred := webauthn.Credential{ID: []byte(fmt.Sprintf("cred-%d", i))}
		if _, err := st.add(fmt.Sprintf("fill-%d", i), cred, time.Now()); err != nil {
			t.Fatalf("fill %d: %v", i, err)
		}
	}
	if _, err := st.add("over", webauthn.Credential{ID: []byte("over")}, time.Now()); !errors.Is(err, errPasskeyStoreFull) {
		t.Fatalf("full err=%v", err)
	}
	if _, err := st.delete("missing"); err != nil {
		t.Fatalf("delete missing err=%v", err)
	}
}
