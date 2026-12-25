package manager

import (
	"github.com/script-hub-org/script-hub/internal/grants"
	"net/url"
)

// grantTargets 列出分享链接允许的扁平 target 取值，与公共查询参数契约保持一致。
var grantTargets = map[string]struct{}{
	"auto": {}, "uri": {}, "base64": {}, "clash": {}, "mihomo": {},
	"stash": {}, "surge": {}, "loon": {}, "shadowrocket": {}, "egern": {},
	"surfboard": {}, "quantumultx": {}, "singbox": {}, "json": {}, "surgemac": {}, "v2ray": {},
}

// grantFormats 列出可选 format 取值，空值表示保留旧导出语义。
var grantFormats = map[string]struct{}{"nodes": {}, "profile": {}}

// validateGrantOptions 校验新增 target/format 选项的取值、授权类型与资源存在性。
func (h *Handler) validateGrantOptions(in grantInput, g grants.Grant) error {
	if in.Target == "" && in.Format == "" {
		return nil
	}
	if !validGrantTarget(in.Target) || !validGrantFormat(in.Format) {
		return ErrInvalid
	}
	if g.Kind != "sub" && g.Kind != "col" {
		return ErrInvalid
	}
	if modeErr := validateSignedExportMode(g.Kind, in.Target, in.Format); modeErr != nil {
		return ErrInvalid
	}
	return h.grantResourceExists(g.Kind, g.Name)
}

// validGrantTarget 判断 target 是否为空或属于公共目标枚举。
func validGrantTarget(target string) bool {
	if target == "" {
		return true
	}
	_, ok := grantTargets[target]
	return ok
}

// validGrantFormat 判断 format 是否为空或属于 nodes/profile 枚举。
func validGrantFormat(format string) bool {
	if format == "" {
		return true
	}
	_, ok := grantFormats[format]
	return ok
}

// grantResourceExists 在新选项签发前确认订阅或组合资源确实存在。
func (h *Handler) grantResourceExists(kind, name string) error {
	switch kind {
	case "sub":
		if _, err := h.store.subStoreGet("subscriptions", name); err != nil {
			return ErrInvalid
		}
		return nil
	case "col":
		if _, ok := h.groups.Get(name); !ok {
			return ErrInvalid
		}
		return nil
	default:
		return ErrInvalid
	}
}

// grantPath 构造同源可复制的完整相对分享路径，别名优先且保留全部原参数。
func grantPath(g grants.Grant, target, format string) string {
	base, named := grantBasePath(g)
	q := url.Values{}
	if named {
		q.Set("token", g.Token)
	}
	if target != "" {
		q.Set("target", target)
	}
	if format != "" {
		q.Set("format", format)
	}
	if len(q) == 0 {
		return base
	}
	return base + "?" + q.Encode()
}

// grantBasePath 返回命名分享或别名短链的基础路径及是否需要在查询串携带令牌。
func grantBasePath(g grants.Grant) (string, bool) {
	if g.Alias != "" {
		return "/share/s/" + g.Alias + "/" + g.Token, false
	}
	return "/share/" + g.Kind + "/" + url.PathEscape(g.Name), true
}
