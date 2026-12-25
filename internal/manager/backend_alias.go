package manager

import (
	"context"
	"net/http"
	"strings"
)

// legacyBackendAliasKey 标记请求来自旧 Backend 密钥内部安全别名入口。
type legacyBackendAliasKey struct{}

// withLegacyBackendAlias 在上下文中标记旧 Backend 密钥别名请求，禁止访问管理侧兼容检查。
func withLegacyBackendAlias(ctx context.Context) context.Context {
	return context.WithValue(ctx, legacyBackendAliasKey{}, true)
}

// legacyBackendAliasRequest 判断当前请求是否来自旧 Backend 密钥别名入口。
func legacyBackendAliasRequest(ctx context.Context) bool {
	legacy, _ := ctx.Value(legacyBackendAliasKey{}).(bool)
	return legacy
}

// legacyAliasRemainder 判断旧 Backend 密钥路径是否仅指向旧业务 API 或下载入口。
func legacyAliasRemainder(r *http.Request, legacyKey string) (string, bool) {
	if legacyKey == "" {
		return "", false
	}
	prefix := "/" + legacyKey + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	if legacyAliasSegment(rest) != "api" && legacyAliasSegment(rest) != "download" {
		return "", false
	}
	if r.URL.RawPath != "" && !strings.HasPrefix(r.URL.RawPath, prefix) {
		return "", false
	}
	return rest, true
}

// legacyAliasSegment 返回相对路径的首段，用于精确限定兼容入口类型。
func legacyAliasSegment(rest string) string {
	if idx := strings.IndexByte(rest, '/'); idx >= 0 {
		return rest[:idx]
	}
	return rest
}

// legacyAliasRawRest 从原始编码路径去掉旧密钥首段，保留其余百分号编码语义。
func legacyAliasRawRest(r *http.Request, legacyKey string) string {
	prefix := "/" + legacyKey + "/"
	if r.URL.RawPath == "" || !strings.HasPrefix(r.URL.RawPath, prefix) {
		return ""
	}
	return strings.TrimPrefix(r.URL.RawPath, prefix)
}

// aliasRequest 构造仅内部使用的请求副本，将首段密钥替换为主密钥后交给现有处理器。
func aliasRequest(r *http.Request, mainKey, rest, rawRest string) *http.Request {
	clone := r.Clone(withLegacyBackendAlias(r.Context()))
	redirected := *r.URL
	redirected.Path = "/" + mainKey + "/" + rest
	if rawRest != "" {
		redirected.RawPath = "/" + mainKey + "/" + rawRest
	} else {
		redirected.RawPath = ""
	}
	clone.URL = &redirected
	return clone
}

// ServeLegacyBackend 安全承接旧 Backend 密钥的旧业务 API 与下载请求。
// 仅在内存中替换首段密钥，保留原始路径编码、查询参数与请求体，且不回写或泄露主密钥。
func (h *Handler) ServeLegacyBackend(w http.ResponseWriter, r *http.Request, legacyKey string) bool {
	if legacyKey == "" || legacyKey == h.cfg.BackendKey {
		return false
	}
	rest, ok := legacyAliasRemainder(r, legacyKey)
	if !ok {
		return false
	}
	h.ServeHTTP(w, aliasRequest(r, h.cfg.BackendKey, rest, legacyAliasRawRest(r, legacyKey)))
	return true
}
