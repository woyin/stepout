package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// newShareRequest 构造可带 User-Agent 的分享 GET 请求。
func newShareRequest(t *testing.T, path, ua string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	return req
}

// issueModeGrant 通过真实工作台入口签发带目标/格式的授权并返回路径与 ID。
func issueModeGrant(t *testing.T, h *Handler, payload map[string]any) (string, string) {
	t.Helper()
	r := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/token", payload)
	if r.Code != http.StatusOK {
		t.Fatalf("issue grant status=%d body=%s", r.Code, r.Body.String())
	}
	var env struct {
		Status string `json:"status"`
		Data   struct {
			Path string `json:"path"`
			ID   string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &env); err != nil || env.Status != "success" || env.Data.Path == "" {
		t.Fatalf("decode grant: %v body=%s", err, r.Body.String())
	}
	return env.Data.Path, env.Data.ID
}

// modeGrantUsed 读取授权当前核销次数。
func modeGrantUsed(h *Handler, id string) int {
	for _, g := range h.grants.List() {
		if g.ID == id {
			return g.Used
		}
	}
	return -1
}

// issueIDSharePath 创建原生 ID 分享并返回相对路径。
func issueIDSharePath(t *testing.T, h *Handler, kind, id string) string {
	t.Helper()
	r := request(t, h, http.MethodPost, "/manage/"+testKey+"/api/"+kind+"/"+id+"/share", map[string]any{})
	if r.Code != http.StatusOK {
		t.Fatalf("create id share: %d %s", r.Code, r.Body.String())
	}
	var out map[string]string
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || out["path"] == "" {
		t.Fatalf("decode id share: %v %s", err, r.Body.String())
	}
	u, err := url.Parse(out["path"])
	if err != nil || u.Path == "" {
		t.Fatalf("parse id share: %v %q", err, out["path"])
	}
	return u.Path
}

// TestExportModeShareCheckRejectAndNoConsume 验证分享不接受 check，静态非法参数不核销。
func TestExportModeShareCheckRejectAndNoConsume(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "share-mode", Source: "local", Content: stepoutClashNodes})
	created := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/collections", map[string]any{"name": "share-col", "subscriptions": []string{"share-mode"}})
	if created.Code != http.StatusCreated {
		t.Fatalf("create collection: %d %s", created.Code, created.Body.String())
	}
	path, id := issueModeGrant(t, h, map[string]any{
		"type": "sub", "name": "share-mode", "count": 2, "target": "surge", "format": "profile",
		"options": map[string]any{"mode": "count", "count": 2},
	})
	checkPath := path + "&check=1"
	if r := stepoutShareGet(t, h, checkPath, ""); r.Code == http.StatusOK {
		t.Fatalf("share accepted check: %d %s", r.Code, r.Body.String())
	}
	if used := modeGrantUsed(h, id); used != 0 {
		t.Fatalf("share check consumed grant: used=%d", used)
	}
	badFormat := strings.Replace(path, "format=profile", "format=bogus", 1)
	if r := stepoutShareGet(t, h, badFormat, ""); r.Code == http.StatusOK {
		t.Fatalf("share accepted invalid format: %d %s", r.Code, r.Body.String())
	}
	if used := modeGrantUsed(h, id); used != 0 {
		t.Fatalf("invalid format consumed grant: used=%d", used)
	}
	loonProfile := strings.Replace(path, "target=surge", "target=loon", 1)
	if r := stepoutShareGet(t, h, loonProfile, ""); r.Code == http.StatusOK {
		t.Fatalf("share accepted unsupported profile combo: %d %s", r.Code, r.Body.String())
	}
	if used := modeGrantUsed(h, id); used != 0 {
		t.Fatalf("static combo consumed grant: used=%d", used)
	}
	real := stepoutShareGet(t, h, path, "")
	if real.Code != http.StatusOK || !strings.Contains(real.Body.String(), "[General]") {
		t.Fatalf("real share failed: %d %.200s", real.Code, real.Body.String())
	}
	if used := modeGrantUsed(h, id); used != 1 {
		t.Fatalf("real share did not consume once: used=%d", used)
	}
}

// TestExportModeCollectionAndShortShareAuto 验证组合分享、短链别名与自动 UA 解析。
func TestExportModeCollectionAndShortShareAuto(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "auto-src", Source: "local", Content: stepoutClashNodes})
	created := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/collections", map[string]any{"name": "auto-col", "subscriptions": []string{"auto-src"}})
	if created.Code != http.StatusCreated {
		t.Fatalf("create collection: %d %s", created.Code, created.Body.String())
	}
	colPath, colID := issueModeGrant(t, h, map[string]any{
		"type": "col", "name": "auto-col", "alias": "auto-col-alias", "count": 2,
		"target": "auto", "format": "nodes", "options": map[string]any{"mode": "count", "count": 2},
	})
	if !strings.HasPrefix(colPath, "/share/s/auto-col-alias/") || !strings.Contains(colPath, "target=auto") {
		t.Fatalf("short alias path unexpected: %q", colPath)
	}
	nodes := stepoutShareGet(t, h, colPath, "Surge/5.0")
	if nodes.Code != http.StatusOK || strings.Contains(nodes.Body.String(), "[General]") || strings.Contains(nodes.Body.String(), "[Proxy]") {
		t.Fatalf("auto collection nodes failed: %d %.200s", nodes.Code, nodes.Body.String())
	}
	if used := modeGrantUsed(h, colID); used != 1 {
		t.Fatalf("short share consume count=%d", used)
	}
	unknown := stepoutShareGet(t, h, colPath, "curl/8")
	if unknown.Code != http.StatusOK || !strings.Contains(unknown.Body.String(), "proxies:") {
		t.Fatalf("unknown UA should fall back clash: %d %.200s", unknown.Code, unknown.Body.String())
	}
	badPath := strings.SplitN(colPath, "?", 2)[0] + "/loon?" + strings.SplitN(colPath, "?", 2)[1]
	if r := stepoutShareGet(t, h, badPath, ""); r.Code != http.StatusNotFound {
		t.Fatalf("short path target should 404: %d", r.Code)
	}
	download := "/api/v1/download/collection/auto-col"
	bad := stepoutStudioDo(t, h, http.MethodGet, download+"?target=clash&format=profile&check=1", "", "")
	if bad.Code != http.StatusUnprocessableEntity || exportModeDecode(t, bad.Body.Bytes()).Code != "profile_unsupported" {
		t.Fatalf("collection clash profile check unexpected: %d %s", bad.Code, bad.Body.String())
	}
	surge := stepoutStudioDo(t, h, http.MethodGet, download+"?target=surge&format=profile", "", "")
	if surge.Code != http.StatusOK || !strings.Contains(surge.Body.String(), "[General]") {
		t.Fatalf("collection surge profile failed: %d %.200s", surge.Code, surge.Body.String())
	}
}

// TestExportModeCompatLegacyAndFileBoundaries 验证兼容下载旧别名、新格式与文件拒绝边界。
func TestExportModeCompatLegacyAndFileBoundaries(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "compat-mode", Source: "local", Content: stepoutClashNodes})
	create(t, h, "files", Spec{Name: "compat-file", Source: "local", Content: "file-text"})
	base := "/" + testKey + "/download/compat-mode"
	if r := exportModeDo(t, h, base+"?target=ClashMeta", ""); r.Code != 200 || !strings.Contains(r.Body.String(), "proxies:") {
		t.Fatalf("legacy ClashMeta alias failed: %d %s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, base+"?target=Stash", ""); r.Code != 200 {
		t.Fatalf("legacy Stash alias failed: %d %s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, base+"?target=V2Ray", ""); r.Code != 200 {
		t.Fatalf("legacy V2Ray alias failed: %d %s", r.Code, r.Body.String())
	}
	legacy := exportModeDo(t, h, base, "")
	if legacy.Code != 200 || legacy.Header().Get("X-ScriptHub-Cache") == "" {
		t.Fatalf("legacy download failed: %d %s", legacy.Code, legacy.Body.String())
	}
	encoded := exportModeDo(t, h, base+"?target=base64&format=nodes", "")
	if encoded.Code != 200 || strings.Contains(encoded.Body.String(), "proxies:") {
		t.Fatalf("compat base64 nodes failed: %d %.200s", encoded.Code, encoded.Body.String())
	}
	if r := exportModeDo(t, h, base+"?target=loon&format=profile", ""); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("compat profile unsupported status=%d body=%s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, base+"?format=bogus", ""); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "UNSUPPORTED_FEATURE") {
		t.Fatalf("compat invalid format unexpected: %d %s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, base+"?check=1", ""); r.Code == http.StatusOK || strings.Contains(r.Body.String(), "\"ok\":true") {
		t.Fatalf("compat check must reject: %d %s", r.Code, r.Body.String())
	}
	filePath, fileID := issueModeGrant(t, h, map[string]any{
		"type": "file", "name": "compat-file", "count": 1, "token": "file-mode-token",
	})
	if used := modeGrantUsed(h, fileID); used != 0 {
		t.Fatalf("issue consumed file grant: %d", used)
	}
	if r := stepoutShareGet(t, h, filePath+"&format=nodes", ""); r.Code == http.StatusOK {
		t.Fatalf("file share accepted format: %d %s", r.Code, r.Body.String())
	}
	if used := modeGrantUsed(h, fileID); used != 0 {
		t.Fatalf("file invalid format consumed grant: %d", used)
	}
	if r := stepoutShareGet(t, h, filePath+"&check=1", ""); r.Code == http.StatusOK {
		t.Fatalf("file share accepted check: %d %s", r.Code, r.Body.String())
	}
	if used := modeGrantUsed(h, fileID); used != 0 {
		t.Fatalf("file check consumed grant: %d", used)
	}
	if r := stepoutShareGet(t, h, filePath, ""); r.Code != http.StatusOK || r.Body.String() != "file-text" {
		t.Fatalf("file share text failed: %d %s", r.Code, r.Body.String())
	}
	subRec, err := h.store.subStoreGet("subscriptions", "compat-mode")
	if err != nil {
		t.Fatal(err)
	}
	sharePath := issueIDSharePath(t, h, "subscriptions", subRec.ID)
	if r := stepoutShareGet(t, h, sharePath+"?check=1", ""); r.Code == http.StatusOK {
		t.Fatalf("id share accepted check: %d %s", r.Code, r.Body.String())
	}
	if r := stepoutShareGet(t, h, sharePath+"?target=surge&format=profile", ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "[General]") {
		t.Fatalf("id share profile failed: %d %.200s", r.Code, r.Body.String())
	}
	if r := stepoutShareGet(t, h, sharePath+"?target=surge&format=bogus", ""); r.Code == http.StatusOK {
		t.Fatalf("id share accepted invalid format: %d", r.Code)
	}
	fileRec, err := h.store.subStoreGet("files", "compat-file")
	if err != nil {
		t.Fatal(err)
	}
	fileShare := issueIDSharePath(t, h, "files", fileRec.ID)
	if r := stepoutShareGet(t, h, fileShare+"?format=nodes", ""); r.Code == http.StatusOK {
		t.Fatalf("id file share accepted format: %d %s", r.Code, r.Body.String())
	}
}

// TestExportModeSigningStaticCombinations 验证签发前拒绝不支持的静态组合。
func TestExportModeSigningStaticCombinations(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "sign-sub", Source: "local", Content: stepoutClashNodes})
	created := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/collections", map[string]any{"name": "sign-col", "subscriptions": []string{"sign-sub"}})
	if created.Code != http.StatusCreated {
		t.Fatalf("create collection: %d %s", created.Code, created.Body.String())
	}
	bad := []map[string]any{
		{"type": "sub", "name": "sign-sub", "target": "loon", "format": "profile"},
		{"type": "sub", "name": "sign-sub", "target": "auto", "format": "profile"},
		{"type": "sub", "name": "sign-sub", "target": "auto"},
		{"type": "col", "name": "sign-col", "target": "clash", "format": "profile"},
		{"type": "col", "name": "sign-col", "format": "profile"},
	}
	for i, body := range bad {
		if r := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/token", body); r.Code != http.StatusBadRequest {
			t.Fatalf("bad signing body %d status=%d body=%s", i, r.Code, r.Body.String())
		}
	}
	good := []map[string]any{
		{"type": "sub", "name": "sign-sub", "target": "clash", "format": "profile"},
		{"type": "sub", "name": "sign-sub", "target": "stash", "format": "profile"},
		{"type": "col", "name": "sign-col", "target": "surge", "format": "profile"},
		{"type": "sub", "name": "sign-sub", "target": "auto", "format": "nodes"},
	}
	for i, body := range good {
		if r := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/token", body); r.Code != http.StatusOK {
			t.Fatalf("good signing body %d status=%d body=%s", i, r.Code, r.Body.String())
		}
	}
}
