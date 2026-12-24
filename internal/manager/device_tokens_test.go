package manager

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/script-hub-org/script-hub/internal/cache"
)

// deviceTestHandler 在指定根目录创建管理器，便于验证重启后的持久化状态。
func deviceTestHandler(t *testing.T, root, key string) *Handler {
	t.Helper()
	c, err := cache.New(filepath.Join(root, "cache"), 60, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{
		BackendKey:  key,
		DataDir:     filepath.Join(root, "manager"),
		CacheDir:    filepath.Join(root, "cache"),
		Cache:       c,
		Timeout:     3 * time.Second,
		Concurrency: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// deviceCreate 通过原生管理接口创建本地文件资源。
func deviceCreate(t *testing.T, h *Handler, key, name, body string) {
	t.Helper()
	r := request(t, h, http.MethodPost, "/manage/"+key+"/api/files", Spec{Name: name, Source: "local", Content: body})
	if r.Code != http.StatusCreated {
		t.Fatalf("create file %s: %d %s", name, r.Code, r.Body.String())
	}
}

// deviceStudioJSON 直接调用工作台 API 并返回原始响应。
func deviceStudioJSON(t *testing.T, h *Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	text := ""
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		text = string(raw)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(text))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.Studio(rec, req)
	return rec
}

// deviceIssueToken 通过 /api/v1/token 签发令牌并返回 token 与 id。
func deviceIssueToken(t *testing.T, h *Handler, payload map[string]any) (string, string) {
	t.Helper()
	r := deviceStudioJSON(t, h, http.MethodPost, "/api/v1/token", payload)
	if r.Code != http.StatusOK {
		t.Fatalf("issue token: %d %s", r.Code, r.Body.String())
	}
	var env struct {
		Status string
		Data   struct {
			Token string `json:"token"`
			ID    string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode issue envelope: %v body=%s", err, r.Body.String())
	}
	if env.Status != "success" || env.Data.Token == "" || env.Data.ID == "" {
		t.Fatalf("invalid issue envelope: %s", r.Body.String())
	}
	return env.Data.Token, env.Data.ID
}

// deviceListTokens 读取 /api/v1/tokens 列表并校验包装格式。
func deviceListTokens(t *testing.T, h *Handler) []map[string]any {
	t.Helper()
	r := deviceStudioJSON(t, h, http.MethodGet, "/api/v1/tokens", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("list tokens: %d %s", r.Code, r.Body.String())
	}
	var env struct {
		Status string
		Data   []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode list envelope: %v body=%s", err, r.Body.String())
	}
	if env.Status != "success" {
		t.Fatalf("list status not success: %s", r.Body.String())
	}
	return env.Data
}

// deviceShare 使用命名分享路径访问文件。
func deviceShare(t *testing.T, h *Handler, name, token string) *httptest.ResponseRecorder {
	t.Helper()
	return request(t, h, http.MethodGet, "/share/file/"+name+"?token="+token, nil)
}

// TestDeviceTokenIssueDownloadRestartListAndRevoke 验证真实签发、下载计数、重启、列表脱敏与按 ID 撤销。
func TestDeviceTokenIssueDownloadRestartListAndRevoke(t *testing.T) {
	root := t.TempDir()
	h := deviceTestHandler(t, root, testKey)
	deviceCreate(t, h, testKey, "device-file", "device-body")
	before := time.Now().Unix()
	token, id := deviceIssueToken(t, h, map[string]any{
		"type": "file", "name": "device-file", "count": 2, "deviceName": "phone-1",
	})
	if token == id {
		t.Fatal("token and id must be independent")
	}
	list := deviceListTokens(t, h)
	if len(list) != 1 {
		t.Fatalf("unexpected list: %+v", list)
	}
	item := list[0]
	for _, key := range []string{"kind", "name", "id", "deviceName", "lastUsedAt", "used", "count", "expires"} {
		if _, ok := item[key]; !ok {
			t.Fatalf("list missing field %s: %+v", key, item)
		}
	}
	if item["kind"] != "file" || item["name"] != "device-file" || item["id"] != id || item["deviceName"] != "phone-1" {
		t.Fatalf("unexpected list identity: %+v", item)
	}
	if item["used"].(float64) != 0 || item["count"].(float64) != 2 || item["lastUsedAt"].(float64) != 0 || item["expires"].(float64) != 0 {
		t.Fatalf("unexpected counters: %+v", item)
	}
	rawList := deviceStudioJSON(t, h, http.MethodGet, "/api/v1/tokens", nil).Body.String()
	if strings.Contains(rawList, token) {
		t.Fatalf("list leaked plaintext token: %s", rawList)
	}
	if r := deviceShare(t, h, "device-file", token); r.Code != http.StatusOK || r.Body.String() != "device-body" {
		t.Fatalf("first download failed: %d %s", r.Code, r.Body.String())
	}
	reloaded := deviceTestHandler(t, root, testKey)
	if r := deviceShare(t, reloaded, "device-file", token); r.Code != http.StatusOK || r.Body.String() != "device-body" {
		t.Fatalf("download after restart failed: %d %s", r.Code, r.Body.String())
	}
	if r := deviceShare(t, reloaded, "device-file", token); r.Code != http.StatusNotFound {
		t.Fatalf("exhausted token should fail after restart: %d", r.Code)
	}
	after := time.Now().Unix()
	list = deviceListTokens(t, reloaded)
	if len(list) != 1 {
		t.Fatalf("list after restart unexpected: %+v", list)
	}
	item = list[0]
	if item["id"] != id || item["deviceName"] != "phone-1" || item["used"].(float64) != 2 {
		t.Fatalf("persisted fields mismatch: %+v", item)
	}
	if usedAt := int64(item["lastUsedAt"].(float64)); usedAt < before || usedAt > after {
		t.Fatalf("lastUsedAt out of range: %d", usedAt)
	}
	if r := deviceStudioJSON(t, reloaded, http.MethodDelete, "/api/v1/tokens/"+id, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"status":"success"`) {
		t.Fatalf("revoke by id failed: %d %s", r.Code, r.Body.String())
	}
	if list = deviceListTokens(t, reloaded); len(list) != 0 {
		t.Fatalf("revoked token still listed: %+v", list)
	}
	if r := deviceStudioJSON(t, reloaded, http.MethodDelete, "/api/v1/tokens/missing-id", nil); r.Code != http.StatusBadRequest {
		t.Fatalf("revoke missing id should fail: %d", r.Code)
	}
}

// TestDeviceTokenLegacyPlaintextRevoke 验证旧按明文撤销入口仍保持原包装和语义。
func TestDeviceTokenLegacyPlaintextRevoke(t *testing.T) {
	h := deviceTestHandler(t, t.TempDir(), testKey)
	deviceCreate(t, h, testKey, "legacy-file", "legacy-body")
	const legacy = "legacy-plaintext-revoke-token"
	token, _ := deviceIssueToken(t, h, map[string]any{
		"type": "file", "name": "legacy-file", "count": 0, "token": legacy, "deviceName": "old-client",
	})
	if token != legacy {
		t.Fatalf("explicit token changed: %q", token)
	}
	if r := deviceShare(t, h, "legacy-file", legacy); r.Code != http.StatusOK {
		t.Fatalf("legacy token download failed: %d", r.Code)
	}
	if r := deviceStudioJSON(t, h, http.MethodDelete, "/api/v1/token/"+legacy, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"status":"success"`) {
		t.Fatalf("legacy plaintext revoke failed: %d %s", r.Code, r.Body.String())
	}
	if r := deviceShare(t, h, "legacy-file", legacy); r.Code != http.StatusNotFound {
		t.Fatalf("revoked legacy token still valid: %d", r.Code)
	}
	if r := deviceStudioJSON(t, h, http.MethodDelete, "/api/v1/token/"+legacy, nil); r.Code != http.StatusBadRequest {
		t.Fatalf("revoke missing plaintext token should fail: %d", r.Code)
	}
}

// TestDeviceTokenCrossSpaceIsolation 验证主站与子站令牌互不通用、列表隔离且不能跨空间撤销。
func TestDeviceTokenCrossSpaceIsolation(t *testing.T) {
	root := t.TempDir()
	main := deviceTestHandler(t, filepath.Join(root, "main"), testKey)
	subKey := "substore-1234567890abcdefghijklmnopqrstuv"
	sub := deviceTestHandler(t, filepath.Join(root, "sub"), subKey)
	deviceCreate(t, main, testKey, "shared-name", "main-body")
	deviceCreate(t, sub, subKey, "shared-name", "sub-body")
	mainToken, mainID := deviceIssueToken(t, main, map[string]any{
		"type": "file", "name": "shared-name", "count": 0, "deviceName": "main-device",
	})
	subToken, _ := deviceIssueToken(t, sub, map[string]any{
		"type": "file", "name": "shared-name", "count": 0, "deviceName": "sub-device",
	})
	if r := deviceShare(t, sub, "shared-name", mainToken); r.Code != http.StatusNotFound {
		t.Fatalf("main token accepted in substore space: %d %s", r.Code, r.Body.String())
	}
	if r := deviceShare(t, main, "shared-name", subToken); r.Code != http.StatusNotFound {
		t.Fatalf("substore token accepted in main space: %d", r.Code)
	}
	if list := deviceListTokens(t, sub); len(list) != 1 || list[0]["id"] == mainID || list[0]["deviceName"] != "sub-device" {
		t.Fatalf("substore list crossed space: %+v", list)
	}
	if r := deviceStudioJSON(t, sub, http.MethodDelete, "/api/v1/tokens/"+mainID, nil); r.Code != http.StatusBadRequest {
		t.Fatalf("cross-space revoke should fail: %d", r.Code)
	}
	if r := deviceShare(t, main, "shared-name", mainToken); r.Code != http.StatusOK || r.Body.String() != "main-body" {
		t.Fatalf("main token damaged by cross-space revoke: %d %s", r.Code, r.Body.String())
	}
}

// TestDeviceTokenLegacyRecordMigrationStableID 验证旧记录升级后补发 ID 且重启保持稳定。
func TestDeviceTokenLegacyRecordMigrationStableID(t *testing.T) {
	root := t.TempDir()
	permDir := filepath.Join(root, "manager", "permissions")
	if err := os.MkdirAll(permDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const legacyToken = "legacy-manager-migration-token"
	sum := sha256.Sum256([]byte(legacyToken))
	legacy := `{"version":1,"grants":[{"kind":"file","name":"legacy-migrate","digest":"` + hex.EncodeToString(sum[:]) + `","count":2,"used":1,"expires":0}]}`
	if err := os.WriteFile(filepath.Join(permDir, "grants.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	h := deviceTestHandler(t, root, testKey)
	deviceCreate(t, h, testKey, "legacy-migrate", "migrated-body")
	list := deviceListTokens(t, h)
	if len(list) != 1 {
		t.Fatalf("legacy grant missing: %+v", list)
	}
	id, _ := list[0]["id"].(string)
	if id == "" || list[0]["deviceName"] != "" || list[0]["lastUsedAt"].(float64) != 0 {
		t.Fatalf("legacy migration fields unexpected: %+v", list[0])
	}
	if r := deviceShare(t, h, "legacy-migrate", legacyToken); r.Code != http.StatusOK || r.Body.String() != "migrated-body" {
		t.Fatalf("migrated legacy token failed: %d %s", r.Code, r.Body.String())
	}
	reloaded := deviceTestHandler(t, root, testKey)
	list = deviceListTokens(t, reloaded)
	if len(list) != 1 || list[0]["id"] != id || list[0]["used"].(float64) != 2 {
		t.Fatalf("migrated id not stable after restart: %+v", list)
	}
	if r := deviceShare(t, reloaded, "legacy-migrate", legacyToken); r.Code != http.StatusNotFound {
		t.Fatalf("exhausted legacy token should fail: %d", r.Code)
	}
	if r := deviceStudioJSON(t, reloaded, http.MethodDelete, "/api/v1/tokens/"+id, nil); r.Code != http.StatusOK {
		t.Fatalf("revoke migrated id failed: %d %s", r.Code, r.Body.String())
	}
	if list = deviceListTokens(t, reloaded); len(list) != 0 {
		t.Fatalf("migrated grant still listed after revoke: %+v", list)
	}
}
