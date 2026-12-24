package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// nodePreviewMaxPage 限制节点预览允许的最大页码，避免分页计算溢出。
const nodePreviewMaxPage = 1000000

// nodePreviewMaxQueryBytes 限制名称搜索关键字长度。
const nodePreviewMaxQueryBytes = 256

// nodePreviewMaxProtocolBytes 限制协议筛选值长度。
const nodePreviewMaxProtocolBytes = 64

// nodePreviewItem 是节点预览响应中的白名单展示字段。
type nodePreviewItem struct {
	Index    int    `json:"index"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Source   int    `json:"source"`
	Rate     string `json:"rate"`
}

// nodePreviewCandidate 保存筛选命中节点的展示信息，倍率仅在分页输出时计算。
type nodePreviewCandidate struct {
	index    int
	name     string
	protocol string
	source   int
}

// nodePreviewResponse 是节点预览接口的裸 JSON 响应结构。
type nodePreviewResponse struct {
	Raw        int                       `json:"raw"`
	Filtered   int                       `json:"filtered"`
	Duplicates int                       `json:"duplicates"`
	Final      int                       `json:"final"`
	Total      int                       `json:"total"`
	Page       int                       `json:"page"`
	PageSize   int                       `json:"pageSize"`
	Protocols  []string                  `json:"protocols"`
	Sources    []int                     `json:"sources"`
	Nodes      []nodePreviewItem         `json:"nodes"`
	Steps      []subscription.StepResult `json:"steps"`
}

// nodeReadTrace 记录节点读取过程中的阶段统计与来源序号。
type nodeReadTrace struct {
	raw        int
	filtered   int
	duplicates int
	final      int
	sources    []int
	steps      []subscription.StepResult
}

// nodePreviewQuery 保存已校验的节点预览查询参数。
type nodePreviewQuery struct {
	page        int
	pageSize    int
	q           string
	protocol    string
	hasProtocol bool
	source      int
	hasSource   bool
	stage       string
}

// isNodesPreviewPath 判断请求路径是否属于管理域节点预览路由。
func isNodesPreviewPath(path string) bool {
	if !strings.HasPrefix(path, "/api/v1/subscriptions/") {
		return false
	}
	rest := strings.TrimPrefix(path, "/api/v1/subscriptions/")
	parts := strings.Split(rest, "/")
	return len(parts) == 2 && parts[0] != "" && parts[1] == "nodes"
}

// nodePreviewID 从节点预览路径中提取订阅资源 ID。
func nodePreviewID(path string) string {
	return strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/subscriptions/"), "/nodes")
}

// subscriptionNodes 处理管理域私有的订阅节点预览请求。
func (h *Handler) subscriptionNodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		h.error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	query, ok := h.parseNodePreviewQuery(w, r)
	if !ok {
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	record, err := h.store.Get("subscriptions", nodePreviewID(r.URL.Path))
	if err != nil {
		h.storeError(w, err)
		return
	}
	ctx := withSourceGuard(gated.Context(), record, false)
	nodes, trace, err := h.readNodesTrackedStage(ctx, record, true, query.stage)
	if err != nil {
		h.exportError(w, err)
		return
	}
	if trace == nil {
		trace = &nodeReadTrace{final: len(nodes)}
	}
	h.json(w, http.StatusOK, buildNodePreview(nodes, trace, query))
}

// parseNodePreviewQuery 严格校验节点预览查询参数，拒绝未知、重复或非法取值。
func (h *Handler) parseNodePreviewQuery(w http.ResponseWriter, r *http.Request) (nodePreviewQuery, bool) {
	q := nodePreviewQuery{page: 1, pageSize: 50}
	for key, list := range r.URL.Query() {
		if len(list) != 1 {
			h.error(w, http.StatusBadRequest, "duplicate query parameter")
			return q, false
		}
		if !h.applyNodePreviewParam(&q, key, list[0], w) {
			return q, false
		}
	}
	return q, true
}

// applyNodePreviewParam 校验并写入单个节点预览查询参数。
func (h *Handler) applyNodePreviewParam(q *nodePreviewQuery, key, value string, w http.ResponseWriter) bool {
	switch key {
	case "page":
		return h.applyNodePreviewPage(q, value, w)
	case "pageSize":
		return h.applyNodePreviewPageSize(q, value, w)
	case "q":
		return h.applyNodePreviewTextParam(&q.q, value, nodePreviewMaxQueryBytes, "q", w)
	case "protocol":
		if !h.applyNodePreviewTextParam(&q.protocol, strings.ToLower(value), nodePreviewMaxProtocolBytes, "protocol", w) {
			return false
		}
		q.hasProtocol = true
		return true
	case "source":
		return h.applyNodePreviewSource(q, value, w)
	case "stage":
		return h.applyNodePreviewStage(q, value, w)
	default:
		h.error(w, http.StatusBadRequest, "unknown query parameter")
		return false
	}
}

// applyNodePreviewPage 校验并写入页码参数。
func (h *Handler) applyNodePreviewPage(q *nodePreviewQuery, value string, w http.ResponseWriter) bool {
	n, ok := parseNodePreviewInt(value, 1, nodePreviewMaxPage)
	if !ok {
		h.error(w, http.StatusBadRequest, "invalid page")
		return false
	}
	q.page = n
	return true
}

// applyNodePreviewPageSize 校验并写入每页数量，超过 100 时按上限裁剪。
func (h *Handler) applyNodePreviewPageSize(q *nodePreviewQuery, value string, w http.ResponseWriter) bool {
	n, ok := parseNodePreviewInt(value, 1, 100)
	if !ok {
		if _, valid := parseNodePreviewInt(value, 1, nodePreviewMaxPage); !valid {
			h.error(w, http.StatusBadRequest, "invalid pageSize")
			return false
		}
		n = 100
	}
	q.pageSize = n
	return true
}

// applyNodePreviewTextParam 校验文本参数长度与控制字符并写入目标字段。
func (h *Handler) applyNodePreviewTextParam(target *string, value string, max int, name string, w http.ResponseWriter) bool {
	if len(value) > max || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		h.error(w, http.StatusBadRequest, "invalid "+name)
		return false
	}
	*target = value
	return true
}

// applyNodePreviewStage 校验并写入阶段预览参数，空值视为非法。
func (h *Handler) applyNodePreviewStage(q *nodePreviewQuery, value string, w http.ResponseWriter) bool {
	if value == "" || subscription.ValidateStage(value) != nil {
		h.error(w, http.StatusBadRequest, "invalid stage")
		return false
	}
	q.stage = value
	return true
}

// applyNodePreviewSource 校验并写入来源序号参数。
func (h *Handler) applyNodePreviewSource(q *nodePreviewQuery, value string, w http.ResponseWriter) bool {
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		h.error(w, http.StatusBadRequest, "invalid source")
		return false
	}
	q.source = n
	q.hasSource = true
	return true
}

// parseNodePreviewInt 解析闭区间内的整数参数。
func parseNodePreviewInt(value string, min, max int) (int, bool) {
	n, err := strconv.Atoi(value)
	if err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}

// readNodesTracked 沿 readNodes 相同的解析、处理与脚本链读取节点并可选记录统计。
func (h *Handler) readNodesTracked(ctx context.Context, r Record, track bool) ([]subscription.Node, *nodeReadTrace, error) {
	return h.readNodesTrackedStage(ctx, r, track, "")
}

// readNodesTrackedStage 按指定阶段读取节点，空阶段保持完整处理链。
func (h *Handler) readNodesTrackedStage(ctx context.Context, r Record, track bool, stage string) ([]subscription.Node, *nodeReadTrace, error) {
	if stage == "" {
		if nodes, ok := ctx.Value(preparedNodesKey{}).([]subscription.Node); ok {
			return nodes, nil, nil
		}
	}
	started := time.Now()
	defer func() { h.stats.observe("parse_process", time.Since(started)) }()
	all, sources, err := h.readSourceNodes(ctx, r, track)
	if err != nil {
		return nil, nil, err
	}
	return h.processTrackedNodes(ctx, r, all, sources, track, stage)
}

// readSourceNodes 解析本地或多 URL 来源节点，并在需要时记录每个节点的来源序号。
func (h *Handler) readSourceNodes(ctx context.Context, r Record, track bool) ([]subscription.Node, []int, error) {
	if r.Spec.Source == "local" {
		nodes, err := subscription.Parse([]byte(r.Spec.Content))
		if err != nil {
			return nil, nil, err
		}
		if !track {
			return nodes, nil, nil
		}
		sources := make([]int, len(nodes))
		for i := range sources {
			sources[i] = 1
		}
		return nodes, sources, nil
	}
	var all []subscription.Node
	var sources []int
	var total int64
	for i, source := range r.Spec.URLs {
		nodes, size, err := h.readRemoteNodes(ctx, r, source, h.cfg.SourceMaxBytes-total)
		if err != nil {
			return nil, nil, fmt.Errorf("source %d: %w", i+1, err)
		}
		total += size
		all = append(all, nodes...)
		if track {
			for range nodes {
				sources = append(sources, i+1)
			}
		}
		if len(all) > subscription.MaxNodes {
			return nil, nil, errors.New("too many combined nodes")
		}
	}
	return all, sources, nil
}

// readRemoteNodes 在剩余字节额度内抓取并解析单个远程来源。
func (h *Handler) readRemoteNodes(ctx context.Context, r Record, source string, left int64) ([]subscription.Node, int64, error) {
	var b bytes.Buffer
	limited := &budgetWriter{dst: &b, left: left}
	if err := h.fetch(ctx, source, r.Spec.Headers, limited); err != nil {
		return nil, 0, err
	}
	nodes, err := subscription.Parse(b.Bytes())
	if err != nil {
		return nil, 0, err
	}
	return nodes, int64(b.Len()), nil
}

// processTrackedNodes 复用订阅处理与脚本链，并在需要时返回阶段统计与来源映射。
func (h *Handler) processTrackedNodes(ctx context.Context, r Record, all []subscription.Node, sources []int, track bool, stage string) ([]subscription.Node, *nodeReadTrace, error) {
	return h.processNodesStaged(ctx, r, all, sources, track, stage)
}

// scriptSourceLookup 建立脚本前节点的完整内容到来源序号的保守映射。
func scriptSourceLookup(before []subscription.Node, sources []int) (map[string]int, map[string]bool) {
	lookup := map[string]int{}
	ambiguous := map[string]bool{}
	for i, node := range before {
		key, ok := nodeIdentityKey(node)
		if !ok {
			continue
		}
		src := 0
		if i < len(sources) {
			src = sources[i]
		}
		if prev, exists := lookup[key]; exists {
			if prev != src {
				ambiguous[key] = true
			}
			continue
		}
		lookup[key] = src
	}
	return lookup, ambiguous
}

// mapScriptSources 在脚本执行后按完整节点内容保守映射来源，无法唯一匹配时记为 0。
func mapScriptSources(before []subscription.Node, sources []int, after []subscription.Node) []int {
	lookup, ambiguous := scriptSourceLookup(before, sources)
	out := make([]int, len(after))
	for i, node := range after {
		key, ok := nodeIdentityKey(node)
		if !ok || ambiguous[key] {
			continue
		}
		if src, exists := lookup[key]; exists {
			out[i] = src
		}
	}
	return out
}

// nodeIdentityKey 生成节点完整内容的稳定 JSON 键，失败时返回 false。
func nodeIdentityKey(node subscription.Node) (string, bool) {
	b, err := json.Marshal(node)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// buildNodePreview 汇总统计、筛选项与分页后的白名单展示节点。
func buildNodePreview(nodes []subscription.Node, trace *nodeReadTrace, query nodePreviewQuery) nodePreviewResponse {
	sources := trace.sources
	if len(sources) != len(nodes) {
		sources = make([]int, len(nodes))
	}
	protocolSet := map[string]bool{}
	sourceSet := map[int]bool{}
	candidates := make([]nodePreviewCandidate, 0, len(nodes))
	for i, node := range nodes {
		name := nodePreviewText(node["name"])
		protocol := strings.ToLower(nodePreviewText(node["type"]))
		source := sources[i]
		protocolSet[protocol] = true
		sourceSet[source] = true
		if !matchesNodePreview(query, name, protocol, source) {
			continue
		}
		candidates = append(candidates, nodePreviewCandidate{index: i + 1, name: name, protocol: protocol, source: source})
	}
	steps := trace.steps
	if steps == nil {
		steps = []subscription.StepResult{}
	}
	return nodePreviewResponse{
		Raw: trace.raw, Filtered: trace.filtered, Duplicates: trace.duplicates, Final: trace.final,
		Total: len(candidates), Page: query.page, PageSize: query.pageSize,
		Protocols: sortedProtocolSet(protocolSet), Sources: sortedSourceSet(sourceSet),
		Nodes: nodePreviewPage(candidates, query), Steps: steps,
	}
}

// matchesNodePreview 判断节点是否命中名称、协议与来源筛选条件。
func matchesNodePreview(query nodePreviewQuery, name, protocol string, source int) bool {
	if query.q != "" && !strings.Contains(strings.ToLower(name), strings.ToLower(query.q)) {
		return false
	}
	if query.hasProtocol && protocol != query.protocol {
		return false
	}
	if query.hasSource && source != query.source {
		return false
	}
	return true
}

// nodePreviewPage 按页码切分命中节点并计算当前页倍率展示值。
func nodePreviewPage(candidates []nodePreviewCandidate, query nodePreviewQuery) []nodePreviewItem {
	start := (query.page - 1) * query.pageSize
	if start > len(candidates) {
		start = len(candidates)
	}
	end := start + query.pageSize
	if end > len(candidates) {
		end = len(candidates)
	}
	items := make([]nodePreviewItem, 0, end-start)
	for _, c := range candidates[start:end] {
		items = append(items, nodePreviewItem{Index: c.index, Name: c.name, Protocol: c.protocol, Source: c.source, Rate: subscription.RateOf(c.name)})
	}
	return items
}

// nodePreviewText 将节点字段安全转换为展示文本。
func nodePreviewText(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

// sortedProtocolSet 返回排序后的协议去重列表。
func sortedProtocolSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// sortedSourceSet 返回排序后的来源序号去重列表。
func sortedSourceSet(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Ints(out)
	return out
}
