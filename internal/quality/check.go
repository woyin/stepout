package main

import (
	"fmt"
	"io"
)

// minNewFunctionCommentRate 是新增函数必须达到的最低注释覆盖率百分比。
const minNewFunctionCommentRate = 90

// CheckResult 汇总违规项与新增函数注释率统计。
type CheckResult struct {
	Violations        []string
	NewFunctions      int
	DocumentedNew     int
	OverallFunctions  int
	OverallDocumented int
}

// newFunctionRate 返回新增函数注释率百分比。
func (r CheckResult) newFunctionRate() float64 {
	if r.NewFunctions == 0 {
		return 100
	}
	return float64(r.DocumentedNew) * 100 / float64(r.NewFunctions)
}

// overallRate 返回全部函数注释率百分比。
func (r CheckResult) overallRate() float64 {
	if r.OverallFunctions == 0 {
		return 100
	}
	return float64(r.OverallDocumented) * 100 / float64(r.OverallFunctions)
}

// allowedComplexity 返回函数在基线约束下允许的最大复杂度。
func allowedComplexity(base BaselineFunc, inherited bool) int {
	allowed := maxFunctionComplexity
	if inherited && base.Complexity > allowed {
		allowed = base.Complexity
	}
	return allowed
}

// evaluateFunction 检查单个函数复杂度并累计注释率统计。
func evaluateFunction(f FuncMetric, b *Baseline, res *CheckResult) {
	key := funcKey(f)
	base, inherited := BaselineFunc{}, false
	if b != nil {
		base, inherited = b.Functions[key]
	}
	allowed := allowedComplexity(base, inherited)
	if f.Complexity > allowed {
		res.Violations = append(res.Violations, fmt.Sprintf("%s 复杂度 %d 超过上限 %d", key, f.Complexity, allowed))
	}
	if f.IsLiteral {
		return
	}
	res.OverallFunctions++
	if f.Documented {
		res.OverallDocumented++
	}
	if !inherited {
		res.NewFunctions++
		if f.Documented {
			res.DocumentedNew++
		}
	}
}

// evaluateExports 检查导出项是否具备中文注释或被基线放行。
func evaluateExports(a *Analysis, b *Baseline) []string {
	var violations []string
	for _, it := range a.ExportedItems {
		if it.Documented {
			continue
		}
		if b != nil {
			doc, ok := b.ExportedItems[it.Key]
			if ok && !doc {
				continue
			}
		}
		violations = append(violations, fmt.Sprintf("导出项缺少中文注释: %s", it.Key))
	}
	return violations
}

// evaluate 对照基线检查新增复杂度、未注释导出项与注释率门槛。
func evaluate(a *Analysis, b *Baseline) CheckResult {
	var res CheckResult
	for _, f := range a.Functions {
		evaluateFunction(f, b, &res)
	}
	res.Violations = append(res.Violations, evaluateExports(a, b)...)
	if res.NewFunctions > 0 && res.DocumentedNew*100 < res.NewFunctions*minNewFunctionCommentRate {
		res.Violations = append(res.Violations, fmt.Sprintf("新增函数注释率 %.1f%% 低于 %d%%", res.newFunctionRate(), minNewFunctionCommentRate))
	}
	return res
}

// formatRate 计算并格式化覆盖率为百分比文本。
func formatRate(done, total int) float64 {
	if total == 0 {
		return 100
	}
	return float64(done) * 100 / float64(total)
}

// printAnalysis 输出各包与总计的指标表格。
func printAnalysis(w io.Writer, a *Analysis, res CheckResult) {
	fmt.Fprintln(w, "包\t文件\t函数\t导出项\t导出注释率\t函数注释率\t平均复杂度\t最大复杂度")
	for _, pkg := range a.Packages {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%.1f%%\t%.1f%%\t%.2f\t%d\n",
			pkg.Package, pkg.Files, pkg.Functions, pkg.ExportedItems,
			formatRate(pkg.DocumentedExports, pkg.ExportedItems),
			formatRate(pkg.DocumentedFunctions, pkg.Functions),
			pkg.AvgComplexity, pkg.MaxComplexity)
	}
	total := a.Total
	fmt.Fprintf(w, "总计\t%d\t%d\t%d\t%.1f%%\t%.1f%%\t%.2f\t%d\n",
		total.Files, total.Functions, total.ExportedItems,
		formatRate(total.DocumentedExports, total.ExportedItems),
		formatRate(total.DocumentedFunctions, total.Functions),
		total.AvgComplexity, total.MaxComplexity)
	fmt.Fprintf(w, "新增函数注释率: %.1f%% (%d/%d)，整体函数注释率: %.1f%% (%d/%d)\n",
		res.newFunctionRate(), res.DocumentedNew, res.NewFunctions,
		res.overallRate(), res.OverallDocumented, res.OverallFunctions)
}

// printViolations 输出带标题的违规列表。
func printViolations(w io.Writer, title string, violations []string) {
	if len(violations) == 0 {
		return
	}
	fmt.Fprintln(w, title)
	for _, v := range violations {
		fmt.Fprintf(w, "  - %s\n", v)
	}
}
