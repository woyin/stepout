package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type deviceSessionView struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Current   bool      `json:"current"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Device    string    `json:"device"`
}

func deviceSessions(t *testing.T, s *Server, cookie *http.Cookie, bearer string) (*httptest.ResponseRecorder, []deviceSessionView) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/sessions", nil)
	req.Host = adminSite
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	var out struct {
		Sessions []deviceSessionView `json:"sessions"`
	}
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode sessions: %v body=%s", err, w.Body.String())
		}
	}
	return w, out.Sessions
}

func deviceDelete(t *testing.T, s *Server, id string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/auth/sessions/"+id, nil)
	req.Host = adminSite
	req.Header.Set("X-Forwarded-Proto", "https")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func deviceLogout(t *testing.T, s *Server, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Host = adminSite
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func TestDeviceSessionsListRevokeIsolation(t *testing.T) {
	s := openApp(t, managerConfig(t))
	_, c1 := sessionLogin(t, s, managerTestKey, true)
	_, c2 := sessionLogin(t, s, managerTestKey, true)
	if c1 == nil || c2 == nil || c1.Value == c2.Value {
		t.Fatalf("expected independent session cookies")
	}
	w, list := deviceSessions(t, s, c1, "")
	if w.Code != http.StatusOK || len(list) != 2 {
		t.Fatalf("list status=%d sessions=%d body=%s", w.Code, len(list), w.Body.String())
	}
	var currentID, otherID string
	for _, item := range list {
		if item.ID == "" || item.Role != "main" || item.CreatedAt.IsZero() || item.ExpiresAt.IsZero() || item.Device == "" {
			t.Fatalf("bad session metadata: %+v", item)
		}
		if item.Current {
			if currentID != "" {
				t.Fatalf("multiple current markers: %+v", list)
			}
			currentID = item.ID
		} else {
			otherID = item.ID
		}
	}
	if currentID == "" || otherID == "" || currentID == otherID {
		t.Fatalf("current/other not distinct: %+v", list)
	}

	if w, legacyCookie := sessionLogin(t, s, altKey, true); w.Code != http.StatusUnauthorized || legacyCookie != nil {
		t.Fatalf("legacy key login status=%d cookie=%v", w.Code, legacyCookie != nil)
	}
	legacyRole := &http.Cookie{Name: sessionCookieName, Value: signSessionToken(managerTestKey, sessionRoleSubstore, time.Now().Add(time.Hour).Unix())}
	if got, legacyList := deviceSessions(t, s, legacyRole, ""); got.Code != http.StatusUnauthorized || len(legacyList) != 0 {
		t.Fatalf("legacy role session list status=%d list=%+v", got.Code, legacyList)
	}
	if got := deviceDelete(t, s, currentID, legacyRole, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("legacy role deleting main session status=%d", got.Code)
	}
	if got := deviceDelete(t, s, otherID, c1, "https://evil.example"); got.Code != http.StatusForbidden {
		t.Fatalf("cross-origin delete status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c2); got.Code != http.StatusOK {
		t.Fatalf("session revoked by cross-origin request: %d", got.Code)
	}
	if got := deviceDelete(t, s, otherID, c1, ""); got.Code != http.StatusNoContent {
		t.Fatalf("same-origin delete status=%d body=%s", got.Code, got.Body.String())
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c2); got.Code != http.StatusUnauthorized {
		t.Fatalf("deleted session still valid: %d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c1); got.Code != http.StatusOK {
		t.Fatalf("current session unexpectedly invalid: %d", got.Code)
	}
	if got, _ := deviceSessions(t, s, nil, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list status=%d", got.Code)
	}
	if got := deviceDelete(t, s, currentID, nil, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated delete status=%d", got.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/sessions", nil)
	req.Host = adminSite
	req.Header.Set("Authorization", "Bearer bad")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad bearer sessions status=%d", rec.Code)
	}
	if got, bearerList := deviceSessions(t, s, nil, altKey); got.Code == http.StatusOK || len(bearerList) != 0 {
		t.Fatalf("legacy bearer session list status=%d list=%+v", got.Code, bearerList)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/sessions", nil)
	req.Host = adminSite
	req.AddCookie(c1)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST sessions status=%d", rec.Code)
	}
}

func TestDeviceSessionsLogoutReplayRestartAndLegacy(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	_, c1 := sessionLogin(t, s, managerTestKey, true)
	if got := deviceLogout(t, s, c1, "https://evil.example"); got.Code != http.StatusForbidden {
		t.Fatalf("cross-origin logout status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c1); got.Code != http.StatusOK {
		t.Fatalf("cross-origin logout revoked session: %d", got.Code)
	}
	if got := deviceLogout(t, s, c1, ""); got.Code != http.StatusNoContent {
		t.Fatalf("logout status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c1); got.Code != http.StatusUnauthorized {
		t.Fatalf("copied cookie replay after logout status=%d", got.Code)
	}

	_, c2 := sessionLogin(t, s, managerTestKey, true)
	raw, err := os.ReadFile(filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json"))
	if err != nil {
		t.Fatalf("read session store: %v", err)
	}
	if strings.Contains(string(raw), c2.Value) || strings.Contains(string(raw), managerTestKey) {
		t.Fatalf("session store leaked plaintext credential")
	}
	if info, err := os.Stat(filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("session store mode err=%v info=%v", err, info)
	}
	s.Shutdown(context.Background())

	cfg2 := managerConfig(t)
	cfg2.ManagerDataDir = cfg.ManagerDataDir
	cfg2.CacheDir = cfg.CacheDir
	cfg2.ManagerBackendKey = cfg.ManagerBackendKey
	s2 := openApp(t, cfg2)
	if got := sessionGet(t, s2, "/api/v1/subscriptions", "", c2); got.Code != http.StatusOK {
		t.Fatalf("session after restart status=%d", got.Code)
	}
	if got := deviceLogout(t, s2, c2, ""); got.Code != http.StatusNoContent {
		t.Fatalf("logout after restart status=%d", got.Code)
	}
	s2.Shutdown(context.Background())

	cfg3 := managerConfig(t)
	cfg3.ManagerDataDir = cfg.ManagerDataDir
	cfg3.CacheDir = cfg.CacheDir
	cfg3.ManagerBackendKey = cfg.ManagerBackendKey
	s3 := openApp(t, cfg3)
	if got := sessionGet(t, s3, "/api/v1/subscriptions", "", c2); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoked cookie replay after restart status=%d", got.Code)
	}

	legacy := &http.Cookie{Name: sessionCookieName, Value: signSessionToken(managerTestKey, sessionRoleMain, time.Now().Add(time.Hour).Unix())}
	if got := sessionGet(t, s3, "/api/v1/subscriptions", "", legacy); got.Code != http.StatusOK {
		t.Fatalf("legacy cookie migration status=%d body=%s", got.Code, got.Body.String())
	}
	w, legacyList := deviceSessions(t, s3, legacy, "")
	if w.Code != http.StatusOK || len(legacyList) != 1 || !legacyList[0].Current || legacyList[0].ID == "" {
		t.Fatalf("legacy session not listed: status=%d list=%+v", w.Code, legacyList)
	}
	if got := deviceLogout(t, s3, legacy, ""); got.Code != http.StatusNoContent {
		t.Fatalf("legacy logout status=%d", got.Code)
	}
	if got := sessionGet(t, s3, "/api/v1/subscriptions", "", legacy); got.Code != http.StatusUnauthorized {
		t.Fatalf("legacy cookie replay after logout status=%d", got.Code)
	}
}

// TestDeviceSessionRequiresExistingRecord 验证新会话必须存在且不会被重建。
func TestDeviceSessionRequiresExistingRecord(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	_, cookie := sessionLogin(t, s, managerTestKey, true)
	if cookie == nil {
		t.Fatal("login missing cookie")
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 2 {
		t.Fatalf("unexpected token format: %q", cookie.Value)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(sig) != sessionIDBytes+sha256.Size {
		t.Fatalf("new token signature weakened len=%d err=%v", len(sig), err)
	}
	role, payload, sig2, ok := parseSessionToken(cookie.Value, time.Now())
	if !ok || role != sessionRoleMain {
		t.Fatalf("parse token failed role=%q ok=%v", role, ok)
	}
	rawID, valid := verifyDeviceSignature(managerTestKey, payload, sig2)
	if !valid {
		t.Fatal("device signature verify failed")
	}
	key := sessionRecordID(rawID)
	s.sessions.mu.Lock()
	delete(s.sessions.records, key)
	s.sessions.mu.Unlock()
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", cookie); got.Code != http.StatusUnauthorized {
		t.Fatalf("missing session record accepted status=%d", got.Code)
	}
	s.sessions.mu.Lock()
	_, recreated := s.sessions.records[key]
	s.sessions.mu.Unlock()
	if recreated {
		t.Fatal("missing new session record was recreated")
	}
	s.Shutdown(context.Background())

	path := filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json")
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove session store: %v", err)
	}
	cfg2 := managerConfig(t)
	cfg2.ManagerDataDir = cfg.ManagerDataDir
	cfg2.CacheDir = cfg.CacheDir
	cfg2.ManagerBackendKey = cfg.ManagerBackendKey
	s2 := openApp(t, cfg2)
	if got := sessionGet(t, s2, "/api/v1/subscriptions", "", cookie); got.Code != http.StatusUnauthorized {
		t.Fatalf("cookie after missing store status=%d", got.Code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("missing store was recreated err=%v", err)
	}
}

// TestDeviceSessionRevokeWriteFailureRollback 验证撤销写盘失败回滚并返回 503。
func TestDeviceSessionRevokeWriteFailureRollback(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	_, c1 := sessionLogin(t, s, managerTestKey, true)
	_, c2 := sessionLogin(t, s, managerTestKey, true)
	_, c3 := sessionLogin(t, s, managerTestKey, true)
	if c1 == nil || c2 == nil || c3 == nil {
		t.Fatal("login missing cookie")
	}
	w, list3 := deviceSessions(t, s, c3, "")
	if w.Code != http.StatusOK || len(list3) != 3 {
		t.Fatalf("list before failure status=%d len=%d", w.Code, len(list3))
	}
	var id3 string
	for _, item := range list3 {
		if item.Current {
			id3 = item.ID
		}
	}
	if id3 == "" {
		t.Fatal("missing c3 session id")
	}
	path := filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read session store: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove session store: %v", err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatalf("make failure directory: %v", err)
	}
	if got := deviceLogout(t, s, c1, ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("logout write failure status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c1); got.Code != http.StatusOK {
		t.Fatalf("logout failure did not rollback status=%d", got.Code)
	}
	if got := deviceDelete(t, s, id3, c2, ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("remote revoke write failure status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c3); got.Code != http.StatusOK {
		t.Fatalf("remote revoke failure did not rollback status=%d", got.Code)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatalf("failed save overwrote target err=%v info=%v", err, info)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove failure directory: %v", err)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatalf("restore session store: %v", err)
	}
	if got := deviceLogout(t, s, c1, ""); got.Code != http.StatusNoContent {
		t.Fatalf("logout retry status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c1); got.Code != http.StatusUnauthorized {
		t.Fatalf("logout retry session still valid status=%d", got.Code)
	}
	if got := deviceDelete(t, s, id3, c2, ""); got.Code != http.StatusNoContent {
		t.Fatalf("remote revoke retry status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c3); got.Code != http.StatusUnauthorized {
		t.Fatalf("remote revoke retry session still valid status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", c2); got.Code != http.StatusOK {
		t.Fatalf("unrelated session broken status=%d", got.Code)
	}
}

// TestDeviceSessionCorruptStoreNotOverwritten 验证损坏存储不被覆盖且保留 Bearer。
func TestDeviceSessionCorruptStoreNotOverwritten(t *testing.T) {
	cfg := managerConfig(t)
	if err := os.MkdirAll(cfg.ManagerDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json")
	corrupt := []byte("{not-json")
	if err := os.WriteFile(path, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	cfg2 := managerConfig(t)
	cfg2.ManagerDataDir = cfg.ManagerDataDir
	cfg2.CacheDir = cfg.CacheDir
	cfg2.ManagerBackendKey = cfg.ManagerBackendKey
	s := openApp(t, cfg2)
	if w, _ := sessionLogin(t, s, managerTestKey, true); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("login with corrupt store status=%d", w.Code)
	}
	legacy := &http.Cookie{Name: sessionCookieName, Value: signSessionToken(managerTestKey, sessionRoleMain, time.Now().Add(time.Hour).Unix())}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", legacy); got.Code != http.StatusUnauthorized {
		t.Fatalf("legacy cookie accepted on corrupt store status=%d", got.Code)
	}
	if got := deviceLogout(t, s, legacy, ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("logout on corrupt store status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", managerTestKey, nil); got.Code != http.StatusOK {
		t.Fatalf("bearer broken on corrupt store status=%d", got.Code)
	}
	if got, _ := deviceSessions(t, s, nil, managerTestKey); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("sessions list on corrupt store status=%d", got.Code)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(corrupt) {
		t.Fatalf("corrupt store overwritten err=%v after=%q", err, after)
	}
}

// TestDeviceSessionCapacityAndLegacyTombstoneRetention 验证容量边界与旧撤销记录保留。
func TestDeviceSessionCapacityAndLegacyTombstoneRetention(t *testing.T) {
	cfg := managerConfig(t)
	st := newSessionStore(cfg)
	now := time.Now()
	exp := now.Add(time.Hour).Unix()
	st.mu.Lock()
	for i := 0; i < sessionMaxEntries; i++ {
		key := fmt.Sprintf("rec-%03d", i)
		st.records[key] = sessionRecord{
			ID: key, Role: sessionRoleMain, CreatedAt: now.Unix() + int64(i), ExpiresAt: exp,
		}
	}
	err := st.saveLocked()
	st.mu.Unlock()
	if err != nil {
		t.Fatalf("seed store: %v", err)
	}
	if _, err := st.create(sessionRoleMain, exp, "ua", now); !errors.Is(err, errSessionStoreFull) {
		t.Fatalf("full create err=%v", err)
	}
	legacyKey := sessionLegacyID("legacy-token-1")
	if err := st.revoke(legacyKey, sessionRoleMain, exp, now, "ua", true); err != nil {
		t.Fatalf("legacy revoke at capacity: %v", err)
	}
	st2 := newSessionStore(cfg)
	st2.mu.Lock()
	rec, ok := st2.records[legacyKey]
	count := len(st2.records)
	_, oldestExists := st2.records["rec-000"]
	st2.mu.Unlock()
	if !ok || !rec.Revoked || !rec.Legacy || count != sessionMaxEntries || oldestExists {
		t.Fatalf("tombstone retention failed ok=%v rec=%+v count=%d oldest=%v", ok, rec, count, oldestExists)
	}
	legacyKey2 := sessionLegacyID("legacy-token-2")
	if err := st2.revoke(legacyKey2, sessionRoleMain, exp, now, "ua", true); err != nil {
		t.Fatalf("second legacy revoke: %v", err)
	}
	st2.mu.Lock()
	_, firstStill := st2.records[legacyKey]
	_, secondStill := st2.records[legacyKey2]
	st2.pruneLocked(time.Unix(exp, 0))
	_, firstExpired := st2.records[legacyKey]
	st2.mu.Unlock()
	if !firstStill || !secondStill {
		t.Fatalf("revoked legacy tombstone evicted first=%v second=%v", firstStill, secondStill)
	}
	if firstExpired {
		t.Fatal("expired tombstone was not pruned")
	}
}

// TestDeviceSessionLegacyRemoteRevokeKeepsTombstone 验证旧会话远程撤销后不可重放迁移。
func TestDeviceSessionLegacyRemoteRevokeKeepsTombstone(t *testing.T) {
	s := openApp(t, managerConfig(t))
	legacy := &http.Cookie{Name: sessionCookieName, Value: signSessionToken(managerTestKey, sessionRoleMain, time.Now().Add(time.Hour).Unix())}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", legacy); got.Code != http.StatusOK {
		t.Fatalf("legacy migration status=%d", got.Code)
	}
	w, list := deviceSessions(t, s, legacy, "")
	if w.Code != http.StatusOK || len(list) != 1 || !list[0].Current {
		t.Fatalf("legacy list status=%d list=%+v", w.Code, list)
	}
	if got := deviceDelete(t, s, list[0].ID, legacy, ""); got.Code != http.StatusNoContent {
		t.Fatalf("legacy remote revoke status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", legacy); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoked legacy remigrated status=%d", got.Code)
	}
}

func TestDeviceSessionsConcurrentAccess(t *testing.T) {
	s := openApp(t, managerConfig(t))
	const n = 6
	cookies := make([]*http.Cookie, n)
	var wg sync.WaitGroup
	errs := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			w, cookie := sessionLogin(t, s, managerTestKey, true)
			if w.Code != http.StatusOK || cookie == nil {
				errs <- "login failed"
				return
			}
			cookies[idx] = cookie
		}(i)
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
	seen := make(map[string]bool)
	var mu sync.Mutex
	listErrs := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(cookie *http.Cookie) {
			defer wg.Done()
			w, list := deviceSessions(t, s, cookie, "")
			if w.Code != http.StatusOK || len(list) != n {
				listErrs <- "concurrent list mismatch"
				return
			}
			cur := 0
			for _, item := range list {
				if item.Current {
					cur++
					mu.Lock()
					seen[item.ID] = true
					mu.Unlock()
				}
			}
			if cur != 1 {
				listErrs <- "concurrent current marker mismatch"
			}
		}(cookies[i])
	}
	wg.Wait()
	close(listErrs)
	for msg := range listErrs {
		t.Fatal(msg)
	}
	if len(seen) != n {
		t.Fatalf("expected %d distinct current sessions, got %d", n, len(seen))
	}
}

// TestSessionTokenStrictParsing 验证令牌解析拒绝填充、非法签名长度与非法角色。
func TestSessionTokenStrictParsing(t *testing.T) {
	now := time.Now()
	exp := now.Add(time.Hour).Unix()
	rawID := make([]byte, sessionIDBytes)
	valid := signDeviceSessionToken(managerTestKey, sessionRoleMain, rawID, exp)
	role, payload, sig, ok := parseSessionToken(valid, now)
	if !ok || role != sessionRoleMain || len(sig) != sessionIDBytes+sessionMACBytes {
		t.Fatalf("valid device token rejected role=%q len=%d ok=%v", role, len(sig), ok)
	}
	parts := strings.Split(valid, ".")
	cases := []struct {
		name  string
		token string
	}{
		{"padded payload", parts[0] + "=." + parts[1]},
		{"padded signature", parts[0] + "." + parts[1] + "="},
		{"short signature", parts[0] + "." + base64.RawURLEncoding.EncodeToString(make([]byte, 10))},
		{"missing signature", parts[0] + "."},
		{"invalid role", base64.RawURLEncoding.EncodeToString([]byte("admin|"+strconv.FormatInt(exp, 10))) + "." + parts[1]},
	}
	for _, tc := range cases {
		if _, _, _, ok := parseSessionToken(tc.token, now); ok {
			t.Fatalf("%s accepted", tc.name)
		}
	}
	if _, _, _, ok := parseSessionToken(valid, time.Unix(exp, 0)); ok {
		t.Fatalf("token accepted at expiry")
	}
	if role, gotPayload, gotSig, ok := parseSessionToken(valid, now); !ok || role != sessionRoleMain || gotPayload != payload || len(gotSig) != len(sig) {
		t.Fatalf("parse token unstable")
	}
}

// TestDeviceSessionRecordRoleAndExpiryMismatch 验证会话记录角色或过期时间不匹配时拒绝。
func TestDeviceSessionRecordRoleAndExpiryMismatch(t *testing.T) {
	s := openApp(t, managerConfig(t))
	_, cookie := sessionLogin(t, s, managerTestKey, true)
	role, payload, sig, ok := parseSessionToken(cookie.Value, time.Now())
	if !ok || role != sessionRoleMain {
		t.Fatalf("parse token failed")
	}
	rawID, valid := verifyDeviceSignature(managerTestKey, payload, sig)
	if !valid {
		t.Fatal("verify signature failed")
	}
	key := sessionRecordID(rawID)
	s.sessions.mu.Lock()
	rec := s.sessions.records[key]
	rec.Role = sessionRoleSubstore
	s.sessions.records[key] = rec
	s.sessions.mu.Unlock()
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", cookie); got.Code != http.StatusUnauthorized {
		t.Fatalf("role mismatch accepted status=%d", got.Code)
	}
	s.sessions.mu.Lock()
	rec = s.sessions.records[key]
	rec.Role = sessionRoleMain
	rec.ExpiresAt++
	s.sessions.records[key] = rec
	s.sessions.mu.Unlock()
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", cookie); got.Code != http.StatusUnauthorized {
		t.Fatalf("expiry mismatch accepted status=%d", got.Code)
	}
}

// TestDeviceSessionCreateWriteFailureRollback 验证登录写盘失败回滚记录并返回 503。
func TestDeviceSessionCreateWriteFailureRollback(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	path := filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatalf("make failure directory: %v", err)
	}
	if w, cookie := sessionLogin(t, s, managerTestKey, true); w.Code != http.StatusServiceUnavailable || cookie != nil {
		t.Fatalf("login write failure status=%d cookie=%v", w.Code, cookie)
	}
	s.sessions.mu.Lock()
	count := len(s.sessions.records)
	s.sessions.mu.Unlock()
	if count != 0 {
		t.Fatalf("failed create left %d records", count)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove failure directory: %v", err)
	}
	w, cookie := sessionLogin(t, s, managerTestKey, true)
	if w.Code != http.StatusOK || cookie == nil {
		t.Fatalf("login retry status=%d cookie=%v", w.Code, cookie)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", cookie); got.Code != http.StatusOK {
		t.Fatalf("session after retry status=%d", got.Code)
	}
}

// TestDeviceSessionLegacyRevokeWriteFailureRollback 验证旧会话撤销写盘失败回滚墓碑并返回 503。
func TestDeviceSessionLegacyRevokeWriteFailureRollback(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	legacy := &http.Cookie{Name: sessionCookieName, Value: signSessionToken(managerTestKey, sessionRoleMain, time.Now().Add(time.Hour).Unix())}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", legacy); got.Code != http.StatusOK {
		t.Fatalf("legacy migration status=%d", got.Code)
	}
	path := filepath.Join(cfg.ManagerDataDir, "stepout-sessions.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read session store: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove session store: %v", err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatalf("make failure directory: %v", err)
	}
	if got := deviceLogout(t, s, legacy, ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("legacy logout write failure status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", legacy); got.Code != http.StatusOK {
		t.Fatalf("legacy logout failure did not rollback status=%d", got.Code)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove failure directory: %v", err)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatalf("restore session store: %v", err)
	}
	if got := deviceLogout(t, s, legacy, ""); got.Code != http.StatusNoContent {
		t.Fatalf("legacy logout retry status=%d", got.Code)
	}
	if got := sessionGet(t, s, "/api/v1/subscriptions", "", legacy); got.Code != http.StatusUnauthorized {
		t.Fatalf("legacy logout retry replay status=%d", got.Code)
	}
}

// TestSessionRouteEdgeCases 验证会话路由空标识、嵌套路径、方法与来源限制。
func TestSessionRouteEdgeCases(t *testing.T) {
	s := openApp(t, managerConfig(t))
	_, cookie := sessionLogin(t, s, managerTestKey, true)
	cases := []struct {
		method string
		path   string
		origin string
		want   int
	}{
		{http.MethodGet, "/api/v1/auth/sessions/", "", http.StatusNotFound},
		{http.MethodGet, "/api/v1/auth/sessions/a/b", "", http.StatusNotFound},
		{http.MethodGet, "/api/v1/auth/sessions/missing", "", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/v1/auth/sessions/missing", "https://evil.example", http.StatusForbidden},
		{http.MethodDelete, "/api/v1/auth/sessions/missing", "", http.StatusNotFound},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Host = adminSite
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s %s status=%d want=%d", tc.method, tc.path, w.Code, tc.want)
		}
	}
}
