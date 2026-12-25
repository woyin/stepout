package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/ssrf"
	"gopkg.in/yaml.v3"
)

// exo40Node 是最小合成 trojan 节点，用于校验三个导出参数的默认与启用行为。
const exo40Node = "trojan://secretpass@a.example:443#alpha"

// exo40WireguardContent 含 Stepout 未实现的 wireguard 协议节点，用于验证包含不支持协议语义。
const exo40WireguardContent = "proxies:\n  - name: wg-one\n    type: wireguard\n    server: wg.example\n    port: 51820\n"

// exo40UnknownFieldContent 为已知协议附带未知字段，用于确认安全校验未被放宽。
const exo40UnknownFieldContent = "proxies:\n  - name: ss-odd\n    type: ss\n    server: ss.example\n    port: 8388\n    cipher: aes-128-gcm\n    password: secretpass\n    plugin: obfs\n"

// exo40FlowHeader 是合成订阅源返回的流量响应头。
const exo40FlowHeader = "upload=1; download=2; total=3; expire=4102444800"

// exo40DefaultClashBody 与 exo40PrettyClashBody 分别是默认 4 空格与 prettyYaml 2 空格的规范输出。
const exo40DefaultClashBody = "proxies:\n    - name: alpha\n      password: secretpass\n      port: 443\n      server: a.example\n      tls: true\n      type: trojan\n"
const exo40PrettyClashBody = "proxies:\n  - name: alpha\n    password: secretpass\n    port: 443\n    server: a.example\n    tls: true\n    type: trojan\n"

// exo40Get 以指定 Host 与 Bearer 发起真实 GET 请求。
func exo40Get(s *Server, host, path, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// exo40DecodeCheckCode 解析检查失败响应的固定分类码。
func exo40DecodeCheckCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("检查失败 status=%d want=422 body=%s", w.Code, w.Body.String())
	}
	var payload struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil || payload.OK {
		t.Fatalf("检查失败响应无效: %v body=%s", err, w.Body.String())
	}
	return payload.Code
}

// exo40DecodeProxies 将 Clash YAML 正文解析为节点映射列表，用于语义等价比较。
func exo40DecodeProxies(t *testing.T, body string) []map[string]any {
	t.Helper()
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("导出正文不是合法 YAML: %v body=%.200s", err, body)
	}
	return doc.Proxies
}

// TestExportOptions40PrettyYaml 验证 prettyYaml 仅改变排版、解析语义等价且默认输出不变。
func TestExportOptions40PrettyYaml(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := ex36CreateSub(t, s, "exo40-pretty", exo40Node)
	base := "/api/v1/subscriptions/" + subID + "/export?target=clash"

	if body := exo40Get(s, adminSite, base, managerTestKey).Body.String(); body != exo40DefaultClashBody {
		t.Fatalf("默认导出必须保持 4 空格排版: %.200q", body)
	}
	pretty := exo40Get(s, adminSite, base+"&prettyYaml=true", managerTestKey)
	if pretty.Code != http.StatusOK || pretty.Body.String() != exo40PrettyClashBody {
		t.Fatalf("prettyYaml 导出排版错误 status=%d body=%.200q", pretty.Code, pretty.Body.String())
	}
	if got, want := exo40DecodeProxies(t, pretty.Body.String()), exo40DecodeProxies(t, exo40DefaultClashBody); len(got) != 1 || got[0]["server"] != want[0]["server"] || got[0]["password"] != want[0]["password"] {
		t.Fatalf("prettyYaml 解析语义不等价 got=%v want=%v", got, want)
	}
	// 原版真值语义：空值关闭，非空值（含 false）启用；pretty-yaml 为官方别名。
	for _, query := range []string{"&prettyYaml=", "&pretty-yaml=true", "&prettyYaml=false"} {
		want := exo40PrettyClashBody
		if query == "&prettyYaml=" {
			want = exo40DefaultClashBody
		}
		if body := exo40Get(s, adminSite, base+query, managerTestKey).Body.String(); body != want {
			t.Fatalf("参数 %q 排版不符合原版真值语义: %.200q", query, body)
		}
	}
	// 管理检查、个人只读链接与兼容下载入口均须支持同一参数。
	if w := exo40Get(s, adminSite, base+"&prettyYaml=true&check=1", managerTestKey); w.Code != http.StatusOK {
		t.Fatalf("prettyYaml 检查失败 status=%d body=%s", w.Code, w.Body.String())
	}
	personal := ex36Ensure(t, s, "sub", subID)
	if body := exo40Get(s, adminSite, personal+"?target=clash&prettyYaml=true", "").Body.String(); body != exo40PrettyClashBody {
		t.Fatalf("个人链接 prettyYaml 排版错误: %.200q", body)
	}
	if body := exo40Get(s, adminSite, "/"+managerTestKey+"/download/exo40-pretty?target=clash&prettyYaml=true", "").Body.String(); body != exo40PrettyClashBody {
		t.Fatalf("兼容下载 prettyYaml 排版错误: %.200q", body)
	}
}

// exo40FlowSource 启动返回流量响应头的本地合成订阅源，并关闭测试进程内的私有地址拦截。
func exo40FlowSource(t *testing.T) *httptest.Server {
	t.Helper()
	old := ssrf.Enabled
	ssrf.Enabled = false
	t.Cleanup(func() { ssrf.Enabled = old })
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", exo40FlowHeader)
		_, _ = w.Write([]byte(exo40Node + "\n"))
	}))
}

// TestExportOptions40NoFlow 验证 noFlow 停止流量查询与流量头输出，并按缓存键与默认请求隔离。
func TestExportOptions40NoFlow(t *testing.T) {
	source := exo40FlowSource(t)
	defer source.Close()
	s := openApp(t, managerConfig(t))
	body := scopedJSONBody(t, map[string]any{"name": "exo40-flow", "source": "remote", "urls": []string{source.URL + "/sub"}})
	created := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "https://"+adminSite, body, nil)
	if created.Code != http.StatusCreated {
		t.Fatalf("创建远程订阅失败 status=%d body=%s", created.Code, created.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("订阅响应无效 body=%s", created.Body.String())
	}
	base := "/api/v1/subscriptions/" + out.ID + "/export?target=clash"
	// 先执行默认导出写入带流量头的缓存，再确认 noFlow 不会命中该缓存成品。
	if w := exo40Get(s, adminSite, base, managerTestKey); w.Code != http.StatusOK || w.Header().Get("Subscription-Userinfo") != exo40FlowHeader {
		t.Fatalf("默认导出缺少流量头 status=%d header=%q", w.Code, w.Header().Get("Subscription-Userinfo"))
	}
	for _, query := range []string{"&noFlow=true", "&noFlow=false"} {
		w := exo40Get(s, adminSite, base+query, managerTestKey)
		if w.Code != http.StatusOK || w.Header().Get("Subscription-Userinfo") != "" {
			t.Fatalf("noFlow 参数 %q 未停止输出流量头 status=%d header=%q", query, w.Code, w.Header().Get("Subscription-Userinfo"))
		}
	}
	// 空值按原版真值语义不启用。
	if w := exo40Get(s, adminSite, base+"&noFlow=", managerTestKey); w.Code != http.StatusOK || w.Header().Get("Subscription-Userinfo") != exo40FlowHeader {
		t.Fatalf("空 noFlow 不应关闭流量头 status=%d header=%q", w.Code, w.Header().Get("Subscription-Userinfo"))
	}
	// 反向顺序：先 noFlow 再默认，默认请求仍须拿到流量头。
	if w := exo40Get(s, adminSite, base+"&noFlow=true&format=nodes", managerTestKey); w.Code != http.StatusOK || w.Header().Get("Subscription-Userinfo") != "" {
		t.Fatalf("nodes 模式 noFlow 失败 status=%d header=%q", w.Code, w.Header().Get("Subscription-Userinfo"))
	}
	personal := ex36Ensure(t, s, "sub", out.ID)
	if w := exo40Get(s, adminSite, personal+"?noFlow=true", ""); w.Code != http.StatusOK || w.Header().Get("Subscription-Userinfo") != "" {
		t.Fatalf("个人链接 noFlow 未停止流量头 status=%d header=%q", w.Code, w.Header().Get("Subscription-Userinfo"))
	}
	if w := exo40Get(s, adminSite, personal, ""); w.Code != http.StatusOK || w.Header().Get("Subscription-Userinfo") != exo40FlowHeader {
		t.Fatalf("个人链接默认导出缺少流量头 status=%d header=%q", w.Code, w.Header().Get("Subscription-Userinfo"))
	}
	// 流量查询端点：真值 noFlow 不再查询并返回官方同码 400 NO_FLOW_INFO。
	if w := exo40Get(s, adminSite, "/api/v1/sub/flow/exo40-flow?noFlow=true", managerTestKey); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "NO_FLOW_INFO") {
		t.Fatalf("noFlow 流量端点应返回 400 NO_FLOW_INFO status=%d body=%s", w.Code, w.Body.String())
	}
	if w := exo40Get(s, adminSite, "/api/v1/sub/flow/exo40-flow?noFlow=", managerTestKey); w.Code != http.StatusOK {
		t.Fatalf("空 noFlow 流量端点应保持可用 status=%d body=%s", w.Code, w.Body.String())
	}
}

// TestExportOptions40IncludeUnsupportedProxy 验证包含不支持协议仅在可安全表达时原样保留且不放宽校验。
func TestExportOptions40IncludeUnsupportedProxy(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := ex36CreateSub(t, s, "exo40-wg", exo40WireguardContent)
	base := "/api/v1/subscriptions/" + subID + "/export?target=clash"

	// Clash 系目标本就原样保留未实现的协议节点，启用参数不得改变输出。
	plain := exo40Get(s, adminSite, base, managerTestKey)
	kept := exo40Get(s, adminSite, base+"&includeUnsupportedProxy=true", managerTestKey)
	if plain.Code != http.StatusOK || kept.Code != http.StatusOK || plain.Body.String() != kept.Body.String() {
		t.Fatalf("Clash 系保留行为被参数改变 plain=%d kept=%d", plain.Code, kept.Code)
	}
	proxies := exo40DecodeProxies(t, kept.Body.String())
	if len(proxies) != 1 || proxies[0]["type"] != "wireguard" || proxies[0]["server"] != "wg.example" || proxies[0]["name"] != "wg-one" || proxies[0]["port"] != 51820 || len(proxies[0]) != 4 {
		t.Fatalf("保留节点内容与原节点不一致或伪造字段: %v", proxies)
	}
	if w := exo40Get(s, adminSite, base+"&includeUnsupportedProxy=true&prettyYaml=true", managerTestKey); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\n  - name: wg-one") {
		t.Fatalf("保留节点未遵守 prettyYaml status=%d body=%.200q", w.Code, w.Body.String())
	}
	if w := exo40Get(s, adminSite, base+"&includeUnsupportedProxy=true&check=1", managerTestKey); w.Code != http.StatusOK {
		t.Fatalf("包含不支持协议的检查应通过 status=%d body=%s", w.Code, w.Body.String())
	}
	// 无法安全表达的目标必须明确提示且不静默丢弃、不泄露节点内容。
	surge := "/api/v1/subscriptions/" + subID + "/export?target=surge&includeUnsupportedProxy=true"
	if w := exo40Get(s, adminSite, surge, managerTestKey); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "不支持") || strings.Contains(w.Body.String(), "wg-one") {
		t.Fatalf("无法表达目标应明确拒绝且不泄露节点 status=%d body=%s", w.Code, w.Body.String())
	}
	if code := exo40DecodeCheckCode(t, exo40Get(s, adminSite, surge+"&check=1", managerTestKey)); code != "unsupported_proxy_not_includable" {
		t.Fatalf("无法表达目标检查分类=%q", code)
	}
	if code := exo40DecodeCheckCode(t, exo40Get(s, adminSite, "/api/v1/subscriptions/"+subID+"/export?target=surge&check=1", managerTestKey)); code != "field_or_protocol_unsupported" {
		t.Fatalf("未启用参数时检查分类必须保持旧值: %q", code)
	}
	// 已知协议的字段安全校验不得因该参数放宽。
	strictID := ex36CreateSub(t, s, "exo40-strict", exo40UnknownFieldContent)
	strictPath := "/api/v1/subscriptions/" + strictID + "/export?target=surge&check=1"
	if code := exo40DecodeCheckCode(t, exo40Get(s, adminSite, strictPath+"&includeUnsupportedProxy=true", managerTestKey)); code != "field_or_protocol_unsupported" {
		t.Fatalf("已知协议未知字段不得被放行: %q", code)
	}
	if w := exo40Get(s, adminSite, "/api/v1/subscriptions/"+strictID+"/export?target=surge&includeUnsupportedProxy=true", managerTestKey); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("已知协议未知字段不得被放行 status=%d body=%s", w.Code, w.Body.String())
	}
	// 重名与内部键同样明确拒绝，而不是静默丢弃其一。
	dupID := ex36CreateSub(t, s, "exo40-dup", "proxies:\n  - name: wg-one\n    type: wireguard\n    server: a.example\n    port: 1\n  - name: wg-one\n    type: wireguard\n    server: b.example\n    port: 2\n")
	if code := exo40DecodeCheckCode(t, exo40Get(s, adminSite, "/api/v1/subscriptions/"+dupID+"/export?target=clash&includeUnsupportedProxy=true&check=1", managerTestKey)); code != "duplicate_node_name" {
		t.Fatalf("重名保留节点分类=%q", code)
	}
	// 个人只读链接同样支持该参数。
	personal := ex36Ensure(t, s, "sub", subID)
	if w := exo40Get(s, adminSite, personal+"?target=clash&includeUnsupportedProxy=true", ""); w.Code != http.StatusOK {
		t.Fatalf("个人链接包含不支持协议失败 status=%d body=%s", w.Code, w.Body.String())
	}
}

// TestExportOptions40PersonalLinkWhitelistAndGrants 验证个人链接白名单扩展与旧授权计数不变。
func TestExportOptions40PersonalLinkWhitelistAndGrants(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := ex36CreateSub(t, s, "exo40-whitelist", exo40Node)
	personal := ex36Ensure(t, s, "sub", subID)
	if w := exo40Get(s, adminSite, personal+"?target=clash&includeUnsupportedProxy=true&prettyYaml=true&noFlow=true", ""); w.Code != http.StatusOK {
		t.Fatalf("个人链接三参数应被接受 status=%d body=%s", w.Code, w.Body.String())
	}
	for _, query := range []string{"?noCache=true", "?check=1", "?format=profile", "?refresh=true", "?prettyYaml=true&prettyYaml=true", "?noFlow=true&extra=1"} {
		if w := exo40Get(s, adminSite, personal+query, ""); w.Code != http.StatusBadRequest {
			t.Fatalf("个人链接应拒绝 %q status=%d body=%s", query, w.Code, w.Body.String())
		}
	}
	// 命名分享仍每次 GET 核销一次并保持旧计数。
	grant := plh36IssueGrant(t, s, `{"type":"sub","name":"exo40-whitelist","count":2}`)
	share := "/share/sub/exo40-whitelist?token=" + url.QueryEscape(grant.Data.Token) + "&prettyYaml=true&noFlow=true&includeUnsupportedProxy=true"
	for i := 0; i < 2; i++ {
		if w := exo40Get(s, adminSite, share, ""); w.Code != http.StatusOK || w.Body.String() != exo40PrettyClashBody {
			t.Fatalf("第 %d 次分享访问失败 status=%d body=%.200q", i+1, w.Code, w.Body.String())
		}
	}
	if w := exo40Get(s, adminSite, share, ""); w.Code != http.StatusNotFound {
		t.Fatalf("分享令牌超额仍应 404 status=%d", w.Code)
	}
	if used, ok := plh36GrantUsed(t, s, grant.Data.ID); used != 2 || !ok {
		t.Fatalf("授权计数被新参数改变 used=%d lastUsed=%v", used, ok)
	}
	// 别名短链同样接受新参数并保持一次核销。
	short := shortIssue(t, s, adminSite, managerTestKey, `{"type":"sub","name":"exo40-whitelist","count":1,"alias":"exo40-alias"}`, http.StatusOK)
	shortURL := short.Data.ShortPath + "?prettyYaml=true&noFlow=true"
	if w := exo40Get(s, adminSite, shortURL, ""); w.Code != http.StatusOK || w.Body.String() != exo40PrettyClashBody {
		t.Fatalf("短链带新参数导出失败 status=%d body=%.200q", w.Code, w.Body.String())
	}
	if w := exo40Get(s, adminSite, shortURL, ""); w.Code != http.StatusNotFound {
		t.Fatalf("短链核销后仍应 404 status=%d", w.Code)
	}
}

// TestExportOptions40CollectionsAndCompat 验证组合导出、检查与兼容入口共享同一参数语义。
func TestExportOptions40CollectionsAndCompat(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := ex36CreateSub(t, s, "exo40-col-src", exo40Node)
	ex36CreateCol(t, s, "exo40-col", []string{subID})
	col := "/api/v1/download/collection/exo40-col?target=clash"
	if body := exo40Get(s, adminSite, col, managerTestKey).Body.String(); body != exo40DefaultClashBody {
		t.Fatalf("组合默认排版变化: %.200q", body)
	}
	if body := exo40Get(s, adminSite, col+"&prettyYaml=true&noFlow=true", managerTestKey).Body.String(); body != exo40PrettyClashBody {
		t.Fatalf("组合 prettyYaml 排版错误: %.200q", body)
	}
	if w := exo40Get(s, adminSite, col+"&prettyYaml=true&check=1", managerTestKey); w.Code != http.StatusOK {
		t.Fatalf("组合检查失败 status=%d body=%s", w.Code, w.Body.String())
	}
	if body := exo40Get(s, adminSite, "/"+managerTestKey+"/download/collection/exo40-col?target=clash&prettyYaml=true", "").Body.String(); body != exo40PrettyClashBody {
		t.Fatalf("兼容组合下载排版错误: %.200q", body)
	}
	// 组合检查同样拒绝无法表达的不支持协议节点。
	wgID := ex36CreateSub(t, s, "exo40-col-wg", exo40WireguardContent)
	ex36CreateCol(t, s, "exo40-col-wg", []string{wgID})
	wg := "/api/v1/download/collection/exo40-col-wg?target=surge&includeUnsupportedProxy=true&check=1"
	if code := exo40DecodeCheckCode(t, exo40Get(s, adminSite, wg, managerTestKey)); code != "unsupported_proxy_not_includable" {
		t.Fatalf("组合无法表达分类=%q", code)
	}
}

// exo41SurfboardHintContent 为 VLESS 节点附带 Surfboard 无映射的可选提示字段 packet-encoding。
const exo41SurfboardHintContent = "proxies:\n  - name: sb-vless\n    type: vless\n    server: sb.example\n    port: 443\n    uuid: 11111111-1111-4111-8111-111111111111\n    tls: true\n    servername: sb.example\n    network: ws\n    ws-opts:\n      path: /ws\n      headers:\n        Host: sb.example\n    packet-encoding: xudp\n"

// exo41SurfboardRealityContent 为 trojan 节点附带 Surfboard 无法安全表达且不可省略的 reality-opts。
const exo41SurfboardRealityContent = "proxies:\n  - name: sb-reality\n    type: trojan\n    server: sb.example\n    port: 443\n    password: secretpass\n    tls: true\n    network: tcp\n    reality-opts:\n      public-key: pubkey\n      short-id: abcd\n"

// exo43SurfboardTrojanTfoContent 为 Surfboard 本就支持 tfo 的 trojan 节点，用于验证开启开关不丢字段。
const exo43SurfboardTrojanTfoContent = "proxies:\n  - name: sb-trojan\n    type: trojan\n    server: sb.example\n    port: 443\n    password: secretpass\n    tls: true\n    tfo: true\n"

// exo43SurfboardAnyTLSTfoContent 为 Surfboard 本就支持 tfo 的 anytls 节点。
const exo43SurfboardAnyTLSTfoContent = "proxies:\n  - name: sb-anytls\n    type: anytls\n    server: sb.example\n    port: 443\n    password: secretpass\n    tls: true\n    tfo: false\n"

// exo43SurfboardMixedContent 同时含已支持的 tfo 与无映射的 client-fingerprint。
const exo43SurfboardMixedContent = "proxies:\n  - name: sb-mixed\n    type: trojan\n    server: sb.example\n    port: 443\n    password: secretpass\n    tls: true\n    tfo: true\n    client-fingerprint: chrome\n"

// TestExportOptions43SupportedFieldsPreserved 验证 includeUnsupportedProxy 开启时不得删除目标已支持字段，
// 且对确实无映射的提示字段仍保留真实差异。
func TestExportOptions43SupportedFieldsPreserved(t *testing.T) {
	s := openApp(t, managerConfig(t))
	// Surfboard trojan/anytls 的 tfo 本就支持，默认与开启开关输出必须逐字节一致。
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"sb-trojan-tfo", exo43SurfboardTrojanTfoContent, "tfo=true"},
		{"sb-anytls-tfo", exo43SurfboardAnyTLSTfoContent, "tfo=false"},
	}
	for _, tc := range cases {
		id := ex36CreateSub(t, s, tc.name, tc.content)
		base := "/api/v1/subscriptions/" + id + "/export?target=surfboard"
		off := exo40Get(s, adminSite, base, managerTestKey)
		on := exo40Get(s, adminSite, base+"&includeUnsupportedProxy=true", managerTestKey)
		if off.Code != http.StatusOK || on.Code != http.StatusOK || off.Body.String() != on.Body.String() {
			t.Fatalf("%s 开启开关改变了已支持字段输出 off=%d %q on=%d %q", tc.name, off.Code, off.Body.String(), on.Code, on.Body.String())
		}
		if !strings.Contains(off.Body.String(), tc.want) {
			t.Fatalf("%s 默认应输出 %s: %q", tc.name, tc.want, off.Body.String())
		}
	}
	// Quantumult X 与 Surge Mac 的 trojan tfo 同样为已支持字段，开启开关输出一致。
	for _, target := range []string{"quantumultx", "surgemac"} {
		id := ex36CreateSub(t, s, "tk-"+target, exo43SurfboardTrojanTfoContent)
		base := "/api/v1/subscriptions/" + id + "/export?target=" + target
		off := exo40Get(s, adminSite, base, managerTestKey)
		on := exo40Get(s, adminSite, base+"&includeUnsupportedProxy=true", managerTestKey)
		if off.Code != http.StatusOK || on.Code != http.StatusOK || off.Body.String() != on.Body.String() {
			t.Fatalf("%s 开启开关改变了已支持字段输出 off=%d %q on=%d %q", target, off.Code, off.Body.String(), on.Code, on.Body.String())
		}
		if !strings.Contains(off.Body.String(), "true") {
			t.Fatalf("%s 默认应输出 tfo 布尔值: %q", target, off.Body.String())
		}
	}
	// 同节点混合已支持与无映射字段：默认严格失败，开启后保留 tfo 并仅省略 client-fingerprint。
	mixedID := ex36CreateSub(t, s, "sb-mixed", exo43SurfboardMixedContent)
	mixedBase := "/api/v1/subscriptions/" + mixedID + "/export?target=surfboard"
	if w := exo40Get(s, adminSite, mixedBase, managerTestKey); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("混合节点默认应严格失败 status=%d body=%s", w.Code, w.Body.String())
	}
	mixedOn := exo40Get(s, adminSite, mixedBase+"&includeUnsupportedProxy=true", managerTestKey)
	if mixedOn.Code != http.StatusOK || !strings.Contains(mixedOn.Body.String(), "tfo=true") || strings.Contains(mixedOn.Body.String(), "client-fingerprint") {
		t.Fatalf("混合节点应保留 tfo 并省略 client-fingerprint status=%d body=%q", mixedOn.Code, mixedOn.Body.String())
	}
}

// TestExportOptions41IncludeUnsupportedProxyHints 验证显式包含只省略目标无映射的可选提示字段，
// 默认仍严格失败，且不可安全省略的字段仍拒绝并给出固定分类。
func TestExportOptions41IncludeUnsupportedProxyHints(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := ex36CreateSub(t, s, "exo41-sb-hint", exo41SurfboardHintContent)
	base := "/api/v1/subscriptions/" + subID + "/export?target=surfboard"

	// 默认与空值都必须保持严格失败，且不得生成任何节点内容。
	for _, query := range []string{"", "&includeUnsupportedProxy="} {
		w := exo40Get(s, adminSite, base+query, managerTestKey)
		if w.Code != http.StatusUnprocessableEntity || strings.Contains(w.Body.String(), "sb-vless") {
			t.Fatalf("默认或空参数必须严格失败 status=%d body=%s", w.Code, w.Body.String())
		}
	}
	// 启用后显式包含节点，仅省略无映射的 packet-encoding 提示字段。
	kept := exo40Get(s, adminSite, base+"&includeUnsupportedProxy=true", managerTestKey)
	if kept.Code != http.StatusOK || !strings.Contains(kept.Body.String(), "sb-vless=vless,sb.example,443") {
		t.Fatalf("启用参数应包含可表达节点 status=%d body=%s", kept.Code, kept.Body.String())
	}
	if strings.Contains(kept.Body.String(), "packet-encoding") || strings.Contains(kept.Body.String(), "xudp") {
		t.Fatalf("无映射提示字段不得被伪造输出: %s", kept.Body.String())
	}
	// 检查分类：默认保持旧分类，启用后可表达节点通过。
	if code := exo40DecodeCheckCode(t, exo40Get(s, adminSite, base+"&check=1", managerTestKey)); code != "field_or_protocol_unsupported" {
		t.Fatalf("默认检查分类=%q", code)
	}
	if w := exo40Get(s, adminSite, base+"&includeUnsupportedProxy=true&check=1", managerTestKey); w.Code != http.StatusOK {
		t.Fatalf("启用后检查应通过 status=%d body=%s", w.Code, w.Body.String())
	}
	// 不可安全省略的 reality-opts 即使启用也必须拒绝，不静默删节点或伪造。
	realityID := ex36CreateSub(t, s, "exo41-sb-reality", exo41SurfboardRealityContent)
	realityBase := "/api/v1/subscriptions/" + realityID + "/export?target=surfboard&includeUnsupportedProxy=true"
	if w := exo40Get(s, adminSite, realityBase, managerTestKey); w.Code != http.StatusUnprocessableEntity || strings.Contains(w.Body.String(), "sb-reality") {
		t.Fatalf("不可省略字段必须拒绝且不泄露节点 status=%d body=%s", w.Code, w.Body.String())
	}
	if code := exo40DecodeCheckCode(t, exo40Get(s, adminSite, realityBase+"&check=1", managerTestKey)); code != "field_or_protocol_unsupported" {
		t.Fatalf("不可省略字段分类=%q", code)
	}
}
