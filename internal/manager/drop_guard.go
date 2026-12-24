package manager

import (
	"bytes"
	"errors"
	"strconv"
	"time"

	"github.com/script-hub-org/script-hub/internal/subscription"
	"github.com/script-hub-org/script-hub/internal/types"
)

// guardNodeCountHeader 在最后有效版本缓存头中保存节点数量，避免重复读取正文。
const guardNodeCountHeader = "X-Stepout-Guard-Nodes"

// parseGuardedSource 校验正文并返回真实解析出的有效节点数量。
func parseGuardedSource(data []byte, contentType string) (int, error) {
	if guardHTMLContentType(contentType) || guardLooksLikeHTML(data) {
		return 0, errors.New("subscription source returned HTML")
	}
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))) == 0 {
		return 0, errors.New("subscription source is empty")
	}
	nodes, err := subscription.Parse(data)
	if err != nil {
		return 0, errors.New("subscription source is not parseable")
	}
	return len(nodes), nil
}

// guardDropExceeded 判断节点数量是否严格超过允许的下降百分比。
func guardDropExceeded(last, current, maxDropPercent int) bool {
	if maxDropPercent <= 0 || last <= 0 || current >= last {
		return false
	}
	return (last-current)*100 > maxDropPercent*last
}

// cloneGuardHeaders 复制缓存头并写入最后有效版本的节点数量。
func cloneGuardHeaders(in map[string]string, nodes int) map[string]string {
	out := make(map[string]string, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	if nodes > 0 {
		out[guardNodeCountHeader] = strconv.Itoa(nodes)
	} else {
		delete(out, guardNodeCountHeader)
	}
	return out
}

// guardLifetimesFor 按验证时间计算新鲜期与受策略上限约束的保留期。
func guardLifetimesFor(cfg Config, rd types.ResponseData, maxStaleSeconds int) (time.Duration, time.Duration) {
	validated, ok := parseSourceValidatedAt(rd.Headers)
	if !ok {
		return 0, 0
	}
	return guardLifetimesAt(cfg, validated, maxStaleSeconds)
}

// guardStaleLimit 仅允许策略缩短现有回退保留上限，绝不延长。
func guardStaleLimit(base time.Duration, maxStaleSeconds int) time.Duration {
	if maxStaleSeconds <= 0 {
		return base
	}
	limit := time.Duration(maxStaleSeconds) * time.Second
	if limit < base {
		return limit
	}
	return base
}

// lastValidNodeCount 读取当前资源该源最后有效版本的节点数量。
func (h *Handler) lastValidNodeCount(cfg sourceGuardConfig, source string, headers map[string]string) int {
	if h.cfg.Cache == nil || cfg.maxDropPercent <= 0 {
		return 0
	}
	rd, ok := h.cfg.Cache.GetRetained(sourceGuardKey(cfg, source, headers))
	if !ok {
		return 0
	}
	defer closeBody(rd)
	if n, err := strconv.Atoi(rd.Headers[guardNodeCountHeader]); err == nil && n > 0 {
		return n
	}
	data, err := readGuardBytes(rd, h.cfg.SourceMaxBytes)
	if err != nil {
		return 0
	}
	n, err := parseGuardedSource(data, "")
	if err != nil {
		return 0
	}
	return n
}

// validateGuardedUpdate 校验候选正文并拒绝超过阈值的节点骤减。
func (h *Handler) validateGuardedUpdate(cfg sourceGuardConfig, source string, headers map[string]string, rd types.ResponseData, contentType string) (int, error) {
	count, err := h.guardedNodeCount(rd, contentType)
	if err != nil {
		return 0, err
	}
	last := h.lastValidNodeCount(cfg, source, headers)
	if guardDropExceeded(last, count, cfg.maxDropPercent) {
		return 0, errors.New("subscription source node count dropped beyond limit")
	}
	return count, nil
}
