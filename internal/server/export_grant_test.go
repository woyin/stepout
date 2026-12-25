package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// exportGrantResult 解码签发响应中的授权字段与相对路径。
type exportGrantResult struct {
	Status string `json:"status"`
	Data   struct {
		Token     string `json:"token"`
		ID        string `json:"id"`
		ShortPath string `json:"shortPath"`
		Path      string `json:"path"`
	} `json:"data"`
}

// exportGrantItem 解码令牌列表中的单条脱敏记录。
type exportGrantItem struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	DeviceName string `json:"deviceName"`
	Alias      string `json:"alias"`
	Count      int    `json:"count"`
	Used       int    `json:"used"`
	Expires    int64  `json:"expires"`
}

// exportGrantIssue 调用真实 HTTP 签发入口并校验状态码与包装结构。
func exportGrantIssue(t *testing.T, s *Server, body string, want int) exportGrantResult {
	t.Helper()
	w := shortRequest(t, s, adminSite, http.MethodPost, "/api/v1/token", managerTestKey, body)
	if w.Code != want {
		t.Fatalf("issue status=%d want=%d body=%s", w.Code, want, w.Body.String())
	}
	var out exportGrantResult
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode issue: %v body=%s", err, w.Body.String())
	}
	if want != http.StatusOK {
		if out.Status != "failed" {
			t.Fatalf("failure envelope unexpected: %s", w.Body.String())
		}
		return out
	}
	if out.Status != "success" || out.Data.Token == "" || out.Data.ID == "" || out.Data.Path == "" {
		t.Fatalf("success envelope missing fields: %s", w.Body.String())
	}
	return out
}

// exportGrantList 读取当前授权列表并返回脱敏条目。
func exportGrantList(t *testing.T, s *Server) []exportGrantItem {
	t.Helper()
	w := shortRequest(t, s, adminSite, http.MethodGet, "/api/v1/tokens", managerTestKey, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Status string            `json:"status"`
		Data   []exportGrantItem `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Status != "success" {
		t.Fatalf("decode list: %v body=%s", err, w.Body.String())
	}
	return out.Data
}

// exportGrantFind 按授权 ID 查找列表条目。
func exportGrantFind(items []exportGrantItem, id string) *exportGrantItem {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
	}
	return nil
}

// exportGrantGet 通过相对分享路径执行真实 GET 请求。
func exportGrantGet(t *testing.T, s *Server, path string, want int) *httptest.ResponseRecorder {
	t.Helper()
	w := shortRequest(t, s, adminSite, http.MethodGet, path, "", "")
	if w.Code != want {
		t.Fatalf("share GET %s status=%d want=%d body=%.300s", path, w.Code, want, w.Body.String())
	}
	return w
}

// exportGrantCreateSub 以管理密钥创建本地订阅并返回资源 ID。
func exportGrantCreateSub(t *testing.T, s *Server, name, content string) string {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"name": name, "source": "local", "content": content})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "", body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create sub %q status=%d body=%s", name, w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("create sub body=%s", w.Body.String())
	}
	return out.ID
}

// exportGrantCreateCol 以管理密钥创建组合订阅。
func exportGrantCreateCol(t *testing.T, s *Server, name string, subs []string) {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"name": name, "subscriptions": subs})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/collections", managerTestKey, "", "", body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create collection %q status=%d body=%s", name, w.Code, w.Body.String())
	}
}

// exportGrantAssertPath 校验相对路径不含主机、密钥并保留全部查询参数。
func exportGrantAssertPath(t *testing.T, raw, wantPath, wantToken, wantTarget, wantFormat string) {
	t.Helper()
	if !strings.HasPrefix(raw, "/share/") || strings.Contains(raw, "://") || strings.Contains(raw, managerTestKey) || strings.Contains(raw, altKey) {
		t.Fatalf("path is not a same-origin relative share path: %q", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse path %q: %v", raw, err)
	}
	if u.Path != wantPath || u.RawQuery == "" && (wantToken != "" || wantTarget != "" || wantFormat != "") {
		t.Fatalf("path decoded=%q raw=%q wantPath=%q", u.Path, raw, wantPath)
	}
	if u.RawQuery == "" {
		return
	}
	q := u.Query()
	if got := q.Get("token"); got != wantToken {
		t.Fatalf("token query=%q want=%q path=%q", got, wantToken, raw)
	}
	if got := q.Get("target"); got != wantTarget {
		t.Fatalf("target query=%q want=%q path=%q", got, wantTarget, raw)
	}
	if got := q.Get("format"); got != wantFormat {
		t.Fatalf("format query=%q want=%q path=%q", got, wantFormat, raw)
	}
}

func TestExportGrantModeNoneAndPaths(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subName := "团队 A/B?x&y=1#z+%"
	subID := exportGrantCreateSub(t, s, subName, "trojan://pass@a.example:443#alpha")
	colName := "组合 C/D?x&y=1#z"
	exportGrantCreateCol(t, s, colName, []string{subName})

	// 界面选择「不限」提交 options.mode=none，应签发不限时不限次令牌。
	res := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": subName, "options": map[string]any{"mode": "none"},
	}), http.StatusOK)
	exportGrantAssertPath(t, res.Data.Path, "/share/sub/"+subName, res.Data.Token, "", "")
	if !strings.Contains(res.Data.Path, url.PathEscape(subName)) {
		t.Fatalf("name not path escaped: %q", res.Data.Path)
	}
	items := exportGrantList(t, s)
	item := exportGrantFind(items, res.Data.ID)
	if item == nil || item.Used != 0 || item.Count != 0 || item.Expires != 0 {
		t.Fatalf("none grant should not consume at issue: %+v", item)
	}
	exportGrantGet(t, s, res.Data.Path, http.StatusOK)
	exportGrantGet(t, s, res.Data.Path, http.StatusOK)

	// 组合与别名短链同时保留旧 shortPath 并返回带格式参数的 path。
	colRes := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "col", "name": colName, "alias": "col-alias-31",
		"target": "surge", "format": "profile",
		"options": map[string]any{"mode": "none"},
	}), http.StatusOK)
	if colRes.Data.ShortPath != "/share/s/col-alias-31/"+colRes.Data.Token {
		t.Fatalf("shortPath changed: %q", colRes.Data.ShortPath)
	}
	exportGrantAssertPath(t, colRes.Data.Path, "/share/s/col-alias-31/"+colRes.Data.Token, "", "surge", "profile")
	exportGrantGet(t, s, colRes.Data.Path, http.StatusOK)

	// 特殊字符组合名称走命名路径时同样正确转义并可访问。
	colRes2 := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "col", "name": colName, "target": "auto", "format": "nodes",
	}), http.StatusOK)
	exportGrantAssertPath(t, colRes2.Data.Path, "/share/col/"+colName, colRes2.Data.Token, "auto", "nodes")
	if !strings.Contains(colRes2.Data.Path, url.PathEscape(colName)) {
		t.Fatalf("collection name not path escaped: %q", colRes2.Data.Path)
	}
	// 预览导出与管理导出不得签发或核销令牌。
	before := len(exportGrantList(t, s))
	preview := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+subID+"/export?target=loon", managerTestKey, "", "", "", nil)
	if preview.Code != http.StatusOK {
		t.Fatalf("preview export status=%d body=%s", preview.Code, preview.Body.String())
	}
	if after := len(exportGrantList(t, s)); after != before {
		t.Fatalf("preview issued grant: before=%d after=%d", before, after)
	}
}

func TestExportGrantValidationBoundaries(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subName := "validation-sub"
	exportGrantCreateSub(t, s, subName, "trojan://pass@a.example:443#alpha")
	exportGrantCreateCol(t, s, "validation-col", []string{subName})
	exportGrantCreateSub(t, s, "legacy-file-target", "x")

	badBodies := []map[string]any{
		{"type": "sub", "name": subName, "options": map[string]any{"mode": "none", "expiresIn": "1h"}},
		{"type": "sub", "name": subName, "options": map[string]any{"mode": "none", "expiresUnit": "d", "expiresValue": 1}},
		{"type": "sub", "name": subName, "options": map[string]any{"mode": "none", "count": 1}},
		{"type": "sub", "name": subName, "count": 1, "options": map[string]any{"mode": "none"}},
		{"type": "sub", "name": subName, "exp": time.Now().Add(time.Hour).UnixMilli(), "options": map[string]any{"mode": "none"}},
		{"type": "sub", "name": subName, "options": map[string]any{"mode": "bogus"}},
		{"type": "sub", "name": subName, "target": "universal"},
		{"type": "sub", "name": subName, "target": "Clash"},
		{"type": "sub", "name": subName, "target": "clashmeta"},
		{"type": "sub", "name": subName, "format": "yaml"},
		{"type": "file", "name": "validation-file", "target": "loon"},
		{"type": "file", "name": "validation-file", "format": "nodes"},
		{"type": "sub", "name": "missing-sub", "target": "loon"},
		{"type": "col", "name": "missing-col", "format": "profile"},
		{"type": "col", "name": "validation-col", "target": "bad-target"},
		{"type": "sub", "name": subName, "options": map[string]any{"mode": "datetime", "exp": time.Now().Add(-time.Hour).UnixMilli()}},
	}
	for i, body := range badBodies {
		w := shortRequest(t, s, adminSite, http.MethodPost, "/api/v1/token", managerTestKey, scopedJSONBody(t, body))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("bad body %d status=%d body=%s", i, w.Code, w.Body.String())
		}
	}
	// 合法 target/format 枚举全部接受；auto 与省略均可用。
	validTargets := []string{"auto", "uri", "base64", "clash", "mihomo", "stash", "surge", "loon", "shadowrocket", "egern"}
	for _, target := range validTargets {
		res := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
			"type": "sub", "name": subName, "target": target, "format": "nodes",
		}), http.StatusOK)
		exportGrantAssertPath(t, res.Data.Path, "/share/sub/"+subName, res.Data.Token, target, "nodes")
	}
	for _, format := range []string{"nodes", "profile"} {
		res := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
			"type": "col", "name": "validation-col", "target": "surge", "format": format,
		}), http.StatusOK)
		exportGrantAssertPath(t, res.Data.Path, "/share/col/validation-col", res.Data.Token, "surge", format)
	}
	// 旧契约：不带新选项时仍允许为缺失资源签发令牌（行为与旧测试一致）。
	legacy := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{"type": "file", "name": "missing-legacy"}), http.StatusOK)
	exportGrantAssertPath(t, legacy.Data.Path, "/share/file/missing-legacy", legacy.Data.Token, "", "")
}

func TestExportGrantSpecialTokenRoundTrip(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subName := "订阅 &?#%+/ 汉"
	exportGrantCreateSub(t, s, subName, "trojan://pass@a.example:443#alpha")
	token := "tok+en/&=?#% 汉字"
	res := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": subName, "token": token, "count": 1,
		"target": "mihomo", "format": "nodes",
	}), http.StatusOK)
	if res.Data.Token != token {
		t.Fatalf("custom token changed: %q", res.Data.Token)
	}
	exportGrantAssertPath(t, res.Data.Path, "/share/sub/"+subName, token, "mihomo", "nodes")
	if !strings.Contains(res.Data.Path, url.PathEscape(subName)) {
		t.Fatalf("special name not escaped: %q", res.Data.Path)
	}
	exportGrantGet(t, s, res.Data.Path, http.StatusOK)
	exportGrantGet(t, s, res.Data.Path, http.StatusNotFound)
}

func TestExportGrantExpiryRevokeAndConcurrent(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subName := "expiry-sub"
	exportGrantCreateSub(t, s, subName, "trojan://pass@a.example:443#alpha")

	// 指定未来到期时间并支持按 ID 撤销。
	future := time.Now().Add(time.Hour).UnixMilli()
	futureRes := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": subName, "alias": "exp-alias-31",
		"target": "loon", "format": "nodes",
		"options": map[string]any{"mode": "datetime", "exp": future},
	}), http.StatusOK)
	exportGrantAssertPath(t, futureRes.Data.Path, "/share/s/exp-alias-31/"+futureRes.Data.Token, "", "loon", "nodes")
	item := exportGrantFind(exportGrantList(t, s), futureRes.Data.ID)
	if item == nil || item.Expires <= time.Now().Unix() {
		t.Fatalf("future expiry missing: %+v", item)
	}
	exportGrantGet(t, s, futureRes.Data.Path, http.StatusOK)
	del := shortRequest(t, s, adminSite, http.MethodDelete, "/api/v1/tokens/"+futureRes.Data.ID, managerTestKey, "")
	if del.Code != http.StatusOK {
		t.Fatalf("revoke by id status=%d body=%s", del.Code, del.Body.String())
	}
	exportGrantGet(t, s, futureRes.Data.Path, http.StatusNotFound)

	// 已过期令牌在真实请求中返回 404，且不发生产生或核销副作用。
	expired := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": subName, "exp": time.Now().Add(-time.Minute).UnixMilli(),
		"target": "loon",
	}), http.StatusOK)
	exportGrantGet(t, s, expired.Data.Path, http.StatusNotFound)

	// 界面限时模式与设备名称保留。
	durationRes := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": subName, "deviceName": "laptop-31",
		"target":  "egern",
		"options": map[string]any{"mode": "duration", "expiresUnit": "d", "expiresValue": 7},
	}), http.StatusOK)
	durationItem := exportGrantFind(exportGrantList(t, s), durationRes.Data.ID)
	if durationItem == nil || durationItem.DeviceName != "laptop-31" || durationItem.Expires <= time.Now().Unix() {
		t.Fatalf("duration/device grant unexpected: %+v", durationItem)
	}

	// 同时限时限次：扁平 count 搭配 options.mode=count 与 expiresUnit/expiresValue。
	bothRes := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": subName, "count": 2, "target": "mihomo",
		"options": map[string]any{"mode": "count", "count": 2, "expiresUnit": "d", "expiresValue": 7},
	}), http.StatusOK)
	bothItem := exportGrantFind(exportGrantList(t, s), bothRes.Data.ID)
	if bothItem == nil || bothItem.Count != 2 || bothItem.Expires <= time.Now().Unix() {
		t.Fatalf("combined count+expiry grant unexpected: %+v", bothItem)
	}
	exportGrantGet(t, s, bothRes.Data.Path, http.StatusOK)
	exportGrantGet(t, s, bothRes.Data.Path, http.StatusOK)
	exportGrantGet(t, s, bothRes.Data.Path, http.StatusNotFound)

	// 并发访问命名分享链接时原子限次，不得超发。
	countRes := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": subName, "count": 3, "target": "surge", "format": "profile",
		"options": map[string]any{"mode": "count", "count": 3},
	}), http.StatusOK)
	var okCount, notFound atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := shortRequest(t, s, adminSite, http.MethodGet, countRes.Data.Path, "", "")
			switch w.Code {
			case http.StatusOK:
				okCount.Add(1)
			case http.StatusNotFound:
				notFound.Add(1)
			default:
				t.Errorf("unexpected concurrent status=%d body=%s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	if okCount.Load() != 3 || notFound.Load() != 9 {
		t.Fatalf("atomic count ok=%d notFound=%d", okCount.Load(), notFound.Load())
	}
}
