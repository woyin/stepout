package manager

import (
	"context"
	"encoding/json"
	"github.com/script-hub-org/script-hub/internal/groups"
	"github.com/script-hub-org/script-hub/internal/subscription"
	"net/http"
)

// collectionAPI 保留原列表、全量替换和单项读写的边界。
func (h *Handler) collectionAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) == 2 && p[0] == "collection" {
		h.oneGroup(w, r, p[1])
		return
	}
	if len(p) != 1 || p[0] != "collections" {
		http.NotFound(w, r)
		return
	}
	h.collectionsAction(w, r)
}

// collectionsAction 处理组合订阅集合的查询、新建与全量替换。
func (h *Handler) collectionsAction(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		h.subStoreSuccess(w, 200, h.groups.List())
	case "POST":
		var g groups.Group
		if h.subStoreDecode(w, r, &g) {
			h.groupResponse(w, h.groups.Create(g), 201, g)
		}
	case "PUT":
		var all []groups.Group
		if !h.subStoreDecode(w, r, &all) {
			return
		}
		if all == nil {
			h.subStoreFailure(w, ErrInvalid)
			return
		}
		removed, _, err := h.groups.ReplaceTracked(all)
		if err == nil {
			h.invalidatePersonalCollections(removed...)
		}
		h.groupResponse(w, err, 200, all)
	default:
		h.subStoreMethod(w)
	}
}

// groupResponse 不向调用方泄露磁盘内部错误。
func (h *Handler) groupResponse(w http.ResponseWriter, err error, status int, data any) {
	if err != nil {
		h.subStoreFailure(w, ErrInvalid)
		return
	}
	h.subStoreSuccess(w, status, data)
}

// oneGroup 单项修改保留未提交的字段。
func (h *Handler) oneGroup(w http.ResponseWriter, r *http.Request, name string) {
	g, ok := h.groups.Get(name)
	if !ok {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	switch r.Method {
	case "GET":
		h.subStoreSuccess(w, 200, g)
	case "PATCH":
		var patch json.RawMessage
		if h.subStoreDecode(w, r, &patch) {
			h.groupResponse(w, h.groups.Patch(name, patch), 200, nil)
		}
	case "DELETE":
		identity, err := h.groups.DeleteWithIdentity(name)
		if err == nil {
			h.invalidatePersonalCollections(identity)
		}
		h.groupResponse(w, err, 200, nil)
	default:
		h.subStoreMethod(w)
	}
}

// gather 按声明顺序执行各子订阅，复用当前额度，避免递归排队。
func (h *Handler) gather(ctx context.Context, g groups.Group) ([]subscription.Node, error) {
	var result []subscription.Node
	for _, name := range g.Subscriptions {
		rec, err := h.store.subStoreGet("subscriptions", name)
		if err != nil {
			return nil, err
		}
		nodes, err := h.readNodes(ctx, rec)
		if err != nil {
			return nil, err
		}
		if len(result)+len(nodes) > subscription.MaxNodes {
			return nil, ErrLimit
		}
		result = append(result, nodes...)
	}
	nodes, err := subscription.Process(result, g.Processing)
	if err != nil {
		return nil, err
	}
	// 组合脚本步骤与订阅路径保持一致：禁用时跳过脚本且保留原脚本配置。
	if stepDisabledByConfig(g.Processing.DisabledSteps, "script") {
		return nodes, nil
	}
	return runScript(ctx, g.Script, nodes)
}

// collectionDownload 按最终目标与格式生成完整结果，所有步骤成功后才发送。
func (h *Handler) collectionDownload(w http.ResponseWriter, r *http.Request, p []string) {
	if r.Method != "GET" {
		h.subStoreMethod(w)
		return
	}
	if len(p) == 0 || len(p) > 2 {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	g, ok := h.groups.Get(p[0])
	if !ok {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	target, format, check, opts, ok := h.parseCollectionMode(w, r, p)
	if !ok {
		return
	}
	if check {
		h.checkCollectionExport(w, r, g, target, format, opts)
		return
	}
	h.serveCollectionExport(w, r, g, target, format, opts)
}

// parseCollectionMode 解析组合下载的检查权限、目标与格式，失败时写兼容错误响应。
func (h *Handler) parseCollectionMode(w http.ResponseWriter, r *http.Request, p []string) (string, string, bool, exportOptions, bool) {
	check, checkErr := parseCheckQuery(r)
	if checkErr != nil {
		h.subStoreFailure(w, errSubStoreUnsupported)
		return "", "", false, exportOptions{}, false
	}
	if check && !managementExportAllowed(r.Context()) {
		h.subStoreFailure(w, errSubStoreUnsupported)
		return "", "", false, exportOptions{}, false
	}
	target, format, modeErr := resolveDownloadMode(r, p, "collections")
	if modeErr != nil {
		if check {
			h.writeExportCheckFail(w, modeErr.code)
			return "", "", false, exportOptions{}, false
		}
		h.subStoreFailure(w, errSubStoreUnsupported)
		return "", "", false, exportOptions{}, false
	}
	return target, format, check, parseExportOptions(r.URL.Query()), true
}

// serveCollectionExport 在重型额度内聚合渲染并流式写出组合导出结果。
func (h *Handler) serveCollectionExport(w http.ResponseWriter, r *http.Request, g groups.Group, target, format string, opts exportOptions) {
	req, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	nodes, err := h.gather(req.Context(), g)
	if err != nil {
		h.exportError(w, err)
		return
	}
	rd, err := h.renderWith(Record{}, nodes, collectionRenderKey(g.Name, target, format, opts), target, format, opts)
	if err != nil {
		h.exportError(w, err)
		return
	}
	h.writeExport(w, req, rd, "BYPASS")
}

// resolveDownloadMode 解析下载类入口的目标与格式，保留缺省 UA 推断与旧别名语义。
func resolveDownloadMode(r *http.Request, p []string, kind string) (string, string, *exportModeError) {
	rawTarget := downloadRequestedTarget(r, p)
	rawFormat := r.URL.Query().Get("format")
	return resolveExportMode(kind, rawTarget, rawFormat, r.UserAgent(), true, true)
}

// collectionRenderKey 把解析后的目标、格式与导出选项纳入组合渲染工作区键，避免并发串味。
func collectionRenderKey(name, target, format string, options ...exportOptions) string {
	return "collection:" + digest(name+"\x00"+target+"\x00"+format+exportOptionsArgument(options).keySuffix())
}
