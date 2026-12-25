package manager

import (
	"net/url"
	"strings"

	"github.com/script-hub-org/script-hub/internal/profile"
)

// exportOptions 保存原版三个导出查询参数解析后的开关，零值等价于未携带任何参数。
type exportOptions struct {
	IncludeUnsupportedProxy bool
	PrettyYAML              bool
	NoFlow                  bool
}

// parseExportOptions 按原版真值语义解析参数：存在非空取值即启用，空值或缺省关闭。
func parseExportOptions(q url.Values) exportOptions {
	return exportOptions{
		IncludeUnsupportedProxy: queryTruthy(q, "includeUnsupportedProxy"),
		PrettyYAML:              queryTruthy(q, "prettyYaml") || queryTruthy(q, "pretty-yaml"),
		NoFlow:                  queryTruthy(q, "noFlow"),
	}
}

// queryTruthy 判断查询参数是否存在非空取值，对应原版 JavaScript 真值判断。
func queryTruthy(q url.Values, key string) bool {
	for _, value := range q[key] {
		if value != "" {
			return true
		}
	}
	return false
}

// keySuffix 返回输出缓存键后缀，零值返回空串以保持旧键逐字节不变。
func (o exportOptions) keySuffix() string {
	var flags strings.Builder
	if o.IncludeUnsupportedProxy {
		flags.WriteString("u")
	}
	if o.PrettyYAML {
		flags.WriteString("p")
	}
	if o.NoFlow {
		flags.WriteString("n")
	}
	if flags.Len() == 0 {
		return ""
	}
	return ":opt=" + flags.String()
}

// profileOptions 转换为渲染层选项，不携带流量开关。
func (o exportOptions) profileOptions() profile.Options {
	return profile.Options{
		PrettyYAML:              o.PrettyYAML,
		IncludeUnsupportedProxy: o.IncludeUnsupportedProxy,
	}
}
