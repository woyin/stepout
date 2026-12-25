package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// plh36Node 是全部客户端目标均可表达的最小合成便携节点，不含真实凭据。
const plh36Node = "trojan://secretpass@a.example:443#alpha"

// plh36PathPattern 校验个人链接路径仅含随机不透明 ID 与高熵令牌。
var plh36PathPattern = regexp.MustCompile(`^/share/p/[A-Za-z0-9_-]{22}/[A-Za-z0-9_-]{43}$`)

// plh36CreateSubscription 通过真实管理 HTTP 创建订阅并返回不可变 ID。
func plh36CreateSubscription(t *testing.T, s *Server, name, content string) string {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"name": name, "source": "local", "content": content})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "https://"+adminSite, body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("创建订阅失败 status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("订阅响应无效 body=%s", w.Body.String())
	}
	return out.ID
}

// plh36CreateCollection 通过真实管理 HTTP 创建组合订阅。
func plh36CreateCollection(t *testing.T, s *Server, name string, subs []string) {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"name": name, "subscriptions": subs})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/collections", managerTestKey, "", "https://"+adminSite, body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("创建组合失败 status=%d body=%s", w.Code, w.Body.String())
	}
}

// plh36PathFromResponse 校验 POST 裸 JSON 仅返回合法个人链接路径并确认 no-store。
func plh36PathFromResponse(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("个人链接 POST status=%d want=200 body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("个人链接响应缺少 no-store: %q", w.Header().Get("Cache-Control"))
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("个人链接响应 Content-Type=%q", w.Header().Get("Content-Type"))
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("个人链接响应不是 JSON: %v body=%s", err, w.Body.String())
	}
	if _, wrapped := payload["status"]; wrapped {
		t.Fatalf("个人链接必须为裸 JSON: %s", w.Body.String())
	}
	if _, wrapped := payload["data"]; wrapped {
		t.Fatalf("个人链接必须为裸 JSON: %s", w.Body.String())
	}
	if len(payload) != 1 {
		t.Fatalf("个人链接仅允许 path 字段: %s", w.Body.String())
	}
	path, _ := payload["path"].(string)
	if !plh36PathPattern.MatchString(path) {
		t.Fatalf("个人链接路径不符合固定形状: %q", path)
	}
	if strings.Contains(path, managerTestKey) || strings.Contains(path, altKey) {
		t.Fatalf("个人链接路径泄露密钥: %q", path)
	}
	return path
}

// plh36Ensure 发起同源主密钥个人链接创建请求并返回路径。
func plh36Ensure(t *testing.T, s *Server, kind, resource string) string {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"type": kind, "resource": resource})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/personal-links", managerTestKey, "", "https://"+adminSite, body, nil)
	return plh36PathFromResponse(t, w)
}

// plh36DeleteLink 撤销指定资源的个人链接并断言裸 JSON {ok:true}。
func plh36DeleteLink(t *testing.T, s *Server, kind, resource string) {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"type": kind, "resource": resource})
	w := scopedDo(t, s, http.MethodDelete, "/api/v1/personal-links", managerTestKey, "", "https://"+adminSite, body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("撤销个人链接 status=%d want=200 body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("撤销响应缺少 no-store: %q", w.Header().Get("Cache-Control"))
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("撤销响应不是 JSON: %v body=%s", err, w.Body.String())
	}
	if len(payload) != 1 || payload["ok"] != true {
		t.Fatalf("撤销响应必须为裸 {ok:true}: %s", w.Body.String())
	}
}

// plh36IssueResponse 解码旧限次分享签发响应。
type plh36IssueResponse struct {
	Status string `json:"status"`
	Data   struct {
		Token string `json:"token"`
		ID    string `json:"id"`
		Path  string `json:"path"`
	} `json:"data"`
}

// plh36IssueGrant 通过旧 /api/v1/token 签发限次分享令牌。
func plh36IssueGrant(t *testing.T, s *Server, body string) plh36IssueResponse {
	t.Helper()
	w := shortRequest(t, s, adminSite, http.MethodPost, "/api/v1/token", managerTestKey, body)
	if w.Code != http.StatusOK {
		t.Fatalf("签发旧分享 status=%d body=%s", w.Code, w.Body.String())
	}
	var out plh36IssueResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Status != "success" || out.Data.Token == "" || out.Data.Path == "" {
		t.Fatalf("旧分享签发响应无效 body=%s", w.Body.String())
	}
	return out
}

// plh36GrantRow 是令牌列表中的脱敏摘要行。
type plh36GrantRow struct {
	ID         string          `json:"id"`
	Used       int             `json:"used"`
	LastUsedAt json.RawMessage `json:"lastUsedAt"`
}

// plh36ListGrants 读取旧分享令牌列表。
func plh36ListGrants(t *testing.T, s *Server) []plh36GrantRow {
	t.Helper()
	w := shortRequest(t, s, adminSite, http.MethodGet, "/api/v1/tokens", managerTestKey, "")
	if w.Code != http.StatusOK {
		t.Fatalf("令牌列表 status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Status string          `json:"status"`
		Data   []plh36GrantRow `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Status != "success" {
		t.Fatalf("令牌列表响应无效: %v body=%s", err, w.Body.String())
	}
	return out.Data
}

// plh36GrantUsed 查询指定旧分享令牌的核销次数与最近使用状态。
func plh36GrantUsed(t *testing.T, s *Server, id string) (int, bool) {
	t.Helper()
	for _, row := range plh36ListGrants(t, s) {
		if row.ID == id {
			raw := strings.TrimSpace(string(row.LastUsedAt))
			return row.Used, raw != "" && raw != "null" && raw != "0"
		}
	}
	t.Fatalf("令牌列表缺少 %q", id)
	return 0, false
}

// plh36AssertRejectedPublic 断言公开非法请求被拒绝且不泄露节点或密钥。
func plh36AssertRejectedPublic(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusBadRequest && w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("公开非法请求 status=%d want=400/422 body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, marker := range []string{"alpha", "trojan://", "evil.example", managerTestKey, altKey} {
		if strings.Contains(body, marker) {
			t.Fatalf("公开非法响应泄露 %q: %s", marker, body)
		}
	}
}

// plh36AssertMethodRejected 断言公开个人链接仅允许 GET。
func plh36AssertMethodRejected(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("公开个人链接非 GET status=%d want=404/405 body=%s", w.Code, w.Body.String())
	}
}

// TestPersonalLinks36AuthIsolation 覆盖主凭据/会话、受限凭据、旧域与跨源隔离及公开读取。
func TestPersonalLinks36AuthIsolation(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := plh36CreateSubscription(t, s, "plh36-auth-sub", plh36Node)
	plh36CreateCollection(t, s, "plh36-auth-col", []string{subID})
	subBody := scopedJSONBody(t, map[string]any{"type": "sub", "resource": subID})
	colBody := scopedJSONBody(t, map[string]any{"type": "col", "resource": "plh36-auth-col"})

	subPath := plh36PathFromResponse(t, scopedDo(t, s, http.MethodPost, "/api/v1/personal-links", managerTestKey, "", "https://"+adminSite, subBody, nil))
	colPath := plh36PathFromResponse(t, scopedDo(t, s, http.MethodPost, "/api/v1/personal-links", managerTestKey, "", "https://"+adminSite, colBody, nil))
	if subPath == colPath {
		t.Fatalf("不同资源不可共享个人链接: %q", subPath)
	}

	_, cookie := sessionLogin(t, s, managerTestKey, true)
	if cookie == nil {
		t.Fatal("主会话 Cookie 缺失")
	}
	if got := plh36PathFromResponse(t, scopedDo(t, s, http.MethodPost, "/api/v1/personal-links", "", cookie.Value, "https://"+adminSite, subBody, nil)); got != subPath {
		t.Fatalf("主会话复制应返回相同链接 got=%q want=%q", got, subPath)
	}

	for _, tc := range []struct {
		name   string
		bearer string
		origin string
		body   string
		want   int
	}{
		{name: "anonymous", bearer: "", origin: "https://" + adminSite, body: subBody, want: http.StatusUnauthorized},
		{name: "legacy_backend_key", bearer: altKey, origin: "https://" + adminSite, body: subBody, want: http.StatusUnauthorized},
		{name: "cross_origin", bearer: managerTestKey, origin: "https://evil.example", body: subBody, want: http.StatusForbidden},
	} {
		w := scopedDo(t, s, http.MethodPost, "/api/v1/personal-links", tc.bearer, "", tc.origin, tc.body, nil)
		if w.Code != tc.want {
			t.Fatalf("%s status=%d want=%d body=%s", tc.name, w.Code, tc.want, w.Body.String())
		}
	}

	autoTok := scopedIssue(t, s, managerTestKey, nil, `{"name":"plh36-auto","kind":"subscriptions","resourceId":"`+subID+`","permission":"write","days":5}`)
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		w := scopedDo(t, s, method, "/api/v1/personal-links", autoTok.Token, "", "https://"+adminSite, subBody, nil)
		if w.Code != http.StatusForbidden {
			t.Fatalf("自动化令牌 %s 个人链接 status=%d want=403 body=%s", method, w.Code, w.Body.String())
		}
	}

	for _, host := range []string{subSite, hubSite, "unknown.example"} {
		w := shortRequest(t, s, host, http.MethodPost, "/api/v1/personal-links", managerTestKey, subBody)
		if w.Code != http.StatusNotFound {
			t.Fatalf("非管理域 %s 写入个人链接 status=%d want=404 body=%s", host, w.Code, w.Body.String())
		}
	}

	adminGet := shortRequest(t, s, adminSite, http.MethodGet, subPath, "", "")
	if adminGet.Code != http.StatusOK || !strings.Contains(adminGet.Body.String(), "alpha") {
		t.Fatalf("公开个人链接读取失败 status=%d body=%s", adminGet.Code, adminGet.Body.String())
	}
	legacyGet := shortRequest(t, s, subSite, http.MethodGet, subPath, "", "")
	if legacyGet.Code != http.StatusOK || legacyGet.Body.String() != adminGet.Body.String() {
		t.Fatalf("旧域公开个人链接应可用且一致 status=%d body=%s", legacyGet.Code, legacyGet.Body.String())
	}
	if w := shortRequest(t, s, hubSite, http.MethodGet, subPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("Hub 域不得开放个人链接 status=%d", w.Code)
	}
	wrongToken := subPath[:len(subPath)-1] + "A"
	if strings.HasSuffix(subPath, "A") {
		wrongToken = subPath[:len(subPath)-1] + "B"
	}
	if w := shortRequest(t, s, adminSite, http.MethodGet, wrongToken, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("错误令牌 status=%d want=404", w.Code)
	}
	if again := plh36Ensure(t, s, "sub", subID); again != subPath {
		t.Fatalf("拒绝请求后重复复制链接变化 got=%q want=%q", again, subPath)
	}
	if colAgain := plh36Ensure(t, s, "col", "plh36-auth-col"); colAgain != colPath {
		t.Fatalf("组合链接重复复制变化 got=%q want=%q", colAgain, colPath)
	}
}

// TestPersonalLinks36StableConcurrent 验证重复复制与并发复制返回相同个人链接。
func TestPersonalLinks36StableConcurrent(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := plh36CreateSubscription(t, s, "plh36-stable-sub", plh36Node)
	body := scopedJSONBody(t, map[string]any{"type": "sub", "resource": subID})
	base := plh36Ensure(t, s, "sub", subID)

	for i := 0; i < 3; i++ {
		if got := plh36Ensure(t, s, "sub", subID); got != base {
			t.Fatalf("第 %d 次重复复制变化 got=%q want=%q", i+1, got, base)
		}
	}

	type result struct {
		status int
		path   string
		err    string
	}
	const workers = 16
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/personal-links", strings.NewReader(body))
			req.Host = adminSite
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+managerTestKey)
			req.Header.Set("Origin", "https://"+adminSite)
			req.Header.Set("X-Forwarded-Proto", "https")
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				results <- result{status: rec.Code, err: err.Error()}
				return
			}
			path, _ := payload["path"].(string)
			results <- result{status: rec.Code, path: path}
		}()
	}
	wg.Wait()
	close(results)
	for r := range results {
		if r.err != "" || r.status != http.StatusOK || r.path != base {
			t.Fatalf("并发复制不一致 status=%d path=%q err=%q want=%q", r.status, r.path, r.err, base)
		}
	}
}

// TestPersonalLinks36RestartAndGrantIndependent 验证重启链接不变且与旧限次分享完全独立。
func TestPersonalLinks36RestartAndGrantIndependent(t *testing.T) {
	cfg := managerConfig(t)
	s := openApp(t, cfg)
	subName := "plh36-grant-sub"
	subID := plh36CreateSubscription(t, s, subName, plh36Node)
	colName := "plh36-grant-col"
	plh36CreateCollection(t, s, colName, []string{subID})
	subPath := plh36Ensure(t, s, "sub", subID)
	colPath := plh36Ensure(t, s, "col", colName)

	issued := plh36IssueGrant(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": subName, "count": 2, "target": "clash", "format": "nodes",
	}))
	personalClash := subPath + "?target=clash&format=nodes"
	for i := 0; i < 3; i++ {
		w := shortRequest(t, s, adminSite, http.MethodGet, personalClash, "", "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "alpha") {
			t.Fatalf("个人链接第 %d 次读取 status=%d body=%s", i+1, w.Code, w.Body.String())
		}
	}
	if used, last := plh36GrantUsed(t, s, issued.Data.ID); used != 0 || last {
		t.Fatalf("个人链接读取影响了旧限次令牌 used=%d last=%v", used, last)
	}

	first := shortRequest(t, s, adminSite, http.MethodGet, issued.Data.Path, "", "")
	second := shortRequest(t, s, adminSite, http.MethodGet, issued.Data.Path, "", "")
	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("旧限次分享未按次数可用 status=%d/%d", first.Code, second.Code)
	}
	exhausted := shortRequest(t, s, adminSite, http.MethodGet, issued.Data.Path, "", "")
	if exhausted.Code != http.StatusNotFound {
		t.Fatalf("旧限次分享用尽 status=%d want=404", exhausted.Code)
	}
	if used, last := plh36GrantUsed(t, s, issued.Data.ID); used != 2 || !last {
		t.Fatalf("旧限次令牌核销状态 used=%d last=%v want used=2 last=true", used, last)
	}
	if rows := plh36ListGrants(t, s); len(rows) != 1 {
		t.Fatalf("个人链接不得写入旧令牌列表 rows=%d", len(rows))
	}
	if still := shortRequest(t, s, adminSite, http.MethodGet, personalClash, "", ""); still.Code != http.StatusOK || still.Body.String() != first.Body.String() {
		t.Fatalf("旧分享耗尽后个人链接应仍可用且内容一致 status=%d body=%s", still.Code, still.Body.String())
	}

	s.Shutdown(context.Background())
	s = openApp(t, cfg)
	if got := plh36Ensure(t, s, "sub", subID); got != subPath {
		t.Fatalf("重启后订阅个人链接变化 got=%q want=%q", got, subPath)
	}
	if got := plh36Ensure(t, s, "col", colName); got != colPath {
		t.Fatalf("重启后组合个人链接变化 got=%q want=%q", got, colPath)
	}
	for _, path := range []string{subPath, colPath} {
		w := shortRequest(t, s, adminSite, http.MethodGet, path, "", "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "alpha") {
			t.Fatalf("重启后个人链接读取失败 path=%q status=%d body=%s", path, w.Code, w.Body.String())
		}
	}
	if used, last := plh36GrantUsed(t, s, issued.Data.ID); used != 2 || !last {
		t.Fatalf("重启后旧令牌核销状态变化 used=%d last=%v", used, last)
	}
	if w := shortRequest(t, s, adminSite, http.MethodGet, issued.Data.Path, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("重启后旧限次分享仍应耗尽 status=%d want=404", w.Code)
	}
}

// TestPersonalLinks36PublicRejectionAndRevoke 验证公开参数白名单、非 GET 拒绝、撤销与重新签发。
func TestPersonalLinks36PublicRejectionAndRevoke(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := plh36CreateSubscription(t, s, "plh36-public-sub", plh36Node)
	plh36CreateCollection(t, s, "plh36-public-col", []string{subID})
	subPath := plh36Ensure(t, s, "sub", subID)
	colPath := plh36Ensure(t, s, "col", "plh36-public-col")

	baseline := shortRequest(t, s, adminSite, http.MethodGet, subPath, "", "")
	if baseline.Code != http.StatusOK {
		t.Fatalf("个人链接基线读取失败 status=%d body=%s", baseline.Code, baseline.Body.String())
	}
	badQueries := []string{
		"?refresh=true",
		"?noCache=true",
		"?check=1",
		"?token=other",
		"?name=other",
		"?url=" + url.QueryEscape("http://evil.example"),
		"?content=evil",
		"?%24options=%7B%7D",
		"?foo=bar",
		"?format=profile",
		"?target=clash&format=profile",
		"?target=clash&format=yaml",
		"?target=bogus&format=nodes",
	}
	for _, query := range badQueries {
		plh36AssertRejectedPublic(t, shortRequest(t, s, adminSite, http.MethodGet, subPath+query, "", ""))
		plh36AssertRejectedPublic(t, shortRequest(t, s, adminSite, http.MethodGet, colPath+query, "", ""))
	}
	allowed := shortRequest(t, s, adminSite, http.MethodGet, subPath+"?target=clash&format=nodes", "", "")
	if allowed.Code != http.StatusOK || allowed.Body.String() != baseline.Body.String() {
		t.Fatalf("合法 nodes 参数应返回基线内容 status=%d body=%s", allowed.Code, allowed.Body.String())
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodHead} {
		plh36AssertMethodRejected(t, shortRequest(t, s, adminSite, method, subPath, "", ""))
	}
	if still := shortRequest(t, s, adminSite, http.MethodGet, subPath, "", ""); still.Code != http.StatusOK || still.Body.String() != baseline.Body.String() {
		t.Fatalf("非法公开请求后基线发生变化 status=%d body=%s", still.Code, still.Body.String())
	}

	plh36DeleteLink(t, s, "sub", subID)
	if w := shortRequest(t, s, adminSite, http.MethodGet, subPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("撤销后旧个人链接 status=%d want=404", w.Code)
	}
	if w := shortRequest(t, s, adminSite, http.MethodGet, colPath, "", ""); w.Code != http.StatusOK {
		t.Fatalf("撤销订阅链接不应影响组合链接 status=%d body=%s", w.Code, w.Body.String())
	}
	reissued := plh36Ensure(t, s, "sub", subID)
	if reissued == subPath {
		t.Fatalf("撤销后重新签发不得复用旧地址 %q", reissued)
	}
	if w := shortRequest(t, s, adminSite, http.MethodGet, reissued, "", ""); w.Code != http.StatusOK || w.Body.String() != baseline.Body.String() {
		t.Fatalf("重新签发后读取失败 status=%d body=%s", w.Code, w.Body.String())
	}
	plh36DeleteLink(t, s, "col", "plh36-public-col")
	if w := shortRequest(t, s, adminSite, http.MethodGet, colPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("撤销组合个人链接 status=%d want=404", w.Code)
	}
}

// TestPersonalLinks36CollectionRebuildNoInherit 验证删除并重建同名组合不会继承旧个人链接。
func TestPersonalLinks36CollectionRebuildNoInherit(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := plh36CreateSubscription(t, s, "plh36-rebuild-sub", plh36Node)
	name := "plh36-rebuild-col"
	plh36CreateCollection(t, s, name, []string{subID})
	oldPath := plh36Ensure(t, s, "col", name)
	if w := shortRequest(t, s, adminSite, http.MethodGet, oldPath, "", ""); w.Code != http.StatusOK {
		t.Fatalf("删除前个人链接 status=%d body=%s", w.Code, w.Body.String())
	}

	del := scopedDo(t, s, http.MethodDelete, "/api/v1/collection/"+jsEncodeURIComponent(name), managerTestKey, "", "https://"+adminSite, "", nil)
	if del.Code != http.StatusOK {
		t.Fatalf("删除组合 status=%d body=%s", del.Code, del.Body.String())
	}
	plh36CreateCollection(t, s, name, []string{subID})
	if w := shortRequest(t, s, adminSite, http.MethodGet, oldPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("重建同名组合后旧链接不得继承 status=%d want=404 body=%s", w.Code, w.Body.String())
	}
	newPath := plh36Ensure(t, s, "col", name)
	if newPath == oldPath {
		t.Fatalf("重建同名组合后重新签发不得复用旧地址 %q", newPath)
	}
	mgmt := scopedDo(t, s, http.MethodGet, "/api/v1/download/collection/"+jsEncodeURIComponent(name)+"?target=clash&format=nodes", managerTestKey, "", "", "", nil)
	personal := shortRequest(t, s, adminSite, http.MethodGet, newPath+"?target=clash&format=nodes", "", "")
	if mgmt.Code != http.StatusOK || personal.Code != http.StatusOK || mgmt.Body.String() != personal.Body.String() {
		t.Fatalf("重建后新链接内容与管理导出不一致 mgmt=%d personal=%d", mgmt.Code, personal.Code)
	}
}
