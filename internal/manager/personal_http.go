package manager

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/script-hub-org/script-hub/internal/cache"
	"github.com/script-hub-org/script-hub/internal/groups"
)

// personalLinkRequest 描述个人链接签发或撤销的严格 JSON 请求体。
type personalLinkRequest struct {
	Type     string `json:"type"`
	Resource string `json:"resource"`
}

// personalLinkPathResponse 是签发成功返回的裸 JSON 响应。
type personalLinkPathResponse struct {
	Path string `json:"path"`
}

// personalLinkRevokeResponse 是撤销成功返回的裸 JSON 响应。
type personalLinkRevokeResponse struct {
	OK bool `json:"ok"`
}

// personalLinksStudio 处理仅主管理员同源的个人链接签发与撤销接口。
func (h *Handler) personalLinksStudio(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !personalLinksManagementPath(r) {
		h.error(w, http.StatusNotFound, "not found")
		return
	}
	if scopedAutomation(r.Context()) {
		h.error(w, http.StatusForbidden, "personal links require primary admin")
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "POST, DELETE")
		h.method(w)
		return
	}
	if h.personalLinks == nil {
		h.error(w, http.StatusServiceUnavailable, "personal link storage unavailable")
		return
	}
	var req personalLinkRequest
	if !h.decode(w, r, &req) {
		return
	}
	if !validPersonalLinkRequest(req) {
		h.error(w, http.StatusBadRequest, "invalid personal link request")
		return
	}
	if r.Method == http.MethodPost {
		h.personalLinkIssue(w, req)
		return
	}
	h.personalLinkRevoke(w, r, req)
}

// personalLinksManagementPath 校验管理接口固定路径且不接受查询串或编码歧义。
func personalLinksManagementPath(r *http.Request) bool {
	return r.URL.Path == "/api/v1/personal-links" && r.URL.RawPath == "" && r.URL.Opaque == "" && r.URL.RawQuery == ""
}

// validPersonalLinkRequest 校验请求类型与资源标识格式。
func validPersonalLinkRequest(req personalLinkRequest) bool {
	return personalLinkValidateResource(req.Type, req.Resource) == nil
}

// personalLinkIssue 按资源类型执行存在性校验并签发个人链接。
func (h *Handler) personalLinkIssue(w http.ResponseWriter, req personalLinkRequest) {
	if req.Type == PersonalLinkKindSub {
		h.personalLinkIssueSub(w, req.Resource)
		return
	}
	h.personalLinkIssueCol(w, req.Resource)
}

// personalLinkIssueSub 校验订阅存在后签发订阅个人链接。
func (h *Handler) personalLinkIssueSub(w http.ResponseWriter, resource string) {
	if _, err := h.store.Meta("subscriptions", resource); err != nil {
		h.personalLinkStoreFailure(w, err)
		return
	}
	link, err := h.personalLinks.EnsureSubscription(resource)
	if err != nil {
		h.personalLinkCoreFailure(w, err)
		return
	}
	if _, err = h.store.Meta("subscriptions", resource); err != nil {
		_ = h.personalLinks.InvalidateSubscription(resource)
		h.personalLinkStoreFailure(w, err)
		return
	}
	h.json(w, http.StatusOK, personalLinkPathResponse{Path: link.Path})
}

// personalLinkIssueCol 按组合稳定身份签发个人链接并避免删除重建期间继承。
func (h *Handler) personalLinkIssueCol(w http.ResponseWriter, resource string) {
	identity, ok, err := h.groups.EnsureIdentity(resource)
	if err != nil {
		h.error(w, http.StatusServiceUnavailable, "personal link storage unavailable")
		return
	}
	if !ok {
		h.error(w, http.StatusNotFound, "resource not found")
		return
	}
	link, err := h.personalLinks.EnsureCollectionIdentity(identity)
	if err != nil {
		h.personalLinkCoreFailure(w, err)
		return
	}
	if _, ok = h.groups.GetByIdentity(identity); !ok {
		_ = h.personalLinks.InvalidateCollectionIdentity(identity)
		h.error(w, http.StatusNotFound, "resource not found")
		return
	}
	h.json(w, http.StatusOK, personalLinkPathResponse{Path: link.Path})
}

// personalLinkRevoke 按资源稳定身份原子撤销个人链接。
func (h *Handler) personalLinkRevoke(w http.ResponseWriter, r *http.Request, req personalLinkRequest) {
	if req.Type == PersonalLinkKindSub {
		h.personalLinkRevokeResource(w, PersonalLinkKindSub, req.Resource)
		return
	}
	if identity, ok := h.groups.Identity(req.Resource); ok {
		h.personalLinkRevokeResource(w, PersonalLinkKindCol, personalLinkCollectionResource(identity))
		return
	}
	h.json(w, http.StatusOK, personalLinkRevokeResponse{OK: true})
}

// personalLinkRevokeResource 撤销指定内部资源键的个人链接并返回固定响应。
func (h *Handler) personalLinkRevokeResource(w http.ResponseWriter, kind, resource string) {
	if _, err := h.personalLinks.RevokeResource(kind, resource); err != nil {
		h.personalLinkCoreFailure(w, err)
		return
	}
	h.json(w, http.StatusOK, personalLinkRevokeResponse{OK: true})
}

// personalLinkStoreFailure 将资源存在性查询错误映射为不含内部细节的响应。
func (h *Handler) personalLinkStoreFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		h.error(w, http.StatusNotFound, "resource not found")
		return
	}
	h.error(w, http.StatusServiceUnavailable, "management storage unavailable")
}

// personalLinkCoreFailure 将个人链接核心错误映射为固定脱敏响应。
func (h *Handler) personalLinkCoreFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrPersonalLinkInput):
		h.error(w, http.StatusBadRequest, "invalid personal link request")
	case errors.Is(err, ErrPersonalLinkNotFound):
		h.error(w, http.StatusNotFound, "resource not found")
	case errors.Is(err, ErrPersonalLinkLimit):
		h.error(w, http.StatusInsufficientStorage, "personal link limit exceeded")
	default:
		h.error(w, http.StatusServiceUnavailable, "personal link storage unavailable")
	}
}

// personalShare 处理公开只读 GET /share/p/{opaque}/{token} 个人链接。
func (h *Handler) personalShare(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		h.rejectPersonalShare(w, r)
		return
	}
	opaque, token, ok := personalSharePath(r)
	if !ok {
		h.rejectPersonalShare(w, r)
		return
	}
	rawTarget, format, opts, ok := personalShareQuery(r)
	if !ok {
		h.rejectPersonalShareQuery(w, r)
		return
	}
	if _, _, modeErr := resolveExportMode("subscriptions", rawTarget, format, r.UserAgent(), false, true); modeErr != nil {
		h.rejectPersonalShareQuery(w, r)
		return
	}
	binding, ok := h.personalBinding(opaque, token)
	if !ok {
		h.rejectPersonalShare(w, r)
		return
	}
	h.dispatchPersonalShare(w, r, opaque, token, binding, rawTarget, format, opts)
}

// dispatchPersonalShare 按绑定资源类别解析最终目标并分发只读导出。
func (h *Handler) dispatchPersonalShare(w http.ResponseWriter, r *http.Request, opaque, token string, binding PersonalLinkBinding, rawTarget, format string, opts exportOptions) {
	kind := "subscriptions"
	if binding.Kind == PersonalLinkKindCol {
		kind = "collections"
	}
	target, resolved, modeErr := resolveExportMode(kind, rawTarget, format, r.UserAgent(), false, true)
	if modeErr != nil {
		h.rejectPersonalShareQuery(w, r)
		return
	}
	if binding.Kind == PersonalLinkKindSub {
		h.servePersonalSubscription(w, r, opaque, token, target, resolved, opts)
		return
	}
	if binding.Kind == PersonalLinkKindCol {
		h.servePersonalCollection(w, r, opaque, token, target, resolved, opts)
		return
	}
	h.rejectPersonalShare(w, r)
}

// personalSharePath 严格解析个人链接路径段并拒绝编码歧义与额外段。
func personalSharePath(r *http.Request) (string, string, bool) {
	if r.URL.RawPath != "" || r.URL.Opaque != "" || !strings.HasPrefix(r.URL.Path, "/share/p/") {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/share/p/"), "/")
	if len(parts) != 2 || !personalLinkOpaqueID.MatchString(parts[0]) || !personalLinkTokenValue.MatchString(parts[1]) {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// personalShareQuery 严格校验公开个人链接仅接受白名单单值参数与 nodes 格式，
// 并解析原版三个导出查询选项。
func personalShareQuery(r *http.Request) (string, string, exportOptions, bool) {
	if r.URL.RawQuery == "" {
		return "auto", exportFormatNodes, exportOptions{}, true
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return "", "", exportOptions{}, false
	}
	for key, list := range values {
		if !validPersonalShareParam(key, list) {
			return "", "", exportOptions{}, false
		}
	}
	rawTarget := values.Get("target")
	if rawTarget == "" {
		rawTarget = "auto"
	}
	return rawTarget, exportFormatNodes, parseExportOptions(values), true
}

// validPersonalShareParam 判断单个查询参数是否在白名单内且为唯一合法值。
func validPersonalShareParam(key string, list []string) bool {
	if len(list) != 1 {
		return false
	}
	switch key {
	case "target", "includeUnsupportedProxy", "prettyYaml", "pretty-yaml", "noFlow":
		return true
	case "format":
		return list[0] == exportFormatNodes
	default:
		return false
	}
}

// personalBinding 解析并校验个人链接凭据，任何异常统一关闭式拒绝。
func (h *Handler) personalBinding(opaque, token string) (PersonalLinkBinding, bool) {
	if h.personalLinks == nil {
		return PersonalLinkBinding{}, false
	}
	binding, err := h.personalLinks.Resolve(opaque, token)
	if err != nil || (binding.Kind != PersonalLinkKindSub && binding.Kind != PersonalLinkKindCol) {
		return PersonalLinkBinding{}, false
	}
	return binding, true
}

// personalSubscriptionMeta 在凭据有效时确认订阅仍存在并返回小型元数据。
func (h *Handler) personalSubscriptionMeta(opaque, token string) (resourceMeta, bool) {
	binding, ok := h.personalBinding(opaque, token)
	if !ok || binding.Kind != PersonalLinkKindSub || binding.Incarnation != "" {
		return resourceMeta{}, false
	}
	meta, err := h.store.Meta("subscriptions", binding.Resource)
	if err != nil {
		return resourceMeta{}, false
	}
	return meta, true
}

// personalCollectionFor 在凭据有效时按持久稳定身份解析当前组合名称。
func (h *Handler) personalCollectionFor(opaque, token string) (groups.Group, bool) {
	binding, ok := h.personalBinding(opaque, token)
	if !ok || binding.Kind != PersonalLinkKindCol {
		return groups.Group{}, false
	}
	identity, ok := strings.CutPrefix(binding.Resource, personalLinkGroupPrefix)
	if !ok || !personalLinkGroupID.MatchString(identity) {
		return groups.Group{}, false
	}
	g, ok := h.groups.GetByIdentity(identity)
	return g, ok
}

// servePersonalSubscription 在真实额度与缓存下复用管理器订阅导出流程。
func (h *Handler) servePersonalSubscription(w http.ResponseWriter, r *http.Request, opaque, token, target, format string, opts exportOptions) {
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Timeout)
	defer cancel()
	r = r.WithContext(ctx)
	if h.personalSubscriptionCache(w, r, opaque, token, target, format, opts) {
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	meta, ok := h.personalSubscriptionMeta(opaque, token)
	if !ok {
		h.rejectPersonalShare(w, r)
		return
	}
	record, err := h.store.Get("subscriptions", meta.Summary.ID)
	if err != nil {
		h.rejectPersonalShare(w, r)
		return
	}
	rd, state, err := h.export(gated.Context(), record, target, false, format, opts)
	if err != nil {
		h.personalExportError(w, err)
		return
	}
	releaseRead, err := h.readPermit(ctx)
	if err != nil {
		closeBody(rd)
		h.personalExportError(w, err)
		return
	}
	defer releaseRead()
	release()
	release = nil
	current, ok := h.personalSubscriptionMeta(opaque, token)
	if !ok {
		closeBody(rd)
		h.rejectPersonalShare(w, r)
		return
	}
	if revision(current.record()) != revision(record) {
		closeBody(rd)
		h.error(w, http.StatusConflict, "resource changed during export")
		return
	}
	h.accessLog.record(true, "sub", record.Spec.Name)
	h.writeExport(w, r, rd, state)
}

// personalSubscriptionCache 在受限读通道尝试返回与管理导出相同的缓存成品。
func (h *Handler) personalSubscriptionCache(w http.ResponseWriter, r *http.Request, opaque, token, target, format string, opts exportOptions) bool {
	if h.cfg.Cache == nil {
		return false
	}
	release, err := h.readPermit(r.Context())
	if err != nil {
		h.personalExportError(w, err)
		return true
	}
	defer release()
	meta, ok := h.personalSubscriptionMeta(opaque, token)
	if !ok {
		h.rejectPersonalShare(w, r)
		return true
	}
	rd, hit := h.cfg.Cache.Get(outputKeyMode(meta.record(), target, format, opts))
	if !hit {
		return false
	}
	h.stats.outputHits.Add(1)
	h.accessLog.record(true, "sub", meta.Summary.Name)
	h.writeExport(w, r, rd, "HIT")
	return true
}

// servePersonalCollection 在真实额度下复用管理器组合聚合与渲染流程。
func (h *Handler) servePersonalCollection(w http.ResponseWriter, r *http.Request, opaque, token, target, format string, opts exportOptions) {
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Timeout)
	defer cancel()
	r = r.WithContext(ctx)
	if _, ok := h.personalCollectionFor(opaque, token); !ok {
		h.rejectPersonalShare(w, r)
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	g, ok := h.personalCollectionFor(opaque, token)
	if !ok {
		h.rejectPersonalShare(w, r)
		return
	}
	nodes, err := h.gather(gated.Context(), g)
	if err != nil {
		h.personalExportError(w, err)
		return
	}
	rd, err := h.renderWith(Record{}, nodes, collectionRenderKey(g.Name, target, format, opts), target, format, opts)
	if err != nil {
		h.personalExportError(w, err)
		return
	}
	if _, ok = h.personalCollectionFor(opaque, token); !ok {
		closeBody(rd)
		h.rejectPersonalShare(w, r)
		return
	}
	h.accessLog.record(true, "col", g.Name)
	h.writeExport(w, gated, rd, "BYPASS")
}

// personalExportError 将公开个人链接导出失败映射为固定脱敏错误，不回显原始错误文本。
func (h *Handler) personalExportError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		h.error(w, http.StatusGatewayTimeout, "export timed out")
	case errors.Is(err, context.Canceled):
		h.error(w, http.StatusRequestTimeout, "export cancelled")
	case errors.Is(err, cache.ErrCapacity), errors.Is(err, cache.ErrUnavailable):
		h.error(w, http.StatusServiceUnavailable, "export disk space unavailable")
	default:
		h.error(w, http.StatusUnprocessableEntity, "resource export failed")
	}
}

// rejectPersonalShare 记录不含输入的失败访问并统一返回 404。
func (h *Handler) rejectPersonalShare(w http.ResponseWriter, r *http.Request) {
	h.accessLog.record(false, "", "")
	http.NotFound(w, r)
}

// rejectPersonalShareQuery 记录不含输入的失败访问并返回固定 400 错误。
func (h *Handler) rejectPersonalShareQuery(w http.ResponseWriter, r *http.Request) {
	h.accessLog.record(false, "", "")
	h.error(w, http.StatusBadRequest, "invalid personal link request")
}
