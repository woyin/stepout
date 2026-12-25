package profile

import (
	"errors"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// ErrUnsupportedProxyNotIncludable 表示目标无法安全表达某个节点，且禁止静默丢弃或伪造输出。
var ErrUnsupportedProxyNotIncludable = errors.New("该目标无法保留不支持的协议或字段，未生成任何输出")

// Options 描述原版导出查询参数对应的可选渲染行为，零值保持旧默认输出。
type Options struct {
	// PrettyYAML 使用 2 空格块缩进输出 YAML，默认保持既有 4 空格排版。
	PrettyYAML bool
	// IncludeUnsupportedProxy 启用后把无法安全表达的节点显式归类，而不是退回通用协议提示。
	IncludeUnsupportedProxy bool
}

// optionsArgument 读取可变参数中的渲染选项，省略时保持旧默认行为。
func optionsArgument(options []Options) Options {
	if len(options) == 0 {
		return Options{}
	}
	return options[0]
}

// rejectUnsupportedProxy 在启用包含不支持协议且节点含未实现协议时，
// 把无法安全表达的错误转为固定分类，避免与已知协议的字段校验错误混淆。
func rejectUnsupportedProxy(err error, nodes []subscription.Node, opts Options) error {
	if err == nil || !opts.IncludeUnsupportedProxy {
		return err
	}
	if modeErrorCode(err) != "field_or_protocol_unsupported" {
		return err
	}
	if hasUnsupportedProtocol(nodes) {
		return ErrUnsupportedProxyNotIncludable
	}
	return err
}

// hasUnsupportedProtocol 判断节点集合是否包含 Stepout 未实现的协议。
func hasUnsupportedProtocol(nodes []subscription.Node) bool {
	for _, node := range nodes {
		name, _ := node["type"].(string)
		if !subscription.SupportedProtocol(name) {
			return true
		}
	}
	return false
}
