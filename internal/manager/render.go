package manager

import (
	"bytes"
	"context"
	"errors"
	"github.com/script-hub-org/script-hub/internal/flowinfo"
	"github.com/script-hub-org/script-hub/internal/profile"
	"github.com/script-hub-org/script-hub/internal/scriptvm"
	"github.com/script-hub-org/script-hub/internal/subscription"
	"github.com/script-hub-org/script-hub/internal/types"
	"io"
	"net/http"
	"time"
)

// runScript 每次转换使用独立上下文，超时不覆盖旧结果。
func runScript(ctx context.Context, script string, nodes []subscription.Node) ([]subscription.Node, error) {
	if script == "" {
		return nodes, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return scriptvm.Run(ctx, script, nodes)
}

// resolveTemplateForMode 在 nodes 模式或纯节点目标跳过模板解析，其余模式沿用模板文件引用校验。
func (h *Handler) resolveTemplateForMode(r Record, target, format string) (string, error) {
	if format == exportFormatNodes || exportNodeOnlyTarget(target) {
		return "", nil
	}
	return h.resolveTemplate(r, target)
}

// render 先完整写入计费的临时文件，按目标与可选格式复用真实渲染器；省略格式保持旧语义。
func (h *Handler) render(r Record, nodes []subscription.Node, key, target string, formats ...string) (types.ResponseData, error) {
	return h.renderWith(r, nodes, key, target, exportFormatArgument(formats), exportOptions{})
}

// renderWith 按导出选项渲染：noFlow 跳过流量头，其余选项透传给渲染层。
func (h *Handler) renderWith(r Record, nodes []subscription.Node, key, target, format string, opts exportOptions) (types.ResponseData, error) {
	template, err := h.resolveTemplateForMode(r, target, format)
	if err != nil {
		return types.ResponseData{}, err
	}
	headers := map[string]string{"Content-Type": exportContentType(target)}
	if !opts.NoFlow {
		if v := h.cachedFlow(r.Spec); v != "" {
			headers["Subscription-Userinfo"] = v
		}
	}
	out := types.ResponseData{Status: 200, Headers: headers}
	if h.cfg.Cache == nil {
		var buf bytes.Buffer
		err := profile.WriteMode(&budgetWriter{dst: &buf, left: MaxDocumentBytes}, nodes, target, format, template, opts.profileOptions())
		out.Body = buf.String()
		return out, err
	}
	ws, err := h.cfg.Cache.Workspace(key)
	if err != nil {
		return out, err
	}
	f, err := ws.Create()
	if err != nil {
		ws.Close()
		return out, err
	}
	if err = profile.WriteMode(f, nodes, target, format, template, opts.profileOptions()); err != nil {
		f.Close()
		ws.Close()
		return out, err
	}
	out.File = types.NewFileBody(f.File, 0, f.Size(), ws.Close)
	return out, nil
}

// exportContentType 按目标返回导出响应类型：Clash 系列与 Egern 为 YAML，json 与 singbox 为 JSON。
func exportContentType(target string) string {
	switch target {
	case "clash", "mihomo", "stash", "egern":
		return "application/yaml; charset=utf-8"
	case "json", "singbox":
		return "application/json; charset=utf-8"
	}
	return "text/plain; charset=utf-8"
}

// cachedFlow 复用已下载响应的计量信息，不额外访问远端订阅。
func (h *Handler) cachedFlow(s Spec) string {
	if len(s.URLs) == 0 || h.cfg.Cache == nil {
		return ""
	}
	read := func(_ context.Context, source string, headers map[string]string, _ io.Writer) (int, http.Header, error) {
		rd, ok := h.cfg.Cache.Get(sourceKey(source, headers))
		if !ok {
			return 0, nil, errors.New("no source")
		}
		defer closeBody(rd)
		header := http.Header{}
		header.Set("Subscription-Userinfo", rd.Headers["Subscription-Userinfo"])
		return 200, header, nil
	}
	v, _ := flowinfo.Read(context.Background(), read, s.URLs, s.Headers)
	return v
}

// flowRequest 对缺少缓存的来源使用已有的受限下载器。
func (h *Handler) flowRequest(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != "GET" {
		h.subStoreMethod(w)
		return
	}
	rec, err := h.store.subStoreGet("subscriptions", name)
	if err != nil {
		h.subStoreFailure(w, err)
		return
	}
	if parseExportOptions(r.URL.Query()).NoFlow {
		h.subStoreError(w, http.StatusBadRequest, "NO_FLOW_INFO", "RequestInvalidError", "no flow requested")
		return
	}
	s := rec.Spec
	v := h.cachedFlow(s)
	if v == "" && h.cfg.FetchConditional != nil {
		req, release, ok := h.acquire(w, r)
		if !ok {
			return
		}
		defer release()
		v, _ = flowinfo.Read(req.Context(), h.cfg.FetchConditional, s.URLs, s.Headers)
	}
	fields, err := flowinfo.Parse(v)
	if err != nil || v == "" {
		h.subStoreFailure(w, errSubStoreUnsupported)
		return
	}
	w.Header().Set("Subscription-Userinfo", v)
	h.subStoreSuccess(w, 200, fields)
}
