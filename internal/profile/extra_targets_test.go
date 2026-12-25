package profile

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// extraTargetFixture 是同时兼容第35批六种纯节点目标的合成最小节点集。
const extraTargetFixture = `proxies:
  - name: SS-A
    type: ss
    server: ss.example
    port: 443
    cipher: aes-256-gcm
    password: ss-secret
  - name: Trojan-A
    type: trojan
    server: trojan.example
    port: 443
    password: trojan-secret
    tls: true
    sni: tls.example
`

// extraTargetList 列出第35批新增的六种规范纯节点目标。
var extraTargetList = []string{"surfboard", "quantumultx", "singbox", "json", "surgemac", "v2ray"}

// TestExtraTargetsWriteAndModeNodes 验证六种新目标在旧 Write、nodes 模式与缺省 format 下只输出节点内容。
func TestExtraTargetsWriteAndModeNodes(t *testing.T) {
	nodes := mustParseFixture(t, extraTargetFixture)
	for _, target := range extraTargetList {
		var legacy, modeLegacy, modeNodes bytes.Buffer
		if err := Write(&legacy, nodes, target, ""); err != nil {
			t.Fatalf("%s 旧 Write 失败: %v", target, err)
		}
		if err := WriteMode(&modeLegacy, nodes, target, "", ""); err != nil {
			t.Fatalf("%s 缺省 format 失败: %v", target, err)
		}
		if err := WriteMode(&modeNodes, nodes, target, "nodes", ""); err != nil {
			t.Fatalf("%s nodes 模式失败: %v", target, err)
		}
		if !bytes.Equal(legacy.Bytes(), modeLegacy.Bytes()) || !bytes.Equal(legacy.Bytes(), modeNodes.Bytes()) {
			t.Fatalf("%s 缺省 nodes 输出不一致", target)
		}
		assertExtraTargetBody(t, target, legacy.String())
	}
}

// assertExtraTargetBody 断言各新目标的节点输出形态且不含完整配置段落。
func assertExtraTargetBody(t *testing.T, target, body string) {
	t.Helper()
	for _, forbidden := range []string{"[General]", "[Proxy]", "[server_local]", "proxy-groups:", "rules:"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("%s 节点输出不应包含 %s: %.200s", target, forbidden, body)
		}
	}
	switch target {
	case "surfboard":
		if !strings.Contains(body, "SS-A=ss,ss.example,443,") || !strings.Contains(body, "Trojan-A=trojan,trojan.example,443,") {
			t.Fatalf("surfboard 行格式错误: %s", body)
		}
	case "quantumultx":
		if !strings.Contains(body, "shadowsocks=ss.example:443,") || !strings.Contains(body, "trojan=trojan.example:443,") || !strings.Contains(body, "tag=SS-A") {
			t.Fatalf("quantumultx 行格式错误: %s", body)
		}
	case "surgemac":
		if !strings.Contains(body, "SS-A=ss,ss.example,443,") || !strings.Contains(body, "Trojan-A=trojan,trojan.example,443,") {
			t.Fatalf("surgemac 行格式错误: %s", body)
		}
	case "v2ray":
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
		if err != nil || !strings.Contains(string(decoded), "trojan://") {
			t.Fatalf("v2ray 应为 Base64 URI 列表: %v %.120s", err, body)
		}
	case "json":
		var list []map[string]any
		if err := json.Unmarshal([]byte(body), &list); err != nil || len(list) != 2 {
			t.Fatalf("json 应为节点对象数组: %v %.200s", err, body)
		}
		if !strings.HasPrefix(body, "[\n  {") || strings.Contains(body, "proxies") {
			t.Fatalf("json 输出结构错误: %.120s", body)
		}
	case "singbox":
		var doc struct {
			Outbounds []map[string]any `json:"outbounds"`
			Endpoints []any            `json:"endpoints"`
		}
		if err := json.Unmarshal([]byte(body), &doc); err != nil || len(doc.Outbounds) != 2 || doc.Endpoints == nil {
			t.Fatalf("singbox 输出结构错误: %v %.200s", err, body)
		}
		if !strings.Contains(body, `"outbounds": [`) || !strings.Contains(body, `"endpoints": []`) {
			t.Fatalf("singbox 缺少顶层字段: %.120s", body)
		}
	}
}

// TestExtraTargetsV2RayMatchesLegacyShadowrocket 验证规范 v2ray 与旧 shadowrocket 输出字节一致。
func TestExtraTargetsV2RayMatchesLegacyShadowrocket(t *testing.T) {
	nodes := mustParseFixture(t, extraTargetFixture)
	var v2ray, shadow bytes.Buffer
	if err := Write(&v2ray, nodes, "v2ray", ""); err != nil {
		t.Fatalf("v2ray 失败: %v", err)
	}
	if err := Write(&shadow, nodes, "shadowrocket", ""); err != nil {
		t.Fatalf("shadowrocket 失败: %v", err)
	}
	if v2ray.String() != shadow.String() {
		t.Fatalf("v2ray 应与旧 shadowrocket 输出一致")
	}
}

// TestExtraTargetsRejectProfileAndTemplate 验证新目标明确拒绝完整配置与模板。
func TestExtraTargetsRejectProfileAndTemplate(t *testing.T) {
	nodes := mustParseFixture(t, extraTargetFixture)
	for _, target := range extraTargetList {
		var buf bytes.Buffer
		err := WriteMode(&buf, nodes, target, "profile", "")
		if err == nil || buf.Len() != 0 || !strings.Contains(err.Error(), "full-profile") {
			t.Fatalf("%s profile 应明确拒绝: err=%v len=%d", target, err, buf.Len())
		}
		if err := CheckMode(nodes, target, "profile", ""); err == nil || !strings.Contains(err.Error(), "profile_unsupported") {
			t.Fatalf("%s profile 检查应返回 profile_unsupported: %v", target, err)
		}
		buf.Reset()
		if err := WriteMode(&buf, nodes, target, "nodes", "rules: []"); err == nil || buf.Len() != 0 {
			t.Fatalf("%s nodes 模式不应接受模板", target)
		}
		buf.Reset()
		if err := WriteMode(&buf, nodes, target, "", "rules: []"); err == nil || buf.Len() != 0 {
			t.Fatalf("%s 缺省 nodes 语义不应接受模板", target)
		}
	}
}

// TestExtraTargetsCheckModeValidAndSafeErrors 验证新目标检查通过、错误分类固定且不泄露凭据。
func TestExtraTargetsCheckModeValidAndSafeErrors(t *testing.T) {
	nodes := mustParseFixture(t, extraTargetFixture)
	for _, target := range extraTargetList {
		for _, format := range []string{"nodes", ""} {
			if err := CheckMode(nodes, target, format, ""); err != nil {
				t.Fatalf("%s/%q 应通过检查: %v", target, format, err)
			}
		}
		if err := CheckMode(nil, target, "nodes", ""); err == nil || !strings.Contains(err.Error(), "node_count_invalid") {
			t.Fatalf("%s 空节点应返回 node_count_invalid: %v", target, err)
		}
		dup := []subscription.Node{nodes[0], nodes[0]}
		if err := CheckMode(dup, target, "nodes", ""); err == nil || !strings.Contains(err.Error(), "duplicate_node_name") {
			t.Fatalf("%s 重名应返回 duplicate_node_name: %v", target, err)
		}
	}
	badPort := subscription.Node{
		"name": "SECRETNODENAME", "type": "ss", "server": "s.example", "port": 0,
		"cipher": "aes-128-gcm", "password": "SECRETPASSWORDVALUE",
	}
	ssTFO := subscription.Node{
		"name": "SECRETNODENAME", "type": "ss", "server": "s.example", "port": 443,
		"cipher": "aes-128-gcm", "password": "SECRETPASSWORDVALUE", "tfo": true,
	}
	tuicNode := subscription.Node{
		"name": "SECRETNODENAME", "type": "tuic", "server": "c.example", "port": 443,
		"uuid": "u-1", "password": "SECRETPASSWORDVALUE", "tls": true,
	}
	grpcTrojan := subscription.Node{
		"name": "SECRETNODENAME", "type": "trojan", "server": "t.example", "port": 443,
		"password": "SECRETPASSWORDVALUE", "tls": true, "network": "grpc",
		"grpc-opts": map[string]any{"grpc-service-name": "svc"},
	}
	socksTLS := subscription.Node{
		"name": "SECRETNODENAME", "type": "socks5", "server": "k.example", "port": 1080,
		"tls": true, "sni": "s.example",
	}
	cases := []struct {
		target string
		node   subscription.Node
		want   string
	}{
		{"surfboard", ssTFO, "field_or_protocol_unsupported"},
		{"quantumultx", tuicNode, "field_or_protocol_unsupported"},
		{"surgemac", grpcTrojan, "field_or_protocol_unsupported"},
		{"v2ray", tuicNode, "field_or_protocol_unsupported"},
		{"singbox", socksTLS, "field_or_protocol_unsupported"},
		{"json", badPort, "field_or_protocol_unsupported"},
	}
	for _, tc := range cases {
		err := CheckMode([]subscription.Node{tc.node}, tc.target, "nodes", "")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s 应返回安全分类 %s: %v", tc.target, tc.want, err)
		}
		if strings.Contains(err.Error(), "SECRETNODENAME") || strings.Contains(err.Error(), "SECRETPASSWORDVALUE") {
			t.Fatalf("%s 错误泄露凭据或节点名: %v", tc.target, err)
		}
	}
	if err := CheckMode(nodes, "unknown-target", "nodes", ""); err == nil || !strings.Contains(err.Error(), "target_unsupported") {
		t.Fatalf("未知目标应返回 target_unsupported: %v", err)
	}
}
