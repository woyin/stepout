package manager

import (
	"fmt"
	"github.com/script-hub-org/script-hub/internal/grants"
	"github.com/script-hub-org/script-hub/internal/groups"
	"github.com/script-hub-org/script-hub/internal/subextras"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

// initStepout 绑定共享冷转换额度并打开组合订阅与令牌授权目录。
func (h *Handler) initStepout(gate chan struct{}, dir string) error {
	if gate != nil {
		h.slots = gate
	}
	var err error
	h.groups, err = groups.Open(filepath.Join(dir, "collections"))
	if err != nil {
		return err
	}
	if h.grants, err = grants.Open(filepath.Join(dir, "permissions")); err != nil {
		return err
	}
	if h.extras, err = subextras.Open(filepath.Join(dir, "extras")); err != nil {
		return err
	}
	h.personalLinks, err = OpenPersonalLinks(dir)
	return err
}

// dispatchShare 优先处理命名分享令牌，未命中时交由原有 ID 分享处理。
func (h *Handler) dispatchShare(w http.ResponseWriter, r *http.Request, parts []string) {
	if !h.namedShare(w, r, parts) {
		h.share(w, r, parts)
	}
}

// dispatchCompatEntry 分发兼容命名空间下的扩展接口与订阅下载入口。
func (h *Handler) dispatchCompatEntry(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if h.extraRoute(w, r, parts) {
		return true
	}
	if parts[0] == "download" {
		h.subStoreDownload(w, r, parts)
		return true
	}
	return false
}

// validateSpecExtensions 校验脚本、配置模板与模板文件引用的大小限制及资源类型边界。
func validateSpecExtensions(kind string, s Spec) error {
	if len(s.Script) > 128<<10 || len(s.Template) > 1<<20 {
		return ErrLimit
	}
	if s.TemplateFileID != "" {
		if kind != "subscriptions" {
			return fmt.Errorf("%w: only subscriptions may reference a template file", ErrInvalid)
		}
		if s.Template != "" {
			return fmt.Errorf("%w: template and templateFileId cannot be used together", ErrInvalid)
		}
		if !resourceID.MatchString(s.TemplateFileID) {
			return fmt.Errorf("%w: templateFileId must be a resource id", ErrInvalid)
		}
	}
	if kind == "files" && (s.Script != "" || s.Template != "") {
		return ErrInvalid
	}
	return nil
}

// isStudioExtraRoute 判断去除 /api/v1/ 前缀后的路径是否属于扩展兼容接口。
func isStudioExtraRoute(parts []string) bool {
	if len(parts) == 0 {
		return false
	}
	switch parts[0] {
	case "collections", "collection", "tokens", "token", "sub", "access-log":
		return true
	case "download":
		return len(parts) > 1 && parts[1] == "collection"
	}
	return false
}

// Studio 由已验证管理令牌的路由调用，保留原管理接口的同源检查和版本控制。
func (h *Handler) Studio(w http.ResponseWriter, r *http.Request) {
	action, record := auditActionFor(r.Method, r.URL.Path)
	if !record {
		h.studioDispatch(w, r)
		return
	}
	sw := &auditStatusWriter{ResponseWriter: w}
	h.studioDispatch(sw, r)
	status := sw.status
	if status == 0 {
		status = http.StatusOK
	}
	h.recordAuditWrite(r, action, status)
}

// studioDispatch 执行工作台已鉴权请求的实际路由分发与旧接口改写。
func (h *Handler) studioDispatch(w http.ResponseWriter, r *http.Request) {
	if !h.validOrigin(w, r) {
		return
	}
	if h.studioPrecheckRoute(w, r) {
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	parts, escapedOK := studioPathParts(r)
	if !escapedOK {
		parts = strings.Split(strings.Trim(trimmed, "/"), "/")
	}
	if isStudioExtraRoute(parts) {
		route := parts
		if parts[0] != "download" {
			route = append([]string{"api"}, parts...)
		}
		r = r.WithContext(withManagementExport(r.Context()))
		if h.extraRoute(w, r, route) {
			return
		}
	}
	c := r.Clone(r.Context())
	c.URL.Path = "/manage/" + h.cfg.BackendKey + "/api/" + trimmed
	c.URL.RawPath = ""
	h.ServeHTTP(w, c)
}

// studioPathParts 按 EscapedPath 逐段解码，保留组合名称中的斜杠与百分号语义。
func studioPathParts(r *http.Request) ([]string, bool) {
	raw := strings.Trim(strings.TrimPrefix(r.URL.EscapedPath(), "/api/v1/"), "/")
	if raw == "" {
		return nil, true
	}
	parts := strings.Split(raw, "/")
	for i := range parts {
		decoded, err := url.PathUnescape(parts[i])
		if err != nil {
			return nil, false
		}
		parts[i] = decoded
	}
	return parts, true
}

// studioPrecheckRoute 分派工作台专用只读、预检、配置与管理路由，命中时返回 true。
func (h *Handler) studioPrecheckRoute(w http.ResponseWriter, r *http.Request) bool {
	if h.studioResourceRoute(w, r) {
		return true
	}
	return h.studioSystemRoute(w, r)
}

// studioResourceRoute 分派工作台资源与配置类路由，命中时返回 true。
func (h *Handler) studioResourceRoute(w http.ResponseWriter, r *http.Request) bool {
	if isNodesPreviewPath(r.URL.Path) {
		h.subscriptionNodes(w, r)
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/gist/") {
		h.gistRequest(w, r)
		return true
	}
	if r.URL.Path == "/api/v1/personal-links" {
		h.personalLinksStudio(w, r)
		return true
	}
	if r.URL.Path == "/api/v1/clone" {
		h.resourceCloneStudio(w, r)
		return true
	}
	if r.URL.Path == "/api/v1/config-export" {
		h.resourceConfigExportStudio(w, r)
		return true
	}
	return false
}

// studioSystemRoute 分派工作台检查、恢复与系统管理类路由，命中时返回 true。
func (h *Handler) studioSystemRoute(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/api/v1/config-check" {
		h.configCheck(w, r)
		return true
	}
	if r.URL.Path == "/api/v1/restore/preview" {
		h.previewRestore(w, r)
		return true
	}
	if r.URL.Path == "/api/v1/notifications" {
		h.notificationsAPI(w, r)
		return true
	}
	if r.URL.Path == "/api/v1/audit" {
		h.auditAPI(w, r)
		return true
	}
	if isDeviceHealthAdminPath(r.URL.Path) {
		h.deviceHealthStudio(w, r)
		return true
	}
	return false
}

// extraRoute 在旧接口通过鉴权后分派扩展操作，未识别的请求交由原处理器。
func (h *Handler) extraRoute(w http.ResponseWriter, r *http.Request, p []string) bool {
	if len(p) < 2 {
		return false
	}
	if p[0] == "download" && p[1] == "collection" && len(p) >= 3 {
		h.collectionDownload(w, r, p[2:])
		return true
	}
	return p[0] == "api" && h.extraAPIRoute(w, r, p[1:])
}

// extraAPIRoute 分发兼容接口新增的组合、令牌和流量查询路由。
func (h *Handler) extraAPIRoute(w http.ResponseWriter, r *http.Request, p []string) bool {
	switch p[0] {
	case "collections", "collection":
		h.collectionAPI(w, r, p)
	case "token", "tokens":
		h.tokenAPI(w, r, p)
	case "sub":
		if len(p) != 3 || p[1] != "flow" {
			return false
		}
		h.flowRequest(w, r, p[2])
	case "access-log":
		h.accessLogAPI(w, r, p)
	default:
		return h.dispatchExtraSubStore(w, r, p)
	}
	return true
}
