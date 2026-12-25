package profile

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/script-hub-org/script-hub/internal/subscription"
	"gopkg.in/yaml.v3"
)

// FormatNodes 表示适合订阅导入的纯节点内容，FormatProfile 表示仅完整配置目标可用的 profile 输出。
const (
	FormatNodes   = "nodes"
	FormatProfile = "profile"
)

// WriteMode 按 format 渲染节点：省略 format 时完全沿用旧 Write 语义；nodes 只输出纯节点订阅内容，
// profile 仅支持可完整渲染的目标；auto 目标需由调用方按 User-Agent 先行解析。
func WriteMode(w io.Writer, nodes []subscription.Node, target, format, template string, options ...Options) error {
	opts := optionsArgument(options)
	return rejectUnsupportedProxy(writeMode(w, nodes, target, format, template, opts), nodes, opts)
}

// writeMode 按格式与排版选项渲染，错误交由调用层按选项归类。
func writeMode(w io.Writer, nodes []subscription.Node, target, format, template string, opts Options) error {
	if w == nil {
		return errors.New("writer is nil")
	}
	if strings.EqualFold(strings.TrimSpace(target), "auto") {
		return errors.New("target auto must be resolved from request User-Agent before rendering")
	}
	normFormat := strings.ToLower(strings.TrimSpace(format))
	normTarget := resolveModeTarget(target)
	if normFormat == "" {
		if isExtraNodeTarget(normTarget) {
			return writeNodesMode(w, nodes, normTarget, template, opts)
		}
		return writeProfile(w, nodes, target, template, opts)
	}
	switch normFormat {
	case FormatNodes:
		return writeNodesMode(w, nodes, normTarget, template, opts)
	case FormatProfile:
		return writeProfileMode(w, nodes, normTarget, template, opts)
	default:
		return fmt.Errorf("unsupported format %q; expected nodes or profile", normFormat)
	}
}

// resolveModeTarget 归一化目标并在省略时回退到 Clash。
func resolveModeTarget(target string) string {
	normalized := strings.ToLower(strings.TrimSpace(target))
	if normalized == "" {
		return "clash"
	}
	return normalized
}

// writeNodesMode 输出纯节点订阅内容：Surge 为外部代理列表行，Loon 为仅 [Proxy] 段落，Clash 系列为 proxies YAML。
func writeNodesMode(w io.Writer, nodes []subscription.Node, target, template string, opts Options) error {
	if strings.TrimSpace(template) != "" {
		return errors.New("template is not supported in nodes mode")
	}
	if err := checkDuplicateNames(nodes); err != nil {
		return err
	}
	if isExtraNodeTarget(target) {
		return writeExtraNodeTarget(w, nodes, target, opts)
	}
	switch target {
	case "clash", "mihomo", "stash":
		return writeClash(w, nodes, "", opts)
	case "surge":
		return streamSurgeProxies(w, nodes)
	case "base64":
		return writeBase64(w, nodes)
	case "loon", "egern", "uri", "shadowrocket":
		return writeOther(w, nodes, target, opts)
	default:
		return fmt.Errorf("unknown target %q", target)
	}
}

// extraNodeTargets 列出第35批新增的纯节点目标；这些目标只输出节点内容，不支持模板与完整配置。
var extraNodeTargets = map[string]bool{
	"surfboard": true, "quantumultx": true, "singbox": true,
	"json": true, "surgemac": true, "v2ray": true,
}

// isExtraNodeTarget 判断归一化目标是否属于新增纯节点目标。
func isExtraNodeTarget(target string) bool {
	return extraNodeTargets[target]
}

// writeExtraNodeTarget 将新增纯节点目标委托给 subscription 专用渲染器，不输出完整配置段落。
func writeExtraNodeTarget(w io.Writer, nodes []subscription.Node, target string, opts Options) error {
	switch target {
	case "json":
		return subscription.WriteJSONNodes(w, nodes)
	case "singbox":
		return subscription.WriteSingBoxNodes(w, nodes)
	case "surfboard", "quantumultx", "surgemac", "v2ray":
		return subscription.WriteExtraNodes(w, nodes, target, subscription.ExportOptions{IncludeUnsupportedProxy: opts.IncludeUnsupportedProxy})
	default:
		return fmt.Errorf("unknown target %q", target)
	}
}

// writeProfileMode 仅在存在真实完整配置渲染器时输出 profile，其余目标明确拒绝而不伪装降级。
func writeProfileMode(w io.Writer, nodes []subscription.Node, target, template string, opts Options) error {
	switch target {
	case "surge":
		return writeSurge(w, nodes, template)
	case "clash", "mihomo", "stash":
		if err := checkClashProfileTemplate(template); err != nil {
			return err
		}
		return writeClash(w, nodes, template, opts)
	default:
		return fmt.Errorf("target %q has no full-profile renderer; use format=nodes", target)
	}
}

// writeBase64 复用 URI 转换器将明文节点列表按标准 Base64 编码写出。
func writeBase64(w io.Writer, nodes []subscription.Node) error {
	out, err := subscription.Export(nodes, "uri")
	if err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(out.Body)
	return writeText(w, encoded)
}

// checkClashProfileTemplate 校验 Clash 系列 profile 模板非空、合法且包含 proxies 之外的配置段落。
func checkClashProfileTemplate(template string) error {
	if strings.TrimSpace(template) == "" {
		return errors.New("profile mode requires a full config template for clash/mihomo/stash")
	}
	if len(template) > maxTemplateBytes {
		return errors.New("template exceeds 8 MiB")
	}
	if _, err := validateClashTemplate(template); err != nil {
		return err
	}
	root, err := clashTemplateRoot(template)
	if err != nil {
		return err
	}
	for index := 0; index+1 < len(root.Content); index += 2 {
		if root.Content[index].Value != "proxies" {
			return nil
		}
	}
	return errors.New("profile mode requires a full config template with sections beyond proxies")
}

// clashTemplateRoot 解析模板并返回顶层 YAML 映射节点。
func clashTemplateRoot(template string) (*yaml.Node, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(template), &node); err != nil {
		return nil, fmt.Errorf("invalid YAML template: %w", err)
	}
	if len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("template must be a YAML mapping")
	}
	return node.Content[0], nil
}

// CheckMode 以空写入器流式复用 WriteMode 校验输出，仅返回不含凭据与节点名的安全分类提示。
func CheckMode(nodes []subscription.Node, target, format, template string, options ...Options) error {
	err := WriteMode(io.Discard, nodes, target, format, template, options...)
	if err == nil {
		return nil
	}
	return errors.New(classifyModeError(err))
}

// modeErrorRule 定义错误文本到无凭据安全分类的匹配规则。
type modeErrorRule struct {
	needles  []string
	category string
}

var modeErrorRules = []modeErrorRule{
	{[]string{"template exceeds"}, "template_too_large"},
	{[]string{"template is not supported"}, "template_not_supported"},
	{[]string{"profile mode requires"}, "template_required"},
	{[]string{"template"}, "template_invalid"},
	{[]string{"node count"}, "node_count_invalid"},
	{[]string{"duplicate node name"}, "duplicate_node_name"},
	{[]string{"unsupported format"}, "format_unsupported"},
	{[]string{"target auto"}, "target_not_resolved"},
	{[]string{"unknown target"}, "target_unsupported"},
	{[]string{"full-profile renderer"}, "profile_unsupported"},
	{[]string{"unsupported", "not implemented", "no portable", "no verified", "cannot be preserved", "requires", "has no ", "must be", "invalid", "cannot safely", "delimiter", "missing", "required", "not supported"}, "field_or_protocol_unsupported"},
}

// classifyModeError 将渲染错误映射为固定安全分类，不回显任何原始错误文本。
func classifyModeError(err error) string {
	return "render check failed: " + modeErrorCode(err)
}

// modeErrorCode 提取不含凭据的固定安全分类码，供选项归类与检查响应共用。
func modeErrorCode(err error) string {
	if errors.Is(err, ErrUnsupportedProxyNotIncludable) {
		return "unsupported_proxy_not_includable"
	}
	message := strings.ToLower(err.Error())
	for _, rule := range modeErrorRules {
		if containsAny(message, rule.needles) {
			return rule.category
		}
	}
	return "render_invalid"
}

// containsAny 判断文本是否包含任意关键词。
func containsAny(text string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}
