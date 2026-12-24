package subscription

import "errors"

// StepIDs 定义节点处理固定步骤顺序，script 步骤由管理器层执行。
var StepIDs = []string{"filter", "rename", "deduplicate", "template", "sort", "script"}

// StepResult 记录单个步骤的启用状态与执行前后节点数量。
type StepResult struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Before  int    `json:"before"`
	After   int    `json:"after"`
}

// stepIndex 返回步骤标识在固定顺序中的下标，未知标识返回 -1。
func stepIndex(id string) int {
	for i, value := range StepIDs {
		if value == id {
			return i
		}
	}
	return -1
}

// validateDisabledSteps 校验禁用步骤仅包含受支持标识且不存在重复项。
func validateDisabledSteps(ids []string) error {
	if len(ids) > len(StepIDs) {
		return errors.New("too many disabled steps")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if stepIndex(id) < 0 {
			return errors.New("unsupported disabled step")
		}
		if seen[id] {
			return errors.New("duplicate disabled step")
		}
		seen[id] = true
	}
	return nil
}

// stepDisabled 判断指定步骤标识是否被配置禁用。
func stepDisabled(ids []string, id string) bool {
	for _, value := range ids {
		if value == id {
			return true
		}
	}
	return false
}

// validateStage 校验可选阶段参数为空或受支持的步骤标识。
func validateStage(stage string) error {
	if stage == "" || stepIndex(stage) >= 0 {
		return nil
	}
	return errors.New("unsupported stage")
}

// ValidateStage 校验可选阶段参数是否受支持。
func ValidateStage(stage string) error {
	return validateStage(stage)
}

// stepCutoff 将阶段参数转换为可执行步骤的最大下标，空值执行全部订阅步骤。
func stepCutoff(stage string) int {
	if stage == "" {
		return len(StepIDs) - 1
	}
	return stepIndex(stage)
}

// alignedSources 生成与节点数量对齐的来源序号，缺失或越界记为 0。
func alignedSources(sources []int, count int) []int {
	out := make([]int, count)
	for i := range out {
		out[i] = sourceAt(sources, i)
	}
	return out
}

// cloneNodes 复制节点切片以隔离输出与输入。
func cloneNodes(nodes []Node) []Node {
	out := make([]Node, len(nodes))
	for i, node := range nodes {
		out[i] = cloneNode(node)
	}
	return out
}

// filterStep 执行包含与排除过滤步骤，并在启用时复制保留节点。
func filterStep(cur *[]Node, sources *[]int, matchers processMatchers, o Options, stats *ProcessStats, run bool) StepResult {
	before := len(*cur)
	res := StepResult{ID: "filter", Enabled: !stepDisabled(o.DisabledSteps, "filter"), Before: before, After: before}
	if !run {
		return res
	}
	if !res.Enabled {
		*cur = cloneNodes(*cur)
		return res
	}
	nodes := make([]Node, 0, before)
	src := make([]int, 0, before)
	for i, node := range *cur {
		if !keepNodeName(text(node["name"]), matchers) {
			stats.Filtered++
			continue
		}
		nodes = append(nodes, cloneNode(node))
		src = append(src, (*sources)[i])
	}
	*cur, *sources = nodes, src
	res.After = len(nodes)
	return res
}

// renameStep 按顺序执行重命名步骤，禁用时保持原名称。
func renameStep(cur *[]Node, o Options, matchers processMatchers, run bool) StepResult {
	before := len(*cur)
	res := StepResult{ID: "rename", Enabled: !stepDisabled(o.DisabledSteps, "rename"), Before: before, After: before}
	if !run || !res.Enabled {
		return res
	}
	for i := range *cur {
		(*cur)[i]["name"] = applyRenames(text((*cur)[i]["name"]), o.Rename, matchers.renames)
	}
	return res
}

// deduplicateStep 按连接身份去重并保持来源序号与节点对应。
func deduplicateStep(cur *[]Node, sources *[]int, o Options, stats *ProcessStats, run bool) StepResult {
	before := len(*cur)
	res := StepResult{ID: "deduplicate", Enabled: !stepDisabled(o.DisabledSteps, "deduplicate"), Before: before, After: before}
	if !run || !res.Enabled || !o.Deduplicate {
		return res
	}
	nodes := make([]Node, 0, before)
	src := make([]int, 0, before)
	seen := map[string]bool{}
	for i, node := range *cur {
		identity := connectionIdentity(node)
		if seen[identity] {
			stats.Duplicates++
			continue
		}
		seen[identity] = true
		nodes = append(nodes, node)
		src = append(src, (*sources)[i])
	}
	*cur, *sources = nodes, src
	res.After = len(nodes)
	return res
}

// validateNodeList 校验剩余节点字段合法性。
func validateNodeList(nodes []Node) error {
	for _, node := range nodes {
		if err := validate(node); err != nil {
			return err
		}
	}
	return nil
}

// templateStep 应用命名模板并保持节点数量不变。
func templateStep(cur *[]Node, o Options, run bool) StepResult {
	before := len(*cur)
	res := StepResult{ID: "template", Enabled: !stepDisabled(o.DisabledSteps, "template"), Before: before, After: before}
	if !run || !res.Enabled || o.NameTemplate == "" {
		return res
	}
	*cur = applyNameTemplate(*cur, o.NameTemplate)
	res.After = len(*cur)
	return res
}

// sortStep 按最终名称稳定排序并保持来源序号对应。
func sortStep(cur *[]Node, sources *[]int, o Options, run bool) StepResult {
	before := len(*cur)
	res := StepResult{ID: "sort", Enabled: !stepDisabled(o.DisabledSteps, "sort"), Before: before, After: before}
	if !run || !res.Enabled || !o.Sort {
		return res
	}
	*cur, *sources = sortNodesWithSources(*cur, *sources)
	return res
}

// ProcessStaged 按固定顺序执行订阅处理步骤，在指定阶段截止并返回步骤统计。
func ProcessStaged(nodes []Node, sources []int, o Options, stage string) ([]Node, []int, ProcessStats, []StepResult, error) {
	stats := ProcessStats{Raw: len(nodes)}
	if err := o.Validate(); err != nil {
		return nil, nil, stats, nil, err
	}
	if err := validateStage(stage); err != nil {
		return nil, nil, stats, nil, err
	}
	cutoff := stepCutoff(stage)
	matchers := compileMatchers(o)
	cur := nodes
	curSources := alignedSources(sources, len(cur))
	steps := make([]StepResult, 0, len(StepIDs)-1)
	steps = append(steps, filterStep(&cur, &curSources, matchers, o, &stats, cutoff >= 0))
	steps = append(steps, renameStep(&cur, o, matchers, cutoff >= 1))
	steps = append(steps, deduplicateStep(&cur, &curSources, o, &stats, cutoff >= 2))
	if cutoff >= 2 {
		if err := validateNodeList(cur); err != nil {
			return nil, nil, stats, steps, err
		}
	}
	steps = append(steps, templateStep(&cur, o, cutoff >= 3))
	steps = append(steps, sortStep(&cur, &curSources, o, cutoff >= 4))
	if len(cur) == 0 {
		return nil, nil, stats, steps, errors.New("no nodes remain after processing")
	}
	stats.Final = len(cur)
	return cur, curSources, stats, steps, nil
}
