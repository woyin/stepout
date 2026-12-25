package subscription

import (
	"bytes"
	"strings"

	"gopkg.in/yaml.v3"
)

// supportedProtocols 列出 Stepout 已实现并按目标严格校验的协议名。
var supportedProtocols = map[string]bool{
	"ss": true, "trojan": true, "vmess": true, "vless": true, "http": true,
	"socks5": true, "hysteria2": true, "tuic": true, "anytls": true,
}

// SupportedProtocol 判断协议名是否属于 Stepout 已实现的协议，用于区分不支持协议与字段校验失败。
func SupportedProtocol(name string) bool {
	return supportedProtocols[strings.ToLower(name)]
}

// ExportOptions 描述原版导出查询参数对应的可选渲染行为，零值保持旧默认输出。
type ExportOptions struct {
	// PrettyYAML 使用 2 空格块缩进输出 YAML，默认保持既有 4 空格排版。
	PrettyYAML bool
	// IncludeUnsupportedProxy 显式包含目标无映射但可安全省略可选提示字段的节点。
	IncludeUnsupportedProxy bool
}

// omittableHintFields 列出各目标默认可安全省略的可选提示字段候选，协议、传输、凭据与安全校验字段不在其中；
// 具体协议下目标本就支持并会输出的字段见 supportedHintFields，启用开关时不得省略。
var omittableHintFields = map[string]map[string]bool{
	"surfboard":   {"packet-encoding": true, "client-fingerprint": true, "tfo": true, "up": true},
	"quantumultx": {"packet-encoding": true, "client-fingerprint": true, "up": true},
	"surgemac":    {"packet-encoding": true, "up": true},
}

// supportedHintFields 记录候选提示字段中某目标某协议实际支持并会输出的字段；
// 启用 includeUnsupportedProxy 时这些字段必须保留，不得静默删除。
var supportedHintFields = map[string]map[string]map[string]bool{
	"surfboard": {
		"trojan": {"tfo": true},
		"anytls": {"tfo": true},
	},
}

// hintFieldsToOmit 计算具体目标与协议下确实无法表达、可安全省略的提示字段集合。
func hintFieldsToOmit(target, protocol string) map[string]bool {
	hints := omittableHintFields[target]
	if len(hints) == 0 {
		return nil
	}
	supported := supportedHintFields[target][protocol]
	out := make(map[string]bool, len(hints))
	for field := range hints {
		if !supported[field] {
			out[field] = true
		}
	}
	return out
}

// omitUnsupportedHints 在显式启用包含不支持代理时复制节点，仅按目标与协议移除确实无法表达的提示字段；
// 目标已支持的字段与其余不支持字段保持原样，由既有严格校验处理，避免伪造协议、传输或安全参数。
func omitUnsupportedHints(nodes []Node, target string) []Node {
	if len(omittableHintFields[target]) == 0 {
		return nodes
	}
	out := make([]Node, len(nodes))
	for i, node := range nodes {
		copied := cloneNode(node)
		for field := range hintFieldsToOmit(target, text(node["type"])) {
			delete(copied, field)
		}
		out[i] = copied
	}
	return out
}

// marshalProxiesYAML 按排版选项序列化 proxies 文档：默认沿用 yaml.Marshal，
// PrettyYAML 时改用 2 空格块缩进且不改变键顺序与取值语义。
func marshalProxiesYAML(proxies any, pretty bool) ([]byte, error) {
	if !pretty {
		return yaml.Marshal(map[string]any{"proxies": proxies})
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(map[string]any{"proxies": proxies}); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// exportOptionsArgument 读取可变参数中的导出选项，省略时保持旧默认行为。
func exportOptionsArgument(options []ExportOptions) ExportOptions {
	if len(options) == 0 {
		return ExportOptions{}
	}
	return options[0]
}
