package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// configCheckCall 通过 Studio 入口发起配置检查请求并返回响应。
func configCheckCall(t *testing.T, h *Handler, method, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/config-check", strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.Studio(rec, req)
	return rec
}

// configCheckJSON 序列化请求体并发起配置检查调用。
func configCheckJSON(t *testing.T, h *Handler, payload any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return configCheckCall(t, h, http.MethodPost, "application/json", string(raw))
}

// configCheckDecode 解析配置检查的裸响应结构。
func configCheckDecode(t *testing.T, rec *httptest.ResponseRecorder) configCheckResult {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("config-check status=%d body=%s", rec.Code, rec.Body.String())
	}
	var result configCheckResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode config-check response: %v body=%s", err, rec.Body.String())
	}
	return result
}

// configCheckHasIssue 判断问题列表中是否存在指定级别与消息片段。
func configCheckHasIssue(result configCheckResult, severity, fragment string) bool {
	for _, issue := range result.Issues {
		if issue.Severity == severity && strings.Contains(issue.Message, fragment) {
			return true
		}
	}
	return false
}

// TestConfigCheckHandlerValidationAndLimits 验证方法、请求格式、大小与额度限制。
func TestConfigCheckHandlerValidationAndLimits(t *testing.T) {
	h := deviceTestHandler(t, t.TempDir(), testKey)
	if r := configCheckCall(t, h, http.MethodGet, "", ""); r.Code != http.StatusMethodNotAllowed || r.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET must be rejected with Allow header: %d", r.Code)
	}
	if r := configCheckCall(t, h, http.MethodPost, "text/plain", "{}"); r.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("content-type check failed: %d", r.Code)
	}
	for _, body := range []string{"{", `{"format":"mihomo","content":"a","extra":1}`, `{"format":"other","content":""}`, `{"format":"rules","content":""} {}`} {
		if r := configCheckCall(t, h, http.MethodPost, "application/json", body); r.Code != http.StatusBadRequest {
			t.Fatalf("invalid body must be 400: %s -> %d", body, r.Code)
		}
	}
	large := strings.Repeat("a", configCheckMaxContentBytes+1)
	if r := configCheckJSON(t, h, map[string]any{"format": "rules", "content": large}); r.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("content limit failed: %d", r.Code)
	}
	longLine := strings.Repeat("a", configCheckMaxLineBytes+1)
	if r := configCheckJSON(t, h, map[string]any{"format": "rules", "content": longLine}); r.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("line limit failed: %d", r.Code)
	}
	var manyProxies strings.Builder
	manyProxies.WriteString("proxies:\n")
	for i := 0; i <= configCheckMaxProxies; i++ {
		manyProxies.WriteString("  - name: p")
		manyProxies.WriteString(strings.Repeat("x", 1))
		manyProxies.WriteString("\n")
	}
	if r := configCheckJSON(t, h, map[string]any{"format": "mihomo", "content": manyProxies.String()}); r.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("proxy limit failed: %d %s", r.Code, r.Body.String())
	}
	var deep strings.Builder
	for i := 0; i <= configCheckMaxYAMLDepth; i++ {
		deep.WriteString(strings.Repeat(" ", i*2))
		deep.WriteString("k:\n")
	}
	if r := configCheckJSON(t, h, map[string]any{"format": "mihomo", "content": deep.String()}); r.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("depth limit failed: %d %s", r.Code, r.Body.String())
	}
	var aliases strings.Builder
	aliases.WriteString("a: &x 1\nb: [")
	for i := 0; i <= configCheckMaxAliases; i++ {
		if i > 0 {
			aliases.WriteString(",")
		}
		aliases.WriteString("*x")
	}
	aliases.WriteString("]\n")
	if r := configCheckJSON(t, h, map[string]any{"format": "mihomo", "content": aliases.String()}); r.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("alias limit failed: %d %s", r.Code, r.Body.String())
	}
	var manyRules strings.Builder
	for i := 0; i <= configCheckMaxRules; i++ {
		manyRules.WriteString("MATCH,DIRECT\n")
	}
	if r := configCheckJSON(t, h, map[string]any{"format": "rules", "content": manyRules.String()}); r.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("rule limit failed: %d %s", r.Code, r.Body.String())
	}
	for range cap(h.slots) {
		h.slots <- struct{}{}
	}
	h.cfg.Timeout = 30 * 1e6
	if r := configCheckJSON(t, h, map[string]any{"format": "rules", "content": "MATCH,DIRECT\n"}); r.Code != http.StatusGatewayTimeout {
		t.Fatalf("heavy gate saturation must time out: %d %s", r.Code, r.Body.String())
	}
	for range cap(h.slots) {
		<-h.slots
	}
	if r := configCheckJSON(t, h, map[string]any{"format": "rules", "content": "MATCH,DIRECT\n"}); r.Code != http.StatusOK {
		t.Fatalf("gate must release after request: %d", r.Code)
	}
}

// TestConfigCheckMihomoValidAndIssues 验证 Mihomo 结构、DNS、重名、引用与循环检查。
func TestConfigCheckMihomoValidAndIssues(t *testing.T) {
	h := deviceTestHandler(t, t.TempDir(), testKey)
	valid := `mixed-port: 7890
dns:
  enable: true
  ipv6: false
  listen: 0.0.0.0:53
  nameserver:
    - 223.5.5.5
  fallback-filter:
    geoip: true
proxy-providers:
  provider-a:
    type: http
    url: https://example.com/sub
proxies:
  - name: node-a
    type: ss
    server: a.example
    port: 443
  - name: node-b
    type: ss
    server: b.example
    port: 443
proxy-groups:
  - name: Auto
    type: url-test
    proxies: [node-a, DIRECT]
  - name: ProviderGroup
    type: select
    use: [provider-a]
rule-providers:
  ruleset-a:
    type: http
    url: https://example.com/rules
rules:
  - DOMAIN-SUFFIX,example.com,Auto
  - RULE-SET,ruleset-a,ProviderGroup
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - MATCH,ProviderGroup
`
	result := configCheckDecode(t, configCheckJSON(t, h, map[string]any{"format": "mihomo", "content": valid}))
	if !result.Valid || len(result.Issues) != 0 || result.Truncated {
		t.Fatalf("valid mihomo config reported issues: %+v", result)
	}
	secret := "SUPER-SECRET-TOKEN-123"
	invalid := `dns:
  enable: "yes"
  nameserver: 1.1.1.1
  nameserver-policy: [bad]
proxies:
  - name: dup
    password: ` + secret + `
  - name: dup
proxy-groups:
  - name: dup
    type: select
    proxies: [missing]
  - name: empty
    type: select
  - name: cycle-a
    type: select
    proxies: [cycle-b]
  - name: cycle-b
    type: select
    proxies: [cycle-a]
  - name: providerless
    type: select
    use: [nope]
rules:
  - IP-CIDR,999.1.1.1/24,DIRECT
  - IP-CIDR6,10.0.0.0/8,DIRECT
  - DOMAIN,a.example,DIRECT
  - DOMAIN,a.example,DIRECT
  - DOMAIN,b.example,DIRECT
  - DOMAIN,b.example,REJECT
  - MATCH,DIRECT
  - DOMAIN,c.example,DIRECT
  - RULE-SET,missing,DIRECT
  - UNKNOWN,foo,MissingTarget
`
	rec := configCheckJSON(t, h, map[string]any{"format": "mihomo", "content": invalid})
	result = configCheckDecode(t, rec)
	if result.Valid {
		t.Fatalf("invalid mihomo config must be invalid: %+v", result)
	}
	expectations := [][2]string{
		{"error", "DNS 字段"},
		{"error", "代理名称重复"},
		{"error", "策略组名称重复"},
		{"error", "策略组为空"},
		{"error", "未定义的节点或策略组"},
		{"error", "未定义的 provider"},
		{"error", "循环引用"},
		{"error", "CIDR 格式无效"},
		{"error", "CIDR 地址族"},
		{"warning", "规则重复"},
		{"warning", "规则冲突"},
		{"warning", "不可达"},
		{"error", "未定义的规则集"},
		{"error", "未定义的策略组或节点"},
	}
	for _, item := range expectations {
		if !configCheckHasIssue(result, item[0], item[1]) {
			t.Fatalf("missing issue %v in %+v", item, result.Issues)
		}
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("config-check response echoed sensitive content: %s", rec.Body.String())
	}
	syntax := configCheckDecode(t, configCheckJSON(t, h, map[string]any{"format": "mihomo", "content": "a: [unclosed"}))
	if syntax.Valid || !configCheckHasIssue(syntax, "error", "YAML 语法错误") {
		t.Fatalf("syntax error not reported: %+v", syntax)
	}
	root := configCheckDecode(t, configCheckJSON(t, h, map[string]any{"format": "mihomo", "content": "- a\n- b\n"}))
	if root.Valid || !configCheckHasIssue(root, "error", "根节点") {
		t.Fatalf("non-mapping root not reported: %+v", root)
	}
}

// TestConfigCheckRulesFormats 验证逐行、YAML 列表与映射规则检查。
func TestConfigCheckRulesFormats(t *testing.T) {
	h := deviceTestHandler(t, t.TempDir(), testKey)
	plainValid := "# comment\n\nAND,((DOMAIN,a.com),(DOMAIN,b.com)),DIRECT\nDOMAIN-SUFFIX,example.com,DIRECT\nIP-CIDR,192.168.0.0/16,DIRECT,no-resolve\nMATCH,DIRECT\n"
	result := configCheckDecode(t, configCheckJSON(t, h, map[string]any{"format": "rules", "content": plainValid}))
	if !result.Valid || len(result.Issues) != 0 {
		t.Fatalf("valid plain rules reported issues: %+v", result)
	}
	plainInvalid := "DOMAIN,a.com,DIRECT\nDOMAIN,a.com,DIRECT\nDOMAIN,a.com,REJECT\nIP-CIDR,bad,DIRECT\nMATCH,DIRECT\nDOMAIN,after.com,DIRECT\nDOMAIN,onlytwo\n"
	result = configCheckDecode(t, configCheckJSON(t, h, map[string]any{"format": "rules", "content": plainInvalid}))
	if result.Valid || !configCheckHasIssue(result, "warning", "规则重复") || !configCheckHasIssue(result, "warning", "规则冲突") || !configCheckHasIssue(result, "warning", "不可达") || !configCheckHasIssue(result, "error", "CIDR 格式无效") || !configCheckHasIssue(result, "error", "规则语法无效") {
		t.Fatalf("invalid plain rules missing issues: %+v", result)
	}
	yamlList := "- DOMAIN-SUFFIX,example.com,DIRECT\n- MATCH,DIRECT\n"
	result = configCheckDecode(t, configCheckJSON(t, h, map[string]any{"format": "rules", "content": yamlList}))
	if !result.Valid || len(result.Issues) != 0 {
		t.Fatalf("valid YAML list rules reported issues: %+v", result)
	}
	yamlMap := "rules:\n  - MATCH,DIRECT\n  - DOMAIN,x.com,REJECT\n"
	result = configCheckDecode(t, configCheckJSON(t, h, map[string]any{"format": "rules", "content": yamlMap}))
	if !result.Valid || !configCheckHasIssue(result, "warning", "不可达") {
		t.Fatalf("YAML mapping rules check failed: %+v", result)
	}
	yamlBad := "rules:\n  - [unclosed\n"
	result = configCheckDecode(t, configCheckJSON(t, h, map[string]any{"format": "rules", "content": yamlBad}))
	if result.Valid || !configCheckHasIssue(result, "error", "YAML 语法错误") {
		t.Fatalf("YAML syntax error not reported: %+v", result)
	}
}

// TestConfigCheckTruncatedAndNoEcho 验证问题截断与敏感内容不回显。
func TestConfigCheckTruncatedAndNoEcho(t *testing.T) {
	h := deviceTestHandler(t, t.TempDir(), testKey)
	secretDomain := "secret-token.example"
	content := strings.Repeat("DOMAIN,"+secretDomain+",DIRECT\n", configCheckMaxIssues+30)
	rec := configCheckJSON(t, h, map[string]any{"format": "rules", "content": content})
	result := configCheckDecode(t, rec)
	if !result.Valid || !result.Truncated || len(result.Issues) != configCheckMaxIssues {
		t.Fatalf("truncation contract failed: valid=%v truncated=%v issues=%d", result.Valid, result.Truncated, len(result.Issues))
	}
	if strings.Contains(rec.Body.String(), secretDomain) {
		t.Fatalf("response echoed secret domain: %s", rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/config-check", strings.NewReader(`{"format":"rules","content":"MATCH,DIRECT"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	h.Studio(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin request must be rejected: %d", rec.Code)
	}
}
