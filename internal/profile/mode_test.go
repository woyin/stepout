package profile

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/subscription"
	"gopkg.in/yaml.v3"
)

const modeMultiFixture = `proxies:
  - name: SS-A
    type: ss
    server: 2001:db8::1
    port: 443
    cipher: aes-128-gcm
    password: ss-secret
  - name: HTTP-A
    type: http
    server: http.example
    port: 8080
    username: user-a
    password: http-secret
  - name: SOCKS-A
    type: socks5
    server: socks.example
    port: 1080
    username: user-b
    password: socks-secret
  - name: Trojan-A
    type: trojan
    server: trojan.example
    port: 443
    password: trojan-secret
    sni: tls.example
  - name: VMess-A
    type: vmess
    server: vmess.example
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    cipher: auto
    alterId: 0
    tls: true
    servername: vmess.example
    network: ws
    ws-opts:
      path: /ws
      headers:
        Host: cdn.example
  - name: VLESS-A
    type: vless
    server: vless.example
    port: 443
    uuid: 22222222-2222-2222-2222-222222222222
    tls: true
    servername: vless.example
  - name: HY2-A
    type: hysteria2
    server: hy2.example
    port: 8443
    password: hy2-secret
    sni: hy2.example
`

const modeClashTemplate = `mixed-port: 7890
proxies:
  - name: old
    type: ss
proxy-groups:
  - name: Proxy
    type: select
    proxies:
      - SS-A
rules:
  - MATCH,Proxy
dns:
  enable: true
`

// decodeClashProxies 解析 Clash 系列 YAML 输出并返回 proxies 节点数量与顶层键。
func decodeClashProxies(t *testing.T, body []byte) (int, map[string]bool) {
	t.Helper()
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("invalid YAML: %v", err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(body, &raw); err != nil {
		t.Fatalf("invalid raw YAML: %v", err)
	}
	keys := make(map[string]bool, len(raw))
	for k := range raw {
		keys[k] = true
	}
	return len(doc.Proxies), keys
}

// TestWriteModeLegacyMatchesWrite 验证省略 format 时与旧 Write 输出完全一致。
func TestWriteModeLegacyMatchesWrite(t *testing.T) {
	nodes := mustParseFixture(t, modeMultiFixture)
	cases := []struct{ target, template string }{
		{"clash", ""},
		{"mihomo", modeClashTemplate},
		{"surge", ""},
		{"surge", "[General]\nloglevel = notify\n[Proxy]\nold = ss, x, 1\n[Rule]\nFINAL,DIRECT\n"},
		{"loon", ""},
		{"egern", ""},
		{"uri", ""},
		{"shadowrocket", ""},
		{"base64", ""},
		{"stash", ""},
	}
	for _, tc := range cases {
		var legacy, mode bytes.Buffer
		if err := Write(&legacy, nodes, tc.target, tc.template); err != nil {
			t.Fatalf("legacy %s: %v", tc.target, err)
		}
		if err := WriteMode(&mode, nodes, tc.target, "", tc.template); err != nil {
			t.Fatalf("mode %s: %v", tc.target, err)
		}
		if !bytes.Equal(legacy.Bytes(), mode.Bytes()) {
			t.Fatalf("%s 省略 format 输出与旧 Write 不一致", tc.target)
		}
	}
}

// TestWriteModeNodesPureContent 验证 nodes 模式为各目标输出纯节点订阅内容。
func TestWriteModeNodesPureContent(t *testing.T) {
	nodes := mustParseFixture(t, modeMultiFixture)
	for _, target := range []string{"clash", "mihomo", "stash"} {
		var buf bytes.Buffer
		if err := WriteMode(&buf, nodes, target, "nodes", ""); err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		count, keys := decodeClashProxies(t, buf.Bytes())
		if count != len(nodes) || len(keys) != 1 || !keys["proxies"] {
			t.Fatalf("%s nodes 输出应为纯 proxies YAML: keys=%v count=%d", target, keys, count)
		}
	}

	var surge bytes.Buffer
	if err := WriteMode(&surge, nodes, "surge", "nodes", ""); err != nil {
		t.Fatal(err)
	}
	surgeBody := surge.String()
	for _, forbidden := range []string{"[General]", "[Proxy]", "[Proxy Group]", "[Rule]", "FINAL,PROXY"} {
		if strings.Contains(surgeBody, forbidden) {
			t.Fatalf("surge 外部代理列表不应包含 %s: %s", forbidden, surgeBody)
		}
	}
	if lines := strings.Count(strings.TrimSuffix(surgeBody, "\n"), "\n") + 1; lines != len(nodes) {
		t.Fatalf("surge 节点行数错误: %d", lines)
	}
	if !strings.Contains(surgeBody, "SS-A = ss, 2001:db8::1, 443") {
		t.Fatalf("surge 节点格式错误: %s", surgeBody)
	}

	var loon bytes.Buffer
	if err := WriteMode(&loon, nodes, "loon", "nodes", ""); err != nil {
		t.Fatal(err)
	}
	loonBody := loon.String()
	if !strings.HasPrefix(loonBody, "[Proxy]\n") {
		t.Fatalf("loon 节点订阅应含 [Proxy] 头: %s", loonBody)
	}
	for _, forbidden := range []string{"[General]", "[Proxy Group]", "[Rule]"} {
		if strings.Contains(loonBody, forbidden) {
			t.Fatalf("loon 节点订阅不应包含 %s", forbidden)
		}
	}
	if lines := strings.Count(strings.TrimSuffix(loonBody, "\n"), "\n") + 1; lines != len(nodes)+1 {
		t.Fatalf("loon 节点行数错误: %d", lines)
	}

	var uri bytes.Buffer
	if err := WriteMode(&uri, nodes, "uri", "nodes", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Count(strings.TrimSuffix(uri.String(), "\n"), "\n")+1 != len(nodes) || !strings.Contains(uri.String(), "trojan://") {
		t.Fatalf("uri 明文输出错误: %s", uri.String())
	}

	var b64 bytes.Buffer
	if err := WriteMode(&b64, nodes, "base64", "nodes", ""); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(b64.String(), "\n"))
	if err != nil {
		t.Fatalf("base64 非标准编码: %v", err)
	}
	if string(decoded) != uri.String() {
		t.Fatalf("base64 解码内容与 URI 明文不一致")
	}

	var shadow bytes.Buffer
	if err := WriteMode(&shadow, nodes, "shadowrocket", "nodes", ""); err != nil {
		t.Fatal(err)
	}
	shadowDecoded, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(shadow.String(), "\n"))
	if err != nil {
		t.Fatalf("shadowrocket 编码错误: %v", err)
	}
	if string(shadowDecoded) != uri.String() {
		t.Fatalf("shadowrocket 解码内容与 URI 明文不一致")
	}

	var egern bytes.Buffer
	if err := WriteMode(&egern, nodes, "egern", "nodes", ""); err != nil {
		t.Fatal(err)
	}
	count, keys := decodeClashProxies(t, egern.Bytes())
	if count != len(nodes) || len(keys) != 1 || !keys["proxies"] {
		t.Fatalf("egern nodes 输出错误: keys=%v count=%d", keys, count)
	}
}

// TestWriteModeProfileSupportMatrix 验证 profile 模式只支持可完整渲染的目标。
func TestWriteModeProfileSupportMatrix(t *testing.T) {
	nodes := mustParseFixture(t, modeMultiFixture)
	for _, target := range []string{"loon", "egern", "uri", "base64", "shadowrocket"} {
		var buf bytes.Buffer
		err := WriteMode(&buf, nodes, target, "profile", "")
		if err == nil || buf.Len() != 0 || !strings.Contains(err.Error(), "full-profile") {
			t.Fatalf("%s profile 应明确拒绝: err=%v len=%d", target, err, buf.Len())
		}
	}
	var surge bytes.Buffer
	if err := WriteMode(&surge, nodes, "surge", "profile", ""); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[General]", "[Proxy]", "[Proxy Group]", "[Rule]", "FINAL,PROXY"} {
		if !strings.Contains(surge.String(), want) {
			t.Fatalf("surge profile 缺少 %s", want)
		}
	}
	for _, target := range []string{"clash", "mihomo", "stash"} {
		var buf bytes.Buffer
		if err := WriteMode(&buf, nodes, target, "profile", ""); err == nil {
			t.Fatalf("%s profile 无模板应失败", target)
		}
		buf.Reset()
		if err := WriteMode(&buf, nodes, target, "profile", "proxies: []\n"); err == nil {
			t.Fatalf("%s profile 仅 proxies 模板应失败", target)
		}
		buf.Reset()
		if err := WriteMode(&buf, nodes, target, "profile", modeClashTemplate); err != nil {
			t.Fatalf("%s profile 模板失败: %v", target, err)
		}
		body := buf.String()
		for _, want := range []string{"mixed-port: 7890", "proxy-groups:", "rules:", "dns:"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s profile 丢失模板内容 %s", target, want)
			}
		}
		if strings.Contains(body, "name: old") {
			t.Fatalf("%s profile 未替换旧 proxies", target)
		}
	}
	var surgeTmpl bytes.Buffer
	if err := WriteMode(&surgeTmpl, nodes, "surge", "profile", "[General]\nloglevel = notify\n[Proxy]\nold = ss, x, 1\n[Rule]\nFINAL,DIRECT\n"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(surgeTmpl.String(), "old = ss") || !strings.Contains(surgeTmpl.String(), "FINAL,DIRECT") {
		t.Fatalf("surge 模板替换错误: %s", surgeTmpl.String())
	}
}

// TestWriteModeRejectsInvalidOptions 验证模板、格式、目标与重名在写出前被拒绝。
func TestWriteModeRejectsInvalidOptions(t *testing.T) {
	nodes := mustParseFixture(t, modeMultiFixture)
	cases := []struct{ target, format, template string }{
		{"clash", "nodes", "rules: []"},
		{"surge", "nodes", "rules: []"},
		{"loon", "profile", ""},
		{"auto", "nodes", ""},
		{"clash", "yaml", ""},
		{"unknown-target", "nodes", ""},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		if err := WriteMode(&buf, nodes, tc.target, tc.format, tc.template); err == nil || buf.Len() != 0 {
			t.Fatalf("%+v 应在写出前失败", tc)
		}
	}
	dup := []subscription.Node{nodes[0], nodes[0]}
	var buf bytes.Buffer
	if err := WriteMode(&buf, dup, "surge", "nodes", ""); err == nil || buf.Len() != 0 {
		t.Fatal("重名节点应在写出前失败")
	}
	if err := WriteMode(nil, nodes, "clash", "nodes", ""); err == nil {
		t.Fatal("nil writer 应失败")
	}
}

// TestCheckModeStreamingAndSafeErrors 验证 CheckMode 复用实际渲染并返回无凭据分类错误。
func TestCheckModeStreamingAndSafeErrors(t *testing.T) {
	nodes := mustParseFixture(t, modeMultiFixture)
	valid := []struct{ target, format, template string }{
		{"clash", "nodes", ""},
		{"mihomo", "nodes", ""},
		{"stash", "nodes", ""},
		{"surge", "nodes", ""},
		{"loon", "nodes", ""},
		{"egern", "nodes", ""},
		{"uri", "nodes", ""},
		{"base64", "nodes", ""},
		{"shadowrocket", "nodes", ""},
		{"surge", "profile", ""},
		{"clash", "profile", modeClashTemplate},
		{"mihomo", "profile", modeClashTemplate},
		{"stash", "profile", modeClashTemplate},
		{"clash", "", ""},
	}
	for _, tc := range valid {
		if err := CheckMode(nodes, tc.target, tc.format, tc.template); err != nil {
			t.Fatalf("%+v 应通过检查: %v", tc, err)
		}
	}
	invalid := []struct{ target, format, template, want string }{
		{"loon", "profile", "", "profile_unsupported"},
		{"uri", "profile", "", "profile_unsupported"},
		{"auto", "nodes", "", "target_not_resolved"},
		{"auto", "", "", "target_not_resolved"},
		{"clash", "yaml", "", "format_unsupported"},
		{"unknown-target", "nodes", "", "target_unsupported"},
		{"clash", "profile", "", "template_required"},
		{"clash", "profile", "proxies: []\n", "template_required"},
		{"clash", "profile", "proxies: [", "template_invalid"},
		{"clash", "nodes", "rules: []", "template_not_supported"},
	}
	for _, tc := range invalid {
		err := CheckMode(nodes, tc.target, tc.format, tc.template)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%+v 应返回 %s: err=%v", tc, tc.want, err)
		}
	}
	if err := CheckMode(nil, "clash", "nodes", ""); err == nil || !strings.Contains(err.Error(), "node_count_invalid") {
		t.Fatalf("空节点应返回 node_count_invalid: %v", err)
	}
	dup := []subscription.Node{nodes[0], nodes[0]}
	if err := CheckMode(dup, "clash", "nodes", ""); err == nil || !strings.Contains(err.Error(), "duplicate_node_name") {
		t.Fatalf("重名应返回 duplicate_node_name: %v", err)
	}
	secretNode := subscription.Node{
		"name": "SECRETNODENAME", "type": "ss", "server": "secret.example", "port": 443,
		"cipher": "aes-128-gcm", "password": "SECRETPASSWORDVALUE", "plugin": "obfs",
	}
	for _, target := range []string{"surge", "loon", "egern", "uri", "shadowrocket", "base64"} {
		err := CheckMode([]subscription.Node{nodes[0], secretNode}, target, "nodes", "")
		if err == nil || !strings.Contains(err.Error(), "field_or_protocol_unsupported") {
			t.Fatalf("%s 未知字段应返回安全分类: %v", target, err)
		}
		if strings.Contains(err.Error(), "SECRETNODENAME") || strings.Contains(err.Error(), "SECRETPASSWORDVALUE") {
			t.Fatalf("%s 错误不得泄露凭据或节点名: %v", target, err)
		}
	}
	badClash := subscription.Node{
		"name": "SECRETNODENAME", "type": "ss", "server": "secret.example", "port": 0,
		"cipher": "aes-128-gcm", "password": "SECRETPASSWORDVALUE",
	}
	for _, target := range []string{"clash", "mihomo", "stash"} {
		err := CheckMode([]subscription.Node{nodes[0], badClash}, target, "nodes", "")
		if err == nil || !strings.Contains(err.Error(), "field_or_protocol_unsupported") {
			t.Fatalf("%s 非法端口应返回安全分类: %v", target, err)
		}
		if strings.Contains(err.Error(), "SECRETNODENAME") || strings.Contains(err.Error(), "SECRETPASSWORDVALUE") {
			t.Fatalf("%s 错误不得泄露凭据或节点名: %v", target, err)
		}
	}
}
