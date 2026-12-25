package profile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/script-hub-org/script-hub/internal/subscription"
	"gopkg.in/yaml.v3"
)

const clashProxiesHeader = "proxies:\n"
const maxTemplateBytes = 8 << 20
const writeChunkBytes = 32 << 10

// Write 将节点按目标格式流式写出；clash/mihomo/stash 支持可选的 Mihomo 模板替换 proxies，
// surge 生成含 [Proxy] 的完整配置，其余目标直接委托给 subscription.Export。
func Write(w io.Writer, nodes []subscription.Node, target, template string, options ...Options) error {
	opts := optionsArgument(options)
	return rejectUnsupportedProxy(writeProfile(w, nodes, target, template, opts), nodes, opts)
}

// writeProfile 按排版选项渲染完整配置目标，错误交由调用层按选项归类。
func writeProfile(w io.Writer, nodes []subscription.Node, target, template string, opts Options) error {
	if w == nil {
		return errors.New("writer is nil")
	}
	normalized := strings.ToLower(strings.TrimSpace(target))
	if isExtraNodeTarget(normalized) {
		return writeExtraNodeTarget(w, nodes, normalized, opts)
	}
	switch normalized {
	case "", "clash", "mihomo", "stash":
		return writeClash(w, nodes, template, opts)
	case "surge":
		return writeSurge(w, nodes, template)
	case "base64":
		return writeBase64(w, nodes)
	default:
		return writeOther(w, nodes, target, opts)
	}
}

// writeOther 将其余目标交给 subscription.Export 并完整写出结果。
func writeOther(w io.Writer, nodes []subscription.Node, target string, opts Options) error {
	out, err := subscription.Export(nodes, target, subscription.ExportOptions{PrettyYAML: opts.PrettyYAML})
	if err != nil {
		return err
	}
	return writeAll(w, out.Body)
}

// writeClash 检查重名后按节点流式生成 Clash YAML，并可用模板替换 proxies 段落。
func writeClash(w io.Writer, nodes []subscription.Node, template string, opts Options) error {
	if err := checkDuplicateNames(nodes); err != nil {
		return err
	}
	prefix, suffix, err := prepareClashTemplate(template)
	if err != nil {
		return err
	}
	if err := writeText(w, prefix); err != nil {
		return err
	}
	if err := writeText(w, clashProxiesHeader); err != nil {
		return err
	}
	if err := streamClashProxies(w, nodes, opts); err != nil {
		return err
	}
	return writeText(w, suffix)
}

// prepareClashTemplate 校验模板并切分出 proxies 前后需要原样保留的文本。
func prepareClashTemplate(template string) (string, string, error) {
	if strings.TrimSpace(template) == "" {
		return "", "", nil
	}
	if len(template) > maxTemplateBytes {
		return "", "", errors.New("template exceeds 8 MiB")
	}
	hasProxies, err := validateClashTemplate(template)
	if err != nil {
		return "", "", err
	}
	prefix, suffix, found, err := splitClashTemplate(template)
	if err != nil {
		return "", "", err
	}
	if hasProxies && !found {
		return "", "", errors.New("template proxies key must use a plain block key")
	}
	if !found {
		return ensureTrailingNewline(template), "", nil
	}
	return prefix, suffix, nil
}

// validateClashTemplate 校验模板为单个 YAML 映射并统计顶层 proxies 键数量。
func validateClashTemplate(template string) (bool, error) {
	var node yaml.Node
	decoder := yaml.NewDecoder(strings.NewReader(template))
	if err := decoder.Decode(&node); err != nil {
		return false, fmt.Errorf("invalid YAML template: %w", err)
	}
	if len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode {
		return false, errors.New("template must be a YAML mapping")
	}
	count := countClashProxies(node.Content[0])
	if count > 1 {
		return false, errors.New("template contains multiple proxies sections")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return false, errors.New("multiple YAML documents are not allowed")
		}
		return false, fmt.Errorf("invalid YAML template: %w", err)
	}
	return count == 1, nil
}

// countClashProxies 统计 YAML 顶层映射中名为 proxies 的键数量。
func countClashProxies(root *yaml.Node) int {
	count := 0
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "proxies" {
			count++
		}
	}
	return count
}

// splitClashTemplate 定位顶层 proxies 段落并返回其前后原文，保留尾随注释与空行。
func splitClashTemplate(template string) (string, string, bool, error) {
	start := -1
	end := len(template)
	suffixCandidate := -1
	offset := 0
	for offset < len(template) {
		lineEnd, next := nextLineBounds(template, offset)
		line := template[offset:lineEnd]
		if start < 0 {
			if isClashProxiesLine(line) {
				start = offset
				end = next
			}
		} else if isTopLevelClashBoundary(line) {
			if suffixCandidate >= 0 {
				end = suffixCandidate
			} else {
				end = offset
			}
			break
		} else if isClashTriviaLine(line) {
			if suffixCandidate < 0 {
				suffixCandidate = offset
			}
		} else {
			suffixCandidate = -1
			end = next
		}
		offset = next
	}
	if start < 0 {
		return "", template, false, nil
	}
	return template[:start], template[end:], true, nil
}

// isClashTriviaLine 判断行是否为顶层空行或列首注释。
func isClashTriviaLine(line string) bool {
	line = strings.TrimSuffix(line, "\r")
	if strings.TrimSpace(line) == "" {
		return true
	}
	return strings.HasPrefix(line, "#")
}

// nextLineBounds 返回从 start 开始的一行结束位置和下一行起点。
func nextLineBounds(s string, start int) (int, int) {
	index := strings.IndexByte(s[start:], '\n')
	if index < 0 {
		return len(s), len(s)
	}
	lineEnd := start + index
	return lineEnd, lineEnd + 1
}

// isClashProxiesLine 判断一行是否为顶层 proxies 键（允许内联值与行尾空格）。
func isClashProxiesLine(line string) bool {
	line = strings.TrimSuffix(line, "\r")
	if !strings.HasPrefix(line, "proxies:") {
		return false
	}
	if len(line) == len("proxies:") {
		return true
	}
	next := line[len("proxies:")]
	return next == ' ' || next == '\t'
}

// isTopLevelClashBoundary 判断一行是否开始下一个顶层键或文档结束标记。
func isTopLevelClashBoundary(line string) bool {
	line = strings.TrimSuffix(line, "\r")
	if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '-' {
		return false
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "---" || trimmed == "..." {
		return true
	}
	if strings.HasPrefix(trimmed, "#") {
		return false
	}
	return strings.IndexByte(trimmed, ':') > 0
}

// ensureTrailingNewline 在非空且未换行的文本末尾补一个换行符。
func ensureTrailingNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// checkDuplicateNames 在写出前检查节点数量上限与跨节点重名。
func checkDuplicateNames(nodes []subscription.Node) error {
	if len(nodes) == 0 || len(nodes) > subscription.MaxNodes {
		return fmt.Errorf("node count must be 1–%d", subscription.MaxNodes)
	}
	seen := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		name, ok := node["name"].(string)
		if !ok || name == "" {
			continue
		}
		if _, duplicate := seen[name]; duplicate {
			return fmt.Errorf("duplicate node name %q; rename or deduplicate before export", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// streamClashProxies 逐个节点调用 subscription.Export 并流式写入 proxies 列表项。
func streamClashProxies(w io.Writer, nodes []subscription.Node, opts Options) error {
	for index, node := range nodes {
		item, err := exportClashNode(node, opts)
		if err != nil {
			return fmt.Errorf("node %d (%s): %w", index+1, clashNodeLabel(node), err)
		}
		if err := writeAll(w, item); err != nil {
			return err
		}
	}
	return nil
}

// exportClashNode 调用单节点 Clash 导出并剥离 proxies 头，返回可直接拼接的列表项。
func exportClashNode(node subscription.Node, opts Options) ([]byte, error) {
	out, err := subscription.Export([]subscription.Node{node}, "clash", subscription.ExportOptions{PrettyYAML: opts.PrettyYAML})
	if err != nil {
		return nil, err
	}
	body := out.Body
	if !bytes.HasPrefix(body, []byte(clashProxiesHeader)) {
		return nil, errors.New("unexpected Clash export format")
	}
	item := body[len(clashProxiesHeader):]
	if len(item) == 0 || item[len(item)-1] != '\n' {
		return nil, errors.New("malformed Clash proxy item")
	}
	return item, nil
}

// clashNodeLabel 返回节点名称，缺失时使用占位标签便于定位错误。
func clashNodeLabel(node subscription.Node) string {
	if name, ok := node["name"].(string); ok && name != "" {
		return name
	}
	return "?"
}

// writeAll 完整写入字节切片，处理短写并拒绝非法写入计数。
func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if n < 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// writeText 分块写入字符串，避免为大型模板一次复制出额外的大块内存。
func writeText(w io.Writer, text string) error {
	for len(text) > 0 {
		size := len(text)
		if size > writeChunkBytes {
			size = writeChunkBytes
		}
		if err := writeAll(w, []byte(text[:size])); err != nil {
			return err
		}
		text = text[size:]
	}
	return nil
}
