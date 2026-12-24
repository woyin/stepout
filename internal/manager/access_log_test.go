package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// accessTestEntry 描述访问日志接口的裸数组元素结构。
type accessTestEntry struct {
	Time    string `json:"time"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Allowed bool   `json:"allowed"`
}

// accessTestList 调用当前空间的访问日志接口并解析裸数组。
func accessTestList(t *testing.T, h *Handler) []accessTestEntry {
	t.Helper()
	r := deviceStudioJSON(t, h, http.MethodGet, "/api/v1/access-log", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("access-log status=%d body=%s", r.Code, r.Body.String())
	}
	var rows []accessTestEntry
	if err := json.Unmarshal(r.Body.Bytes(), &rows); err != nil {
		t.Fatalf("access-log must be bare array: %v body=%s", err, r.Body.String())
	}
	return rows
}

// accessTestShare 携带敏感请求头访问命名分享入口，便于验证脱敏。
func accessTestShare(t *testing.T, h *Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = "203.0.113.9:4567"
	req.Header.Set("User-Agent", "secret-agent-value")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestAccessLogNamedShareSanitized 验证真实授权成功与拒绝记录、顺序和脱敏约束。
func TestAccessLogNamedShareSanitized(t *testing.T) {
	h := deviceTestHandler(t, t.TempDir(), testKey)
	deviceCreate(t, h, testKey, "access-file", "access-body")
	token, _ := deviceIssueToken(t, h, map[string]any{
		"type": "file", "name": "access-file", "count": 2, "deviceName": "access-device",
	})
	before := time.Now().Add(-time.Second)
	for i := 0; i < 2; i++ {
		if r := accessTestShare(t, h, http.MethodGet, "/share/file/access-file?token="+token); r.Code != http.StatusOK || r.Body.String() != "access-body" {
			t.Fatalf("authorized share %d failed: %d %s", i, r.Code, r.Body.String())
		}
	}
	denials := []struct{ method, path string }{
		{http.MethodGet, "/share/file/access-file?token=" + token},
		{http.MethodGet, "/share/file/secret-evil-name?token=" + token},
		{http.MethodGet, "/share/file/access-file?token=super-secret-token"},
		{http.MethodPost, "/share/file/access-file?token=" + token},
		{http.MethodGet, "/share/file/access-file/extra?token=" + token},
	}
	for _, d := range denials {
		if r := accessTestShare(t, h, d.method, d.path); r.Code != http.StatusNotFound {
			t.Fatalf("denied share unexpectedly accepted: %s %s -> %d", d.method, d.path, r.Code)
		}
	}
	rows := accessTestList(t, h)
	if len(rows) != 7 {
		t.Fatalf("access log length=%d rows=%+v", len(rows), rows)
	}
	after := time.Now().Add(time.Second)
	for i, row := range rows {
		parsed, err := time.Parse(time.RFC3339, row.Time)
		if err != nil {
			t.Fatalf("row %d time not RFC3339: %q", i, row.Time)
		}
		if parsed.Before(before) || parsed.After(after) {
			t.Fatalf("row %d time out of range: %s", i, row.Time)
		}
	}
	for i := 0; i < 5; i++ {
		if rows[i].Allowed || rows[i].Kind != "" || rows[i].Name != "" {
			t.Fatalf("denied row %d leaked input or wrong flag: %+v", i, rows[i])
		}
	}
	for i := 5; i < 7; i++ {
		if !rows[i].Allowed || rows[i].Kind != "file" || rows[i].Name != "access-file" {
			t.Fatalf("allowed row %d mismatch: %+v", i, rows[i])
		}
	}
	raw := deviceStudioJSON(t, h, http.MethodGet, "/api/v1/access-log", nil).Body.String()
	for _, secret := range []string{token, "super-secret-token", "secret-evil-name", "secret-agent-value", "203.0.113.9", "4567", "/share", "http"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("access log leaked %q: %s", secret, raw)
		}
	}
	var maps []map[string]any
	if err := json.Unmarshal([]byte(raw), &maps); err != nil {
		t.Fatal(err)
	}
	for i, m := range maps {
		if len(m) != 4 {
			t.Fatalf("row %d has unexpected fields: %+v", i, m)
		}
	}
}

// TestAccessLogCrossSpaceIsolation 验证主站与子站访问日志互相独立且令牌不跨站。
func TestAccessLogCrossSpaceIsolation(t *testing.T) {
	root := t.TempDir()
	main := deviceTestHandler(t, filepath.Join(root, "main"), testKey)
	subKey := "substore-access-log-1234567890abcdefghij"
	sub := deviceTestHandler(t, filepath.Join(root, "sub"), subKey)
	deviceCreate(t, main, testKey, "shared", "main-body")
	deviceCreate(t, sub, subKey, "shared", "sub-body")
	mainToken, _ := deviceIssueToken(t, main, map[string]any{"type": "file", "name": "shared", "count": 0})
	subToken, _ := deviceIssueToken(t, sub, map[string]any{"type": "file", "name": "shared", "count": 0})
	if r := accessTestShare(t, main, http.MethodGet, "/share/file/shared?token="+mainToken); r.Code != http.StatusOK || r.Body.String() != "main-body" {
		t.Fatalf("main share failed: %d %s", r.Code, r.Body.String())
	}
	if r := accessTestShare(t, sub, http.MethodGet, "/share/file/shared?token="+mainToken); r.Code != http.StatusNotFound {
		t.Fatalf("cross-space token accepted: %d", r.Code)
	}
	if r := accessTestShare(t, sub, http.MethodGet, "/share/file/shared?token="+subToken); r.Code != http.StatusOK || r.Body.String() != "sub-body" {
		t.Fatalf("sub share failed: %d %s", r.Code, r.Body.String())
	}
	mainRows := accessTestList(t, main)
	subRows := accessTestList(t, sub)
	if len(mainRows) != 1 || !mainRows[0].Allowed || mainRows[0].Name != "shared" {
		t.Fatalf("main log contaminated: %+v", mainRows)
	}
	if len(subRows) != 2 || !subRows[0].Allowed || subRows[0].Name != "shared" || subRows[1].Allowed || subRows[1].Name != "" {
		t.Fatalf("sub log mismatch: %+v", subRows)
	}
}

// TestAccessLogRingBufferAndConcurrency 验证 100 条环形上限、新到旧顺序与并发安全。
func TestAccessLogRingBufferAndConcurrency(t *testing.T) {
	h := deviceTestHandler(t, t.TempDir(), testKey)
	deviceCreate(t, h, testKey, "ring", "ring-body")
	token, _ := deviceIssueToken(t, h, map[string]any{"type": "file", "name": "ring", "count": 0})
	for i := 0; i < 105; i++ {
		if r := accessTestShare(t, h, http.MethodGet, "/share/file/ring?token=bad-token"); r.Code != http.StatusNotFound {
			t.Fatalf("bad token accepted: %d", r.Code)
		}
	}
	for i := 0; i < 3; i++ {
		if r := accessTestShare(t, h, http.MethodGet, "/share/file/ring?token="+token); r.Code != http.StatusOK {
			t.Fatalf("ring authorized failed: %d", r.Code)
		}
	}
	rows := accessTestList(t, h)
	if len(rows) != 100 {
		t.Fatalf("ring buffer length=%d", len(rows))
	}
	for i := 0; i < 3; i++ {
		if !rows[i].Allowed || rows[i].Kind != "file" || rows[i].Name != "ring" {
			t.Fatalf("newest row %d mismatch: %+v", i, rows[i])
		}
	}
	for i := 3; i < 100; i++ {
		if rows[i].Allowed || rows[i].Kind != "" || rows[i].Name != "" {
			t.Fatalf("retained denied row %d mismatch: %+v", i, rows[i])
		}
	}
	conc := deviceTestHandler(t, t.TempDir(), testKey)
	deviceCreate(t, conc, testKey, "conc", "conc-body")
	concToken, _ := deviceIssueToken(t, conc, map[string]any{"type": "file", "name": "conc", "count": 0})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			accessTestShare(t, conc, http.MethodGet, "/share/file/conc?token="+concToken)
		}()
		go func() {
			defer wg.Done()
			accessTestShare(t, conc, http.MethodGet, "/share/file/conc?token=wrong-token")
		}()
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/access-log", nil)
			rec := httptest.NewRecorder()
			conc.Studio(rec, req)
			var out []accessTestEntry
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
				t.Errorf("concurrent read failed: %d %s", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	final := accessTestList(t, conc)
	if len(final) != 40 {
		t.Fatalf("concurrent log length=%d", len(final))
	}
	allowed, denied := 0, 0
	for _, row := range final {
		if row.Allowed {
			allowed++
			if row.Kind != "file" || row.Name != "conc" {
				t.Fatalf("concurrent allowed mismatch: %+v", row)
			}
		} else {
			denied++
			if row.Kind != "" || row.Name != "" {
				t.Fatalf("concurrent denied leaked input: %+v", row)
			}
		}
	}
	if allowed != 20 || denied != 20 {
		t.Fatalf("concurrent counts allowed=%d denied=%d", allowed, denied)
	}
}
