package profile

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// optionFixture 含一个未实现协议的 wireguard 节点，用于验证选项错误归类。
const optionFixture = `proxies:
  - name: wg-one
    type: wireguard
    server: wg.example
    port: 51820
`

// TestOptionsArgumentAndProtocolDetection 验证选项缺省与未实现协议识别。
func TestOptionsArgumentAndProtocolDetection(t *testing.T) {
	if got := optionsArgument(nil); got != (Options{}) {
		t.Fatalf("省略选项必须为零值: %+v", got)
	}
	if got := optionsArgument([]Options{{PrettyYAML: true}}); !got.PrettyYAML {
		t.Fatalf("显式选项未生效: %+v", got)
	}
	unknown := mustParseFixture(t, optionFixture)
	if !hasUnsupportedProtocol(unknown) {
		t.Fatal("wireguard 未被识别为未实现协议")
	}
	if hasUnsupportedProtocol(mustParseFixture(t, modeMultiFixture)) {
		t.Fatal("已知协议集合被误判为未实现协议")
	}
}

// TestRejectUnsupportedProxyClassification 验证选项开关与错误分类的边界。
func TestRejectUnsupportedProxyClassification(t *testing.T) {
	unknown := mustParseFixture(t, optionFixture)
	known := mustParseFixture(t, modeMultiFixture)
	plainErr := errors.New("unsupported protocol")
	if got := rejectUnsupportedProxy(plainErr, unknown, Options{}); got != plainErr {
		t.Fatalf("未启用选项不得改写错误: %v", got)
	}
	if got := rejectUnsupportedProxy(nil, unknown, Options{IncludeUnsupportedProxy: true}); got != nil {
		t.Fatalf("成功渲染不得产生错误: %v", got)
	}
	if got := rejectUnsupportedProxy(plainErr, unknown, Options{IncludeUnsupportedProxy: true}); !errors.Is(got, ErrUnsupportedProxyNotIncludable) {
		t.Fatalf("未实现协议应归类为不可包含: %v", got)
	}
	if got := rejectUnsupportedProxy(plainErr, known, Options{IncludeUnsupportedProxy: true}); got != plainErr {
		t.Fatalf("已知协议字段错误不得改写: %v", got)
	}
	if got := rejectUnsupportedProxy(errors.New("duplicate node name"), unknown, Options{IncludeUnsupportedProxy: true}); errors.Is(got, ErrUnsupportedProxyNotIncludable) {
		t.Fatalf("非协议类错误不得改写: %v", got)
	}
	if code := modeErrorCode(ErrUnsupportedProxyNotIncludable); code != "unsupported_proxy_not_includable" {
		t.Fatalf("固定分类码错误: %q", code)
	}
	if code := classifyModeError(ErrUnsupportedProxyNotIncludable); code != "render check failed: unsupported_proxy_not_includable" {
		t.Fatalf("检查分类包装错误: %q", code)
	}
}

// TestWriteModeOptionsPrettyYaml 验证漂亮排版覆盖 Clash 系列与 profile 模式且默认不变。
func TestWriteModeOptionsPrettyYaml(t *testing.T) {
	nodes := mustParseFixture(t, modeMultiFixture)
	var plain, pretty bytes.Buffer
	if err := WriteMode(&plain, nodes, "clash", "nodes", ""); err != nil {
		t.Fatal(err)
	}
	if err := WriteMode(&pretty, nodes, "clash", "nodes", "", Options{PrettyYAML: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain.String(), "\n    - cipher: aes-128-gcm") || !strings.Contains(pretty.String(), "\n  - cipher: aes-128-gcm") {
		t.Fatalf("nodes 模式缩进错误 plain=%.80q pretty=%.80q", plain.String(), pretty.String())
	}
	var plainProfile, prettyProfile bytes.Buffer
	if err := WriteMode(&plainProfile, nodes, "mihomo", "profile", modeClashTemplate); err != nil {
		t.Fatal(err)
	}
	if err := WriteMode(&prettyProfile, nodes, "mihomo", "profile", modeClashTemplate, Options{PrettyYAML: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prettyProfile.String(), "mixed-port: 7890") || !strings.Contains(prettyProfile.String(), "\n  - cipher: aes-128-gcm") {
		t.Fatalf("profile 模式 prettyYaml 未生效: %.120q", prettyProfile.String())
	}
	if !strings.Contains(plainProfile.String(), "\n    - cipher: aes-128-gcm") {
		t.Fatalf("profile 默认排版变化: %.120q", plainProfile.String())
	}
	if _, keys := decodeClashProxies(t, prettyProfile.Bytes()); !keys["rules"] || !keys["proxies"] {
		t.Fatalf("prettyYaml 丢失顶层段落: %v", keys)
	}
}

// TestCheckModeOptionsClassification 验证检查分类在启用选项后区分未实现协议与字段错误。
func TestCheckModeOptionsClassification(t *testing.T) {
	unknown := mustParseFixture(t, optionFixture)
	known := mustParseFixture(t, modeMultiFixture)
	if err := CheckMode(unknown, "surge", "nodes", ""); err == nil || !strings.Contains(err.Error(), "field_or_protocol_unsupported") {
		t.Fatalf("默认检查分类变化: %v", err)
	}
	if err := CheckMode(unknown, "surge", "nodes", "", Options{IncludeUnsupportedProxy: true}); err == nil || !strings.Contains(err.Error(), "unsupported_proxy_not_includable") {
		t.Fatalf("选项检查分类错误: %v", err)
	}
	if err := CheckMode(unknown, "clash", "nodes", "", Options{IncludeUnsupportedProxy: true}); err != nil {
		t.Fatalf("Clash 可安全保留未实现协议节点: %v", err)
	}
	if err := CheckMode(known, "surge", "nodes", "", Options{IncludeUnsupportedProxy: true}); err != nil {
		t.Fatalf("已知协议在选项下仍应通过: %v", err)
	}
	if err := CheckMode(nil, "clash", "nodes", "", Options{IncludeUnsupportedProxy: true}); err == nil || !strings.Contains(err.Error(), "node_count_invalid") {
		t.Fatalf("空节点分类变化: %v", err)
	}
}
