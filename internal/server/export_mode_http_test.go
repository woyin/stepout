package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// mode32 测试使用的合成节点正文与模板；全部为本地假数据，不含真实凭据。
const (
	mode32NodeAlpha           = "trojan://secretpass@a.example:443#alpha"
	mode32NodeBeta            = "trojan://secretpass@b.example:443#beta"
	mode32FullTemplate        = "mixed-port: 7890\nmode: rule\nrules:\n  - MATCH,DIRECT\n"
	mode32ProxiesOnlyTemplate = "proxies: []\n"
	mode32FileTemplate        = "mixed-port: 17890\nmode: rule\nrules:\n  - MATCH,DIRECT\n"
)

var (
	mode32SafeCode = regexp.MustCompile(`^[a-z][a-z0-9_]{2,63}$`)
	mode32Secrets  = []string{"alpha", "a.example", "secretpass", "mixed-port", managerTestKey}
)

// mode32Do 发送带主机、User-Agent、Bearer、来源头与额外头部的真实 HTTP 请求。
func mode32Do(t *testing.T, s *Server, host, method, path, bearer, ua, origin string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Host = host
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Forwarded-Proto", "https")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// mode32Get 以主管理密钥发起管理域 GET 请求并附带可选 UA。
func mode32Get(t *testing.T, s *Server, path, ua string) *httptest.ResponseRecorder {
	t.Helper()
	return mode32Do(t, s, adminSite, http.MethodGet, path, managerTestKey, ua, "", nil)
}

// mode32CreateSub 创建本地订阅资源并返回资源 ID，可选内联模板或模板文件引用。
func mode32CreateSub(t *testing.T, s *Server, name, content, template, templateFileID string) string {
	t.Helper()
	bodyMap := map[string]any{"name": name, "source": "local", "content": content}
	if template != "" {
		bodyMap["template"] = template
	}
	if templateFileID != "" {
		bodyMap["templateFileId"] = templateFileID
	}
	w := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "", scopedJSONBody(t, bodyMap), nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create subscription %q status=%d body=%s", name, w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("create subscription %q body=%s", name, w.Body.String())
	}
	return out.ID
}

// mode32CreateCol 创建组合订阅资源。
func mode32CreateCol(t *testing.T, s *Server, name string, subs []string) {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"name": name, "subscriptions": subs})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/collections", managerTestKey, "", "", body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create collection %q status=%d body=%s", name, w.Code, w.Body.String())
	}
}

// mode32Query 构造包含非空 target、format 与可选 check=1 的查询串。
func mode32Query(target, format string, check bool) string {
	q := url.Values{}
	if target != "" {
		q.Set("target", target)
	}
	if format != "" {
		q.Set("format", format)
	}
	if check {
		q.Set("check", "1")
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// mode32SubExportPath 返回订阅管理导出或检查路径。
func mode32SubExportPath(id, target, format string, check bool) string {
	return "/api/v1/subscriptions/" + id + "/export" + mode32Query(target, format, check)
}

// mode32ColDownloadPath 返回组合管理下载或检查路径，名称按浏览器 encodeURIComponent 编码。
func mode32ColDownloadPath(name, target, format string, check bool) string {
	return "/api/v1/download/collection/" + jsEncodeURIComponent(name) + mode32Query(target, format, check)
}

// mode32HasHan 判断文本是否包含中文提示字符。
func mode32HasHan(text string) bool {
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// mode32AssertNoSecret 断言响应正文不包含任何合成凭据或节点敏感信息。
func mode32AssertNoSecret(t *testing.T, body string, secrets []string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(body, secret) {
			t.Fatalf("response leaked %q: %s", secret, body)
		}
	}
}

// mode32AssertMarkers 断言正文包含必需标记且不包含禁止标记。
func mode32AssertMarkers(t *testing.T, body string, contain, absent []string) {
	t.Helper()
	for _, marker := range contain {
		if !strings.Contains(body, marker) {
			t.Fatalf("body missing %q: %.500s", marker, body)
		}
	}
	for _, marker := range absent {
		if strings.Contains(body, marker) {
			t.Fatalf("body unexpectedly contains %q: %.500s", marker, body)
		}
	}
}

// mode32BodyForAssert 在需要时按标准 Base64 解码响应正文。
func mode32BodyForAssert(t *testing.T, body string, decodeB64 bool) string {
	t.Helper()
	if !decodeB64 {
		return body
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
	if err != nil {
		t.Fatalf("base64 decode failed: %v body=%.200s", err, body)
	}
	return string(decoded)
}

// mode32ExportCase 描述单个导出矩阵断言。
type mode32ExportCase struct {
	name      string
	target    string
	format    string
	status    int
	contain   []string
	absent    []string
	decodeB64 bool
}

// mode32AssertExport 执行管理导出请求并校验状态、标记与错误脱敏。
func mode32AssertExport(t *testing.T, s *Server, path string, tc mode32ExportCase) {
	t.Helper()
	w := mode32Get(t, s, path, "")
	mode32AssertExportResponse(t, w, tc)
}

// mode32AssertExportResponse 校验导出响应状态、正文标记及错误不泄露凭据。
func mode32AssertExportResponse(t *testing.T, w *httptest.ResponseRecorder, tc mode32ExportCase) {
	t.Helper()
	if w.Code != tc.status {
		t.Fatalf("status=%d want=%d body=%.500s", w.Code, tc.status, w.Body.String())
	}
	if tc.status != http.StatusOK {
		mode32AssertNoSecret(t, w.Body.String(), mode32Secrets)
		return
	}
	body := mode32BodyForAssert(t, w.Body.String(), tc.decodeB64)
	mode32AssertMarkers(t, body, tc.contain, tc.absent)
}

// mode32AssertCheckSuccess 校验裸 JSON 兼容检查成功响应。
func mode32AssertCheckSuccess(t *testing.T, w *httptest.ResponseRecorder, wantTarget, wantFormat string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("check status=%d want=200 body=%.500s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("check content-type=%q", w.Header().Get("Content-Type"))
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("check body is not JSON: %v body=%.500s", err, w.Body.String())
	}
	if _, wrapped := payload["status"]; wrapped {
		t.Fatalf("check response must be bare JSON without status wrapper: %s", w.Body.String())
	}
	ok, _ := payload["ok"].(bool)
	target, _ := payload["target"].(string)
	format, _ := payload["format"].(string)
	if !ok || target != wantTarget || format != wantFormat {
		t.Fatalf("check payload=%v want target=%q format=%q ok=true", payload, wantTarget, wantFormat)
	}
}

// mode32AssertCheckError 校验裸 JSON 兼容检查失败响应与安全分类。
func mode32AssertCheckError(t *testing.T, w *httptest.ResponseRecorder, wantCode string) {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("check error status=%d want=422 body=%.500s", w.Code, w.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("check error not JSON: %v body=%.500s", err, w.Body.String())
	}
	mode32AssertCheckErrorFields(t, payload, wantCode, w.Body.String())
	mode32AssertNoSecret(t, w.Body.String(), mode32Secrets)
}

// mode32AssertCheckErrorFields 校验检查错误 JSON 的裸结构、安全分类与中文提示。
func mode32AssertCheckErrorFields(t *testing.T, payload map[string]any, wantCode, body string) {
	t.Helper()
	if _, wrapped := payload["status"]; wrapped {
		t.Fatalf("check error must be bare JSON: %s", body)
	}
	ok, present := payload["ok"].(bool)
	if !present || ok {
		t.Fatalf("check error ok must be false: %s", body)
	}
	code, _ := payload["code"].(string)
	if !mode32SafeCode.MatchString(code) {
		t.Fatalf("check error code %q is not a safe classification: %s", code, body)
	}
	if wantCode != "" && code != wantCode {
		t.Fatalf("check error code=%q want=%q body=%s", code, wantCode, body)
	}
	message, _ := payload["message"].(string)
	if !mode32HasHan(message) {
		t.Fatalf("check error message must be safe Chinese hint: %q", message)
	}
}

// mode32GrantState 读取授权条目的已核销次数与最近使用时间。
func mode32GrantState(t *testing.T, s *Server, id string) (int, bool) {
	t.Helper()
	w := shortRequest(t, s, adminSite, http.MethodGet, "/api/v1/tokens", managerTestKey, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list tokens status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Data []struct {
			ID         string          `json:"id"`
			Used       int             `json:"used"`
			LastUsedAt json.RawMessage `json:"lastUsedAt"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode tokens: %v body=%s", err, w.Body.String())
	}
	for _, item := range out.Data {
		if item.ID == id {
			raw := strings.TrimSpace(string(item.LastUsedAt))
			return item.Used, raw != "" && raw != "null" && raw != "0"
		}
	}
	t.Fatalf("grant %q not found in list", id)
	return 0, false
}

// mode32AssertGrantState 断言授权核销次数与最近使用时间状态。
func mode32AssertGrantState(t *testing.T, s *Server, id string, wantUsed int, wantUsedAt bool) {
	t.Helper()
	used, hasLast := mode32GrantState(t, s, id)
	if used != wantUsed || hasLast != wantUsedAt {
		t.Fatalf("grant %s used=%d hasLast=%v want used=%d hasLast=%v", id, used, hasLast, wantUsed, wantUsedAt)
	}
}

// mode32AssertShareCheckRejected 断言分享链接不接受 check=1 且不返回检查成功 JSON。
func mode32AssertShareCheckRejected(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusBadRequest && w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("share with check status=%d want 400/422 body=%.300s", w.Code, w.Body.String())
	}
	compact := strings.ReplaceAll(w.Body.String(), " ", "")
	if strings.Contains(compact, `"ok":true`) {
		t.Fatalf("share must not answer check JSON: %s", w.Body.String())
	}
}

// TestExportMode32SubscriptionTargetsMatrix 覆盖订阅管理导出的目标与格式矩阵。
func TestExportMode32SubscriptionTargetsMatrix(t *testing.T) {
	s := openApp(t, managerConfig(t))
	id := mode32CreateSub(t, s, "m32-sub", mode32NodeAlpha, "", "")
	cases := []mode32ExportCase{
		{name: "default_legacy", status: 200, contain: []string{"proxies:", "alpha"}, absent: []string{"mixed-port:", "[General]"}},
		{name: "clash_nodes", target: "clash", format: "nodes", status: 200, contain: []string{"proxies:", "alpha"}, absent: []string{"mixed-port:"}},
		{name: "mihomo_nodes", target: "mihomo", format: "nodes", status: 200, contain: []string{"proxies:", "alpha"}},
		{name: "stash_nodes", target: "stash", format: "nodes", status: 200, contain: []string{"proxies:", "alpha"}},
		{name: "surge_nodes", target: "surge", format: "nodes", status: 200, contain: []string{"alpha = trojan"}, absent: []string{"[Proxy]", "[General]", "[Rule]"}},
		{name: "loon_nodes", target: "loon", format: "nodes", status: 200, contain: []string{"[Proxy]", "alpha"}, absent: []string{"[General]", "[Rule]"}},
		{name: "shadowrocket_nodes_b64", target: "shadowrocket", format: "nodes", status: 200, contain: []string{"trojan://", "alpha"}, absent: []string{"proxies:"}, decodeB64: true},
		{name: "egern_nodes", target: "egern", format: "nodes", status: 200, contain: []string{"proxies:", "alpha"}},
		{name: "uri_nodes", target: "uri", format: "nodes", status: 200, contain: []string{"trojan://", "alpha"}, absent: []string{"proxies:"}},
		{name: "base64_nodes", target: "base64", format: "nodes", status: 200, contain: []string{"trojan://", "alpha"}, absent: []string{"proxies:"}, decodeB64: true},
		{name: "surge_profile_default", target: "surge", format: "profile", status: 200, contain: []string{"[General]", "[Proxy]", "alpha"}},
		{name: "loon_profile_unsupported", target: "loon", format: "profile", status: 422},
		{name: "uri_profile_unsupported", target: "uri", format: "profile", status: 422},
		{name: "base64_profile_unsupported", target: "base64", format: "profile", status: 422},
		{name: "shadowrocket_profile_unsupported", target: "shadowrocket", format: "profile", status: 422},
		{name: "egern_profile_unsupported", target: "egern", format: "profile", status: 422},
		{name: "clash_profile_no_template", target: "clash", format: "profile", status: 422},
		{name: "mihomo_profile_no_template", target: "mihomo", format: "profile", status: 422},
		{name: "stash_profile_no_template", target: "stash", format: "profile", status: 422},
		{name: "unknown_target", target: "bogus", format: "nodes", status: 400},
		{name: "invalid_format", target: "clash", format: "yaml", status: 400},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			mode32AssertExport(t, s, mode32SubExportPath(id, tc.target, tc.format, false), tc)
		})
	}
}

// TestExportMode32AutoUAAndCheck 覆盖 target=auto 的 UA 识别、仅 nodes 限制与管理兼容检查。
func TestExportMode32AutoUAAndCheck(t *testing.T) {
	s := openApp(t, managerConfig(t))
	id := mode32CreateSub(t, s, "m32-auto", mode32NodeAlpha, "", "")
	cases := []struct {
		name    string
		ua      string
		target  string
		contain []string
		absent  []string
		b64     bool
	}{
		{name: "surge", ua: "Surge iOS/3500", target: "surge", contain: []string{"alpha = trojan"}, absent: []string{"[Proxy]"}},
		{name: "mihomo", ua: "mihomo/1.18.0", target: "mihomo", contain: []string{"proxies:", "alpha"}},
		{name: "shadowrocket", ua: "Shadowrocket/2000", target: "shadowrocket", contain: []string{"trojan://", "alpha"}, b64: true},
		{name: "egern", ua: "Egern/1.0", target: "egern", contain: []string{"proxies:", "alpha"}},
		{name: "loon", ua: "Loon/2.1.0", target: "loon", contain: []string{"[Proxy]", "alpha"}},
		{name: "unknown_curl", ua: "curl/8.0", target: "clash", contain: []string{"proxies:", "alpha"}},
		{name: "unknown_empty", ua: "", target: "clash", contain: []string{"proxies:", "alpha"}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name+"_export", func(t *testing.T) {
			w := mode32Get(t, s, mode32SubExportPath(id, "auto", "nodes", false), tc.ua)
			mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: tc.contain, absent: tc.absent, decodeB64: tc.b64})
		})
		t.Run(tc.name+"_check", func(t *testing.T) {
			w := mode32Get(t, s, mode32SubExportPath(id, "auto", "nodes", true), tc.ua)
			mode32AssertCheckSuccess(t, w, tc.target, "nodes")
		})
	}
	t.Run("auto_profile_export_rejected", func(t *testing.T) {
		mode32AssertExport(t, s, mode32SubExportPath(id, "auto", "profile", false), mode32ExportCase{status: 422})
	})
	t.Run("auto_profile_check_rejected", func(t *testing.T) {
		w := mode32Get(t, s, mode32SubExportPath(id, "auto", "profile", true), "Surge iOS/3500")
		mode32AssertCheckError(t, w, "")
	})
	t.Run("explicit_targets_check", func(t *testing.T) {
		w := mode32Get(t, s, mode32SubExportPath(id, "base64", "nodes", true), "")
		mode32AssertCheckSuccess(t, w, "base64", "nodes")
		w = mode32Get(t, s, mode32SubExportPath(id, "surge", "profile", true), "")
		mode32AssertCheckSuccess(t, w, "surge", "profile")
		w = mode32Get(t, s, mode32SubExportPath(id, "mihomo", "nodes", true), "")
		mode32AssertCheckSuccess(t, w, "mihomo", "nodes")
	})
}

// TestExportMode32TemplateProfileAndNodes 覆盖模板、profile 支持矩阵与 nodes 忽略模板。
func TestExportMode32TemplateProfileAndNodes(t *testing.T) {
	s := openApp(t, managerConfig(t))
	fullID := mode32CreateSub(t, s, "m32-full-tpl", mode32NodeAlpha, mode32FullTemplate, "")
	for _, target := range []string{"clash", "mihomo", "stash"} {
		target := target
		t.Run(target+"_profile_with_template", func(t *testing.T) {
			w := mode32Get(t, s, mode32SubExportPath(fullID, target, "profile", false), "")
			mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: []string{"mixed-port: 7890", "proxies:", "alpha"}})
			check := mode32Get(t, s, mode32SubExportPath(fullID, target, "profile", true), "")
			mode32AssertCheckSuccess(t, check, target, "profile")
		})
		t.Run(target+"_nodes_ignores_template", func(t *testing.T) {
			w := mode32Get(t, s, mode32SubExportPath(fullID, target, "nodes", false), "")
			mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: []string{"proxies:", "alpha"}, absent: []string{"mixed-port:"}})
			check := mode32Get(t, s, mode32SubExportPath(fullID, target, "nodes", true), "")
			mode32AssertCheckSuccess(t, check, target, "nodes")
		})
	}
	t.Run("clash_profile_missing_template_explicit", func(t *testing.T) {
		id := mode32CreateSub(t, s, "m32-no-tpl", mode32NodeAlpha, "", "")
		w := mode32Get(t, s, mode32SubExportPath(id, "clash", "profile", true), "")
		mode32AssertCheckError(t, w, "template_required")
		mode32AssertExport(t, s, mode32SubExportPath(id, "clash", "profile", false), mode32ExportCase{status: 422})
	})
	t.Run("clash_profile_proxies_only_template_explicit", func(t *testing.T) {
		id := mode32CreateSub(t, s, "m32-proxies-tpl", mode32NodeAlpha, mode32ProxiesOnlyTemplate, "")
		w := mode32Get(t, s, mode32SubExportPath(id, "clash", "profile", true), "")
		mode32AssertCheckError(t, w, "template_required")
		mode32AssertExport(t, s, mode32SubExportPath(id, "clash", "profile", false), mode32ExportCase{status: 422})
	})
	for _, target := range []string{"loon", "uri", "base64", "shadowrocket", "egern"} {
		target := target
		t.Run(target+"_profile_unsupported_explicit", func(t *testing.T) {
			w := mode32Get(t, s, mode32SubExportPath(fullID, target, "profile", true), "")
			mode32AssertCheckError(t, w, "profile_unsupported")
			mode32AssertExport(t, s, mode32SubExportPath(fullID, target, "profile", false), mode32ExportCase{status: 422})
		})
	}
	t.Run("template_file_profile_and_nodes", func(t *testing.T) {
		fileID := scopedCreateFileWithContent(t, s, "m32-tpl-file", mode32FileTemplate)
		id := mode32CreateSub(t, s, "m32-file-tpl", mode32NodeAlpha, "", fileID)
		w := mode32Get(t, s, mode32SubExportPath(id, "mihomo", "profile", false), "")
		mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: []string{"17890", "alpha"}, absent: []string{"proxies: []"}})
		check := mode32Get(t, s, mode32SubExportPath(id, "mihomo", "profile", true), "")
		mode32AssertCheckSuccess(t, check, "mihomo", "profile")
		nodes := mode32Get(t, s, mode32SubExportPath(id, "mihomo", "nodes", false), "")
		mode32AssertExportResponse(t, nodes, mode32ExportCase{status: 200, contain: []string{"proxies:", "alpha"}, absent: []string{"17890"}})
	})
}

// TestExportMode32CollectionSpecialNames 覆盖组合下载、检查、模板支持与特殊字符名称。
func TestExportMode32CollectionSpecialNames(t *testing.T) {
	s := openApp(t, managerConfig(t))
	alphaID := mode32CreateSub(t, s, "m32-alpha", mode32NodeAlpha, "", "")
	betaID := mode32CreateSub(t, s, "m32-beta", mode32NodeBeta, "", "")
	cols := []struct {
		name, sub, marker, absent string
	}{
		{name: "a/b", sub: alphaID, marker: "alpha", absent: "beta"},
		{name: "a", sub: betaID, marker: "beta", absent: "alpha"},
		{name: "100% + 空间 #?", sub: alphaID, marker: "alpha", absent: "beta"},
		{name: "目录/配置 + 中文", sub: betaID, marker: "beta", absent: "alpha"},
		{name: "lit%2F", sub: alphaID, marker: "alpha", absent: "beta"},
	}
	for _, col := range cols {
		mode32CreateCol(t, s, col.name, []string{col.sub})
	}
	for i, col := range cols {
		col := col
		t.Run("download_special_"+string(rune('0'+i)), func(t *testing.T) {
			w := mode32Get(t, s, mode32ColDownloadPath(col.name, "clash", "nodes", false), "")
			mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: []string{col.marker}, absent: []string{col.absent}})
		})
	}
	t.Run("collection_profile_matrix", func(t *testing.T) {
		w := mode32Get(t, s, mode32ColDownloadPath("a/b", "surge", "profile", false), "")
		mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: []string{"[General]", "[Proxy]", "alpha"}, absent: []string{"beta"}})
		mode32AssertExport(t, s, mode32ColDownloadPath("a/b", "clash", "profile", false), mode32ExportCase{status: 422})
		check := mode32Get(t, s, mode32ColDownloadPath("a/b", "surge", "profile", true), "")
		mode32AssertCheckSuccess(t, check, "surge", "profile")
		bad := mode32Get(t, s, mode32ColDownloadPath("a/b", "clash", "profile", true), "")
		mode32AssertCheckError(t, bad, "")
	})
	t.Run("collection_auto_ua_and_check", func(t *testing.T) {
		w := mode32Get(t, s, mode32ColDownloadPath("a/b", "auto", "nodes", false), "Loon/2.1.0")
		mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: []string{"[Proxy]", "alpha"}, absent: []string{"beta"}})
		check := mode32Get(t, s, mode32ColDownloadPath("a/b", "auto", "nodes", true), "Surge iOS/3500")
		mode32AssertCheckSuccess(t, check, "surge", "nodes")
	})
	t.Run("collection_named_and_alias_share", func(t *testing.T) {
		named := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
			"type": "col", "name": "a/b", "target": "surge", "format": "profile", "count": 1,
		}), http.StatusOK)
		if !strings.Contains(named.Data.Path, url.PathEscape("a/b")) {
			t.Fatalf("collection special name not escaped: %q", named.Data.Path)
		}
		w := exportGrantGet(t, s, named.Data.Path, http.StatusOK)
		mode32AssertMarkers(t, w.Body.String(), []string{"[General]", "[Proxy]", "alpha"}, []string{"beta"})
		exportGrantGet(t, s, named.Data.Path, http.StatusNotFound)
		alias := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
			"type": "col", "name": "100% + 空间 #?", "alias": "m32-col-alias",
			"target": "auto", "format": "nodes", "count": 1,
		}), http.StatusOK)
		exportGrantAssertPath(t, alias.Data.Path, "/share/s/m32-col-alias/"+alias.Data.Token, "", "auto", "nodes")
		req := mode32Do(t, s, adminSite, http.MethodGet, alias.Data.Path, "", "Loon/2.1.0", "", nil)
		if req.Code != http.StatusOK {
			t.Fatalf("collection alias share status=%d body=%s", req.Code, req.Body.String())
		}
		mode32AssertMarkers(t, req.Body.String(), []string{"[Proxy]", "alpha"}, []string{"beta"})
		second := mode32Do(t, s, adminSite, http.MethodGet, alias.Data.Path, "", "Loon/2.1.0", "", nil)
		if second.Code != http.StatusNotFound {
			t.Fatalf("collection alias exhausted status=%d want=404", second.Code)
		}
	})
}

// TestExportMode32LinksAndConsumption 覆盖原生 ID、命名、别名链接、核销与检查不核销。
func TestExportMode32LinksAndConsumption(t *testing.T) {
	s := openApp(t, managerConfig(t))
	id := mode32CreateSub(t, s, "m32-links", mode32NodeAlpha, "", "")
	named := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
		"type": "sub", "name": "m32-links", "count": 2, "target": "mihomo", "format": "nodes",
	}), http.StatusOK)
	exportGrantAssertPath(t, named.Data.Path, "/share/sub/m32-links", named.Data.Token, "mihomo", "nodes")
	mode32AssertGrantState(t, s, named.Data.ID, 0, false)
	t.Run("management_check_and_export_do_not_consume", func(t *testing.T) {
		w := mode32Get(t, s, mode32SubExportPath(id, "mihomo", "nodes", false), "")
		mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: []string{"proxies:", "alpha"}})
		check := mode32Get(t, s, mode32SubExportPath(id, "mihomo", "nodes", true), "")
		mode32AssertCheckSuccess(t, check, "mihomo", "nodes")
		mode32AssertGrantState(t, s, named.Data.ID, 0, false)
	})
	t.Run("named_share_consumes_exactly_count", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			w := mode32Do(t, s, adminSite, http.MethodGet, named.Data.Path, "", "", "", nil)
			if w.Code != http.StatusOK {
				t.Fatalf("named share round %d status=%d body=%s", i, w.Code, w.Body.String())
			}
			mode32AssertMarkers(t, w.Body.String(), []string{"proxies:", "alpha"}, nil)
			mode32AssertGrantState(t, s, named.Data.ID, i+1, true)
		}
		exhausted := mode32Do(t, s, adminSite, http.MethodGet, named.Data.Path, "", "", "", nil)
		if exhausted.Code != http.StatusNotFound {
			t.Fatalf("named share exhausted status=%d want=404", exhausted.Code)
		}
	})
	t.Run("alias_share_rejects_check_without_burning", func(t *testing.T) {
		alias := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
			"type": "sub", "name": "m32-links", "count": 1, "alias": "m32-alias",
			"target": "base64", "format": "nodes",
		}), http.StatusOK)
		exportGrantAssertPath(t, alias.Data.Path, "/share/s/m32-alias/"+alias.Data.Token, "", "base64", "nodes")
		rejected := mode32Do(t, s, adminSite, http.MethodGet, alias.Data.Path+"&check=1", "", "", "", nil)
		mode32AssertShareCheckRejected(t, rejected)
		ok := mode32Do(t, s, adminSite, http.MethodGet, alias.Data.Path, "", "", "", nil)
		if ok.Code != http.StatusOK {
			t.Fatalf("alias share after rejected check status=%d body=%s", ok.Code, ok.Body.String())
		}
		mode32AssertMarkers(t, mode32BodyForAssert(t, ok.Body.String(), true), []string{"trojan://", "alpha"}, []string{"proxies:"})
		mode32AssertGrantState(t, s, alias.Data.ID, 1, true)
		after := mode32Do(t, s, adminSite, http.MethodGet, alias.Data.Path, "", "", "", nil)
		if after.Code != http.StatusNotFound {
			t.Fatalf("alias share exhausted status=%d want=404", after.Code)
		}
	})
	t.Run("native_id_share_target_format_check_and_old_default", func(t *testing.T) {
		share := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions/"+id+"/share", managerTestKey, "", "", "{}", nil)
		if share.Code != http.StatusOK {
			t.Fatalf("create id share status=%d body=%s", share.Code, share.Body.String())
		}
		var shareOut struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(share.Body.Bytes(), &shareOut); err != nil || !strings.HasPrefix(shareOut.Path, "/share/subscriptions/"+id+"/") {
			t.Fatalf("id share body=%s", share.Body.String())
		}
		w := mode32Do(t, s, adminSite, http.MethodGet, shareOut.Path+"?target=surge&format=nodes", "", "", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("id share target format status=%d body=%s", w.Code, w.Body.String())
		}
		mode32AssertMarkers(t, w.Body.String(), []string{"alpha = trojan"}, []string{"[Proxy]"})
		bad := mode32Do(t, s, adminSite, http.MethodGet, shareOut.Path+"?target=clash&format=profile", "", "", "", nil)
		mode32AssertExportResponse(t, bad, mode32ExportCase{status: 422})
		rejected := mode32Do(t, s, adminSite, http.MethodGet, shareOut.Path+"?check=1", "", "", "", nil)
		mode32AssertShareCheckRejected(t, rejected)
		old := mode32Do(t, s, adminSite, http.MethodGet, shareOut.Path, "", "", "", nil)
		if old.Code != http.StatusOK {
			t.Fatalf("id share old default status=%d body=%s", old.Code, old.Body.String())
		}
		mode32AssertMarkers(t, old.Body.String(), []string{"proxies:", "alpha"}, nil)
	})
	t.Run("named_share_special_subscription_name", func(t *testing.T) {
		name := "m32/名 %+"
		mode32CreateSub(t, s, name, mode32NodeAlpha, "", "")
		res := exportGrantIssue(t, s, scopedJSONBody(t, map[string]any{
			"type": "sub", "name": name, "count": 1, "target": "loon", "format": "nodes",
		}), http.StatusOK)
		if !strings.Contains(res.Data.Path, url.PathEscape(name)) {
			t.Fatalf("special subscription name not escaped: %q", res.Data.Path)
		}
		w := exportGrantGet(t, s, res.Data.Path, http.StatusOK)
		mode32AssertMarkers(t, w.Body.String(), []string{"[Proxy]", "alpha"}, nil)
		exportGrantGet(t, s, res.Data.Path, http.StatusNotFound)
	})
}

// TestExportMode32SecurityAndOldLinks 覆盖鉴权、跨源、主机边界与旧域旧链接兼容。
func TestExportMode32SecurityAndOldLinks(t *testing.T) {
	cfg := managerConfig(t)
	cfg.HubHost = hubSite
	s := openApp(t, cfg)
	id := mode32CreateSub(t, s, "m32-sec", mode32NodeAlpha, mode32FullTemplate, "")
	exportPath := mode32SubExportPath(id, "clash", "nodes", false)
	checkPath := mode32SubExportPath(id, "clash", "nodes", true)
	t.Run("anonymous_legacy_key_and_automation_rejected", func(t *testing.T) {
		for _, path := range []string{exportPath, checkPath} {
			if w := mode32Do(t, s, adminSite, http.MethodGet, path, "", "", "", nil); w.Code != http.StatusUnauthorized {
				t.Fatalf("anonymous %s status=%d want=401", path, w.Code)
			}
			if w := mode32Do(t, s, adminSite, http.MethodGet, path, altKey, "", "", nil); w.Code != http.StatusUnauthorized {
				t.Fatalf("legacy key %s status=%d want=401", path, w.Code)
			}
			tok := scopedIssue(t, s, managerTestKey, nil, `{"name":"m32-read","kind":"subscriptions","resourceId":"`+id+`","permission":"read","days":5}`)
			if w := mode32Do(t, s, adminSite, http.MethodGet, path, tok.Token, "", "", nil); w.Code != http.StatusForbidden {
				t.Fatalf("automation token %s status=%d want=403", path, w.Code)
			}
		}
	})
	t.Run("cookie_auth_and_cross_origin", func(t *testing.T) {
		_, cookie := sessionLogin(t, s, managerTestKey, false)
		headers := map[string]string{"Cookie": sessionCookieName + "=" + cookie.Value}
		if w := mode32Do(t, s, adminSite, http.MethodGet, exportPath, "", "", "", headers); w.Code != http.StatusOK {
			t.Fatalf("cookie export status=%d body=%s", w.Code, w.Body.String())
		}
		check := mode32Do(t, s, adminSite, http.MethodGet, checkPath, "", "", "", headers)
		mode32AssertCheckSuccess(t, check, "clash", "nodes")
		for _, path := range []string{exportPath, checkPath} {
			w := mode32Do(t, s, adminSite, http.MethodGet, path, managerTestKey, "", "https://evil.example", nil)
			if w.Code != http.StatusForbidden {
				t.Fatalf("cross-origin %s status=%d want=403", path, w.Code)
			}
		}
	})
	t.Run("host_boundaries_and_no_store", func(t *testing.T) {
		for _, path := range []string{exportPath, checkPath} {
			if w := mode32Do(t, s, hubSite, http.MethodGet, path, managerTestKey, "", "", nil); w.Code != http.StatusNotFound {
				t.Fatalf("hub host %s status=%d want=404", path, w.Code)
			}
			if w := mode32Do(t, s, "unknown.example", http.MethodGet, path, managerTestKey, "", "", nil); w.Code != http.StatusNotFound {
				t.Fatalf("unknown host %s status=%d want=404", path, w.Code)
			}
			if w := mode32Do(t, s, subSite, http.MethodGet, path, managerTestKey, "", "", nil); w.Code != http.StatusNotFound {
				t.Fatalf("legacy host %s status=%d want=404", path, w.Code)
			}
			w := mode32Get(t, s, path, "")
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("management response cache-control=%q want=no-store", w.Header().Get("Cache-Control"))
			}
		}
	})
	t.Run("old_format_default_and_legacy_download", func(t *testing.T) {
		w := mode32Get(t, s, "/api/v1/subscriptions/"+id+"/export", "")
		mode32AssertExportResponse(t, w, mode32ExportCase{status: 200, contain: []string{"mixed-port: 7890", "alpha"}})
		empty := mode32Get(t, s, "/api/v1/subscriptions/"+id+"/export?target=clash&format=", "")
		mode32AssertExportResponse(t, empty, mode32ExportCase{status: 200, contain: []string{"mixed-port: 7890", "alpha"}})
		nodes := mode32Get(t, s, mode32SubExportPath(id, "clash", "nodes", false), "")
		mode32AssertExportResponse(t, nodes, mode32ExportCase{status: 200, contain: []string{"proxies:", "alpha"}, absent: []string{"mixed-port:"}})
		mode32CreateSub(t, s, "m32-legacy", mode32NodeAlpha, "", "")
		legacy := mode32Do(t, s, subSite, http.MethodGet, "/"+altKey+"/download/m32-legacy", "", "", "", nil)
		if legacy.Code != http.StatusOK {
			t.Fatalf("legacy download status=%d body=%s", legacy.Code, legacy.Body.String())
		}
		mode32AssertMarkers(t, legacy.Body.String(), []string{"proxies:", "alpha"}, nil)
		ua := mode32Do(t, s, subSite, http.MethodGet, "/"+altKey+"/download/m32-legacy", "", "Loon/2.1.0", "", nil)
		if ua.Code != http.StatusOK {
			t.Fatalf("legacy UA download status=%d body=%s", ua.Code, ua.Body.String())
		}
		mode32AssertMarkers(t, ua.Body.String(), []string{"[Proxy]", "alpha"}, nil)
	})
	t.Run("legacy_domain_named_share_unchanged", func(t *testing.T) {
		mode32CreateSub(t, s, "m32-legacy-share", mode32NodeAlpha, "", "")
		issue := shortRequest(t, s, subSite, http.MethodPost, "/"+altKey+"/api/token", "", `{"type":"sub","name":"m32-legacy-share","count":1}`)
		if issue.Code != http.StatusOK {
			t.Fatalf("legacy token issue status=%d body=%s", issue.Code, issue.Body.String())
		}
		var out shortIssueResult
		if err := json.Unmarshal(issue.Body.Bytes(), &out); err != nil || out.Data.Token == "" {
			t.Fatalf("legacy token issue body=%s", issue.Body.String())
		}
		path := "/share/sub/m32-legacy-share?token=" + url.QueryEscape(out.Data.Token)
		first := mode32Do(t, s, subSite, http.MethodGet, path, "", "", "", nil)
		if first.Code != http.StatusOK {
			t.Fatalf("legacy named share status=%d body=%s", first.Code, first.Body.String())
		}
		mode32AssertMarkers(t, first.Body.String(), []string{"proxies:", "alpha"}, nil)
		second := mode32Do(t, s, subSite, http.MethodGet, path, "", "", "", nil)
		if second.Code != http.StatusNotFound {
			t.Fatalf("legacy named share exhausted status=%d want=404", second.Code)
		}
	})
}
