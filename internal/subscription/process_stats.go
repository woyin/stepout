package subscription

import "sort"

// ProcessStats 记录节点处理各阶段的数量统计。
type ProcessStats struct {
	// Raw 为处理前的初始节点数量。
	Raw int `json:"raw"`
	// Filtered 为包含/排除过滤移除的节点数量。
	Filtered int `json:"filtered"`
	// Duplicates 为去重移除的节点数量。
	Duplicates int `json:"duplicates"`
	// Final 为处理完成后的节点数量。
	Final int `json:"final"`
}

// ProcessTracked 与 Process 执行完全相同的处理流程，并返回来源序号与阶段统计。
// sources 与输入节点一一对应，缺失或越界时来源序号记为 0。
func ProcessTracked(nodes []Node, sources []int, o Options) ([]Node, []int, ProcessStats, error) {
	out, outSources, stats, _, err := ProcessStaged(nodes, sources, o, "")
	return out, outSources, stats, err
}

// sourceAt 返回与输入节点对齐的来源序号，越界或缺失时返回 0。
func sourceAt(sources []int, index int) int {
	if index < 0 || index >= len(sources) {
		return 0
	}
	return sources[index]
}

// sortNodesWithSources 按节点名称稳定排序并保持来源序号与节点一一对应。
func sortNodesWithSources(nodes []Node, sources []int) ([]Node, []int) {
	order := make([]int, len(nodes))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return text(nodes[order[i]]["name"]) < text(nodes[order[j]]["name"])
	})
	sortedNodes := make([]Node, len(nodes))
	sortedSources := make([]int, len(sources))
	for pos, idx := range order {
		sortedNodes[pos] = nodes[idx]
		if idx < len(sources) {
			sortedSources[pos] = sources[idx]
		}
	}
	return sortedNodes, sortedSources
}

// RateOf 从节点展示名中识别倍率文本，未识别时返回空串。
func RateOf(name string) string {
	return detectRate(name)
}
