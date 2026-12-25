package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode"
)

// ex36Node 是全部 16 个客户端目标均可表达的最小合成便携节点。
const ex36Node = "trojan://secretpass@a.example:443#alpha"

// ex36ColName 使用包含斜杠、空格与百分号的真实组合名称验证组合绑定。
const ex36ColName = "ex36/组合 100%"

// ex36Targets 是工作台客户端目录的 16 个规范小写 target 顺序。
var ex36Targets = []string{
	"auto", "stash", "mihomo", "clash", "egern", "surfboard", "surge", "surgemac",
	"loon", "shadowrocket", "quantumultx", "singbox", "v2ray", "uri", "base64", "json",
}

// ex36NewTargets 是第35批新增、后端本批真实接入的 6 个规范 target。
var ex36NewTargets = []string{"surfboard", "quantumultx", "singbox", "json", "surgemac", "v2ray"}

// ex36Get 以指定 Host、Bearer 与 User-Agent 发起真实 GET 请求。
func ex36Get(s *Server, host, path, bearer, ua string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// ex36CreateSub 通过管理 HTTP 创建本地订阅并返回 ID。
func ex36CreateSub(t *testing.T, s *Server, name, content string) string {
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

// ex36CreateCol 通过管理 HTTP 创建组合订阅。
func ex36CreateCol(t *testing.T, s *Server, name string, subs []string) {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"name": name, "subscriptions": subs})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/collections", managerTestKey, "", "https://"+adminSite, body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("创建组合失败 status=%d body=%s", w.Code, w.Body.String())
	}
}

// ex36Ensure 通过真实管理 HTTP 获取资源个人链接路径并校验固定形状与密钥隔离。
func ex36Ensure(t *testing.T, s *Server, kind, resource string) string {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{"type": kind, "resource": resource})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/personal-links", managerTestKey, "", "https://"+adminSite, body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("个人链接 POST kind=%s resource=%q status=%d body=%s", kind, resource, w.Code, w.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("个人链接响应不是 JSON: %v body=%s", err, w.Body.String())
	}
	path, _ := payload["path"].(string)
	parts := strings.Split(path, "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "share" || parts[2] != "p" || parts[3] == "" || parts[4] == "" {
		t.Fatalf("个人链接路径无效: %q", path)
	}
	if strings.Contains(path, managerTestKey) || strings.Contains(path, altKey) {
		t.Fatalf("个人链接路径泄露密钥: %q", path)
	}
	return path
}

// ex36ExpectedBodies 保存 16 个目标对最小合成 trojan 节点的精确规范输出。
var ex36ExpectedBodies = map[string]string{
	"auto":         "proxies:\n    - name: alpha\n      password: secretpass\n      port: 443\n      server: a.example\n      tls: true\n      type: trojan\n",
	"clash":        "proxies:\n    - name: alpha\n      password: secretpass\n      port: 443\n      server: a.example\n      tls: true\n      type: trojan\n",
	"mihomo":       "proxies:\n    - name: alpha\n      password: secretpass\n      port: 443\n      server: a.example\n      tls: true\n      type: trojan\n",
	"stash":        "proxies:\n    - name: alpha\n      password: secretpass\n      port: 443\n      server: a.example\n      tls: true\n      type: trojan\n",
	"egern":        "proxies:\n    - trojan:\n        name: alpha\n        password: secretpass\n        port: 443\n        server: a.example\n",
	"surfboard":    "alpha=trojan,a.example,443,password=secretpass,tls=true\n",
	"surge":        "alpha = trojan, a.example, 443, tls=true, password=secretpass\n",
	"surgemac":     "alpha=trojan,a.example,443,password=secretpass,tls=true\n",
	"loon":         "[Proxy]\nalpha = Trojan,a.example,443,\"secretpass\",transport=tcp\n",
	"shadowrocket": "dHJvamFuOi8vc2VjcmV0cGFzc0BhLmV4YW1wbGU6NDQzP3NlY3VyaXR5PXRscyNhbHBoYQo=",
	"quantumultx":  "trojan=a.example:443,password=secretpass,over-tls=true,tag=alpha\n",
	"singbox":      "{\n  \"outbounds\": [\n    {\n      \"password\": \"secretpass\",\n      \"server\": \"a.example\",\n      \"server_port\": 443,\n      \"tag\": \"alpha\",\n      \"tls\": {\n        \"enabled\": true,\n        \"insecure\": false,\n        \"server_name\": \"a.example\"\n      },\n      \"type\": \"trojan\"\n    }\n  ],\n  \"endpoints\": []\n}",
	"v2ray":        "dHJvamFuOi8vc2VjcmV0cGFzc0BhLmV4YW1wbGU6NDQzP3NlY3VyaXR5PXRscyNhbHBoYQo=",
	"uri":          "trojan://secretpass@a.example:443?security=tls#alpha\n",
	"base64":       "dHJvamFuOi8vc2VjcmV0cGFzc0BhLmV4YW1wbGU6NDQzP3NlY3VyaXR5PXRscyNhbHBoYQo=",
	"json":         "[\n  {\n    \"name\": \"alpha\",\n    \"password\": \"secretpass\",\n    \"port\": 443,\n    \"server\": \"a.example\",\n    \"tls\": true,\n    \"type\": \"trojan\"\n  }\n]",
}

// ex36DecodeTargetBody 对 Base64 类目标解码正文，其余目标原样返回。
func ex36DecodeTargetBody(t *testing.T, target, body string) string {
	t.Helper()
	switch target {
	case "shadowrocket", "base64", "v2ray":
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
		if err != nil {
			t.Fatalf("目标 %s 输出不是合法标准 Base64: %v body=%.200s", target, err, body)
		}
		return string(decoded)
	default:
		return body
	}
}

// ex36AssertNodeBody 校验目标正文与精确规范逐字节一致，且不含完整配置段落。
func ex36AssertNodeBody(t *testing.T, target, body string) {
	t.Helper()
	want, ok := ex36ExpectedBodies[target]
	if !ok {
		t.Fatalf("未知目标 %q", target)
	}
	if body != want {
		t.Fatalf("目标 %s 正文不符合规范 want=%q got=%q", target, want, body)
	}
	decoded := ex36DecodeTargetBody(t, target, body)
	if target == "shadowrocket" || target == "base64" || target == "v2ray" {
		if !strings.Contains(decoded, "trojan://secretpass@a.example:443?security=tls#alpha") {
			t.Fatalf("目标 %s 解码正文缺少规范 URI: %.300s", target, decoded)
		}
	}
	if strings.Contains(body, "mixed-port:") {
		t.Fatalf("目标 %s nodes 输出不应包含完整配置: %.300s", target, body)
	}
}

// ex36AssertSameOK 断言两次真实 HTTP 响应均 200 且正文逐字节相同。
func ex36AssertSameOK(t *testing.T, label string, want, got *httptest.ResponseRecorder) string {
	t.Helper()
	if want.Code != http.StatusOK {
		t.Fatalf("%s 基准请求 status=%d body=%.300s", label, want.Code, want.Body.String())
	}
	if got.Code != http.StatusOK {
		t.Fatalf("%s 对比请求 status=%d body=%.300s", label, got.Code, got.Body.String())
	}
	if want.Body.String() != got.Body.String() {
		t.Fatalf("%s 正文不一致 want=%.300s got=%.300s", label, want.Body.String(), got.Body.String())
	}
	return want.Body.String()
}

// ex36AssertCheckSuccess 校验兼容检查裸 JSON 成功结构与解析后的目标格式。
func ex36AssertCheckSuccess(t *testing.T, w *httptest.ResponseRecorder, target, format string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("检查 %s status=%d want=200 body=%s", target, w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("检查 %s Content-Type=%q", target, w.Header().Get("Content-Type"))
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("检查响应不是 JSON: %v body=%s", err, w.Body.String())
	}
	if _, wrapped := payload["status"]; wrapped {
		t.Fatalf("检查响应必须为裸 JSON: %s", w.Body.String())
	}
	ok, _ := payload["ok"].(bool)
	gotTarget, _ := payload["target"].(string)
	gotFormat, _ := payload["format"].(string)
	if !ok || gotTarget != target || gotFormat != format {
		t.Fatalf("检查响应 payload=%v want ok=true target=%q format=%q", payload, target, format)
	}
}

// ex36HasHan 判断文本是否包含中文提示字符。
func ex36HasHan(text string) bool {
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// ex36AssertCheckFailure 校验检查失败的裸 JSON、固定分类与无敏感回显。
func ex36AssertCheckFailure(t *testing.T, w *httptest.ResponseRecorder, wantCode string) {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("检查失败 status=%d want=422 body=%s", w.Code, w.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("检查失败响应不是 JSON: %v body=%s", err, w.Body.String())
	}
	if _, wrapped := payload["status"]; wrapped {
		t.Fatalf("检查失败响应必须为裸 JSON: %s", w.Body.String())
	}
	ok, present := payload["ok"].(bool)
	code, _ := payload["code"].(string)
	message, _ := payload["message"].(string)
	if !present || ok || code != wantCode || !ex36HasHan(message) {
		t.Fatalf("检查失败响应 payload=%v want code=%q ok=false", payload, wantCode)
	}
	for _, marker := range []string{"alpha", "trojan://", managerTestKey, altKey} {
		if strings.Contains(w.Body.String(), marker) {
			t.Fatalf("检查失败响应泄露 %q: %s", marker, w.Body.String())
		}
	}
}

// ex36AssertProfileRejected 断言仅节点目标拒绝完整配置导出且不泄露节点正文。
func ex36AssertProfileRejected(t *testing.T, label string, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("%s profile status=%d want=422 body=%s", label, w.Code, w.Body.String())
	}
	for _, marker := range []string{"alpha", "trojan://", managerTestKey, altKey} {
		if strings.Contains(w.Body.String(), marker) {
			t.Fatalf("%s profile 拒绝响应泄露 %q: %s", label, marker, w.Body.String())
		}
	}
}

// TestExtraClients36AllTargetsMatchPersonal 覆盖 16 目标在订阅与组合上的管理与个人地址实际内容一致。
func TestExtraClients36AllTargetsMatchPersonal(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subName := "ex36-matrix-sub"
	subID := ex36CreateSub(t, s, subName, ex36Node)
	ex36CreateCol(t, s, ex36ColName, []string{subID})
	subPersonal := ex36Ensure(t, s, "sub", subID)
	colPersonal := ex36Ensure(t, s, "col", ex36ColName)

	for _, target := range ex36Targets {
		ex36AssertSubTarget(t, s, subID, subPersonal, target)
		ex36AssertColTarget(t, s, ex36ColName, colPersonal, target)
	}

	subDefault := ex36Get(s, adminSite, subPersonal, "", "")
	subClash := ex36Get(s, adminSite, "/api/v1/subscriptions/"+subID+"/export?target=clash&format=nodes", managerTestKey, "")
	body := ex36AssertSameOK(t, "订阅个人默认 auto/nodes", subClash, subDefault)
	ex36AssertNodeBody(t, "clash", body)

	colBase := "/api/v1/download/collection/" + jsEncodeURIComponent(ex36ColName)
	colDefault := ex36Get(s, adminSite, colPersonal, "", "")
	colClash := ex36Get(s, adminSite, colBase+"?target=clash&format=nodes", managerTestKey, "")
	body = ex36AssertSameOK(t, "组合个人默认 auto/nodes", colClash, colDefault)
	ex36AssertNodeBody(t, "clash", body)

	personalAuto := ex36Get(s, adminSite, subPersonal+"?target=auto&format=nodes", "", "Loon/2.1.0")
	mgmtAuto := ex36Get(s, adminSite, "/api/v1/subscriptions/"+subID+"/export?target=auto&format=nodes", managerTestKey, "Loon/2.1.0")
	body = ex36AssertSameOK(t, "订阅 auto UA 解析", mgmtAuto, personalAuto)
	ex36AssertNodeBody(t, "loon", body)
}

// ex36AssertSubTarget 对订阅的单个目标比较管理导出与个人地址并校验节点标记。
func ex36AssertSubTarget(t *testing.T, s *Server, subID, personal, target string) {
	t.Helper()
	base := "/api/v1/subscriptions/" + subID + "/export?target=" + url.QueryEscape(target) + "&format=nodes"
	mgmt := ex36Get(s, adminSite, base, managerTestKey, "")
	personalResp := ex36Get(s, adminSite, personal+"?target="+url.QueryEscape(target)+"&format=nodes", "", "")
	body := ex36AssertSameOK(t, "订阅/"+target, mgmt, personalResp)
	ex36AssertNodeBody(t, target, body)
}

// ex36AssertColTarget 对组合的单个目标比较管理下载与个人地址并校验节点标记。
func ex36AssertColTarget(t *testing.T, s *Server, colName, personal, target string) {
	t.Helper()
	base := "/api/v1/download/collection/" + jsEncodeURIComponent(colName) + "?target=" + url.QueryEscape(target) + "&format=nodes"
	mgmt := ex36Get(s, adminSite, base, managerTestKey, "")
	personalResp := ex36Get(s, adminSite, personal+"?target="+url.QueryEscape(target)+"&format=nodes", "", "")
	body := ex36AssertSameOK(t, "组合/"+target, mgmt, personalResp)
	ex36AssertNodeBody(t, target, body)
}

// TestExtraClients36NewTargetsPreviewCheckDownload 覆盖 6 个新目标的无 format 默认、预览、检查、下载与 profile 拒绝。
func TestExtraClients36NewTargetsPreviewCheckDownload(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subName := "ex36-new-sub"
	subID := ex36CreateSub(t, s, subName, ex36Node)
	ex36CreateCol(t, s, ex36ColName, []string{subID})
	subPersonal := ex36Ensure(t, s, "sub", subID)
	colPersonal := ex36Ensure(t, s, "col", ex36ColName)

	for _, target := range ex36NewTargets {
		nodes := ex36AssertNewSub(t, s, subID, subPersonal, target)
		ex36AssertCompatNewDownload(t, s, subName, target, nodes)
		ex36AssertNewCol(t, s, ex36ColName, colPersonal, target)
	}
}

// ex36AssertNewSub 校验订阅新目标预览/下载/nodes 默认/检查/拒绝 profile。
func ex36AssertNewSub(t *testing.T, s *Server, subID, personal, target string) string {
	t.Helper()
	base := "/api/v1/subscriptions/" + subID + "/export?target=" + url.QueryEscape(target)
	nodesResp := ex36Get(s, adminSite, base+"&format=nodes", managerTestKey, "")
	if nodesResp.Code != http.StatusOK {
		t.Fatalf("订阅 %s nodes 导出 status=%d body=%s", target, nodesResp.Code, nodesResp.Body.String())
	}
	ex36AssertNodeBody(t, target, nodesResp.Body.String())
	noFormat := ex36Get(s, adminSite, base, managerTestKey, "")
	nodes := ex36AssertSameOK(t, "订阅/"+target+" 无 format 按 nodes", nodesResp, noFormat)
	ex36AssertNodeBody(t, target, nodes)

	personalNodes := ex36Get(s, adminSite, personal+"?target="+url.QueryEscape(target)+"&format=nodes", "", "")
	ex36AssertSameOK(t, "订阅/"+target+" 个人下载", nodesResp, personalNodes)
	personalNoFormat := ex36Get(s, adminSite, personal+"?target="+url.QueryEscape(target), "", "")
	ex36AssertSameOK(t, "订阅/"+target+" 个人无 format", nodesResp, personalNoFormat)

	ex36AssertCheckSuccess(t, ex36Get(s, adminSite, base+"&format=nodes&check=1", managerTestKey, ""), target, "nodes")
	ex36AssertCheckSuccess(t, ex36Get(s, adminSite, base+"&check=1", managerTestKey, ""), target, "nodes")
	ex36AssertProfileRejected(t, "订阅/"+target, ex36Get(s, adminSite, base+"&format=profile", managerTestKey, ""))
	ex36AssertCheckFailure(t, ex36Get(s, adminSite, base+"&format=profile&check=1", managerTestKey, ""), "profile_unsupported")
	return nodes
}

// ex36AssertNewCol 校验组合新目标下载/nodes 默认/检查/拒绝 profile/个人下载。
func ex36AssertNewCol(t *testing.T, s *Server, colName, personal, target string) {
	t.Helper()
	base := "/api/v1/download/collection/" + jsEncodeURIComponent(colName) + "?target=" + url.QueryEscape(target)
	nodesResp := ex36Get(s, adminSite, base+"&format=nodes", managerTestKey, "")
	if nodesResp.Code != http.StatusOK {
		t.Fatalf("组合 %s nodes 下载 status=%d body=%s", target, nodesResp.Code, nodesResp.Body.String())
	}
	ex36AssertNodeBody(t, target, nodesResp.Body.String())
	noFormat := ex36Get(s, adminSite, base, managerTestKey, "")
	ex36AssertSameOK(t, "组合/"+target+" 无 format 按 nodes", nodesResp, noFormat)

	personalNodes := ex36Get(s, adminSite, personal+"?target="+url.QueryEscape(target)+"&format=nodes", "", "")
	ex36AssertSameOK(t, "组合/"+target+" 个人下载", nodesResp, personalNodes)
	personalNoFormat := ex36Get(s, adminSite, personal+"?target="+url.QueryEscape(target), "", "")
	ex36AssertSameOK(t, "组合/"+target+" 个人无 format", nodesResp, personalNoFormat)

	ex36AssertCheckSuccess(t, ex36Get(s, adminSite, base+"&format=nodes&check=1", managerTestKey, ""), target, "nodes")
	ex36AssertCheckSuccess(t, ex36Get(s, adminSite, base+"&check=1", managerTestKey, ""), target, "nodes")
	ex36AssertProfileRejected(t, "组合/"+target, ex36Get(s, adminSite, base+"&format=profile", managerTestKey, ""))
	ex36AssertCheckFailure(t, ex36Get(s, adminSite, base+"&format=profile&check=1", managerTestKey, ""), "profile_unsupported")
}

// ex36AssertCompatNewDownload 校验旧兼容下载入口支持新目标且内容与新默认 nodes 一致。
func ex36AssertCompatNewDownload(t *testing.T, s *Server, subName, target, nodesBody string) {
	t.Helper()
	path := "/" + altKey + "/download/" + jsEncodeURIComponent(subName) + "?target=" + url.QueryEscape(target)
	w := ex36Get(s, subSite, path, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("旧兼容下载 %s status=%d body=%s", target, w.Code, w.Body.String())
	}
	if w.Body.String() != nodesBody {
		t.Fatalf("旧兼容下载 %s 内容与 nodes 不一致 body=%.300s want=%.300s", target, w.Body.String(), nodesBody)
	}
	ex36AssertNodeBody(t, target, w.Body.String())
}

// TestExtraClients36LegacyV2RayAliasPreserved 验证旧兼容 v2ray 别名仍产出节点订阅且与规范 v2ray 一致。

func TestExtraClients36LegacyV2RayAliasPreserved(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subName := "ex36-legacy-v2ray"
	subID := ex36CreateSub(t, s, subName, ex36Node)
	canonical := ex36Get(s, adminSite, "/api/v1/subscriptions/"+subID+"/export?target=v2ray&format=nodes", managerTestKey, "")
	if canonical.Code != http.StatusOK {
		t.Fatalf("规范 v2ray 导出 status=%d body=%s", canonical.Code, canonical.Body.String())
	}
	ex36AssertNodeBody(t, "v2ray", canonical.Body.String())
	shadow := ex36Get(s, adminSite, "/api/v1/subscriptions/"+subID+"/export?target=shadowrocket&format=nodes", managerTestKey, "")
	ex36AssertSameOK(t, "规范 v2ray 与 shadowrocket 字节一致", canonical, shadow)

	legacy := ex36Get(s, subSite, "/"+altKey+"/download/"+jsEncodeURIComponent(subName)+"?target=v2ray", "", "")
	if legacy.Code != http.StatusOK {
		t.Fatalf("旧兼容 v2ray 别名 status=%d body=%s", legacy.Code, legacy.Body.String())
	}
	ex36AssertSameOK(t, "旧兼容 v2ray 别名", canonical, legacy)
}
