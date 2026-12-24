package manager

import (
	"context"
	"encoding/json"
	"github.com/script-hub-org/script-hub/internal/groups"
	"github.com/script-hub-org/script-hub/internal/subscription"
	"net/http"
	"strings"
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
		h.groupResponse(w, h.groups.Replace(all), 200, all)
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
		h.groupResponse(w, h.groups.Delete(name), 200, nil)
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

// collectionDownload 按最终目标生成完整结果，所有步骤成功后才发送。
func (h *Handler) collectionDownload(w http.ResponseWriter, r *http.Request, p []string) {
	if r.Method != "GET" {
		h.subStoreMethod(w)
		return
	}
	g, ok := h.groups.Get(p[0])
	if !ok || len(p) > 2 {
		h.subStoreFailure(w, ErrNotFound)
		return
	}
	target, ok := downloadTarget(r, p)
	if !ok {
		h.subStoreFailure(w, errSubStoreUnsupported)
		return
	}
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
	rd, err := h.render(Record{}, nodes, "collection:"+digest(g.Name), target)
	if err != nil {
		h.exportError(w, err)
		return
	}
	h.writeExport(w, req, rd, "BYPASS")
}

// downloadTarget 路径目标优先于查询参数，未指定时从 UA 推断。
func downloadTarget(r *http.Request, p []string) (string, bool) {
	target := r.URL.Query().Get("platform")
	if target == "" {
		target = r.URL.Query().Get("target")
	}
	if len(p) == 2 {
		target = p[1]
	}
	if target == "" {
		ua := strings.ToLower(r.UserAgent())
		for _, name := range []string{"surge", "mihomo", "shadowrocket", "egern", "loon"} {
			if strings.Contains(ua, name) {
				target = name
				break
			}
		}
	}
	switch strings.ToLower(target) {
	case "clashmeta", "stash":
		target = "clash"
	case "v2ray":
		target = "shadowrocket"
	}
	return exportTarget("subscriptions", strings.ToLower(target))
}
