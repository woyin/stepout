package manager

import (
	"context"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// stepDisabledByConfig 判断固定步骤是否被禁用配置跳过。
func stepDisabledByConfig(disabled []string, id string) bool {
	for _, value := range disabled {
		if value == id {
			return true
		}
	}
	return false
}

// processNodesStaged 复用订阅处理与脚本链，支持固定步骤禁用与阶段截止。
func (h *Handler) processNodesStaged(ctx context.Context, r Record, all []subscription.Node, sources []int, track bool, stage string) ([]subscription.Node, *nodeReadTrace, error) {
	out, outSources, stats, stepResults, err := subscription.ProcessStaged(all, sources, r.Spec.Processing, stage)
	if err != nil {
		return nil, nil, err
	}
	scriptEnabled := !stepDisabledByConfig(r.Spec.Processing.DisabledSteps, "script")
	runScriptStep := scriptEnabled && r.Spec.Script != "" && (stage == "" || stage == "script")
	result := out
	resultSources := outSources
	scriptStep := subscription.StepResult{ID: "script", Enabled: scriptEnabled, Before: len(out), After: len(out)}
	if runScriptStep {
		scripted, err := runScript(ctx, r.Spec.Script, out)
		if err != nil {
			return nil, nil, err
		}
		result = scripted
		scriptStep.After = len(scripted)
		if track {
			resultSources = mapScriptSources(out, outSources, scripted)
		}
	}
	if !track {
		return result, nil, nil
	}
	steps := append(stepResults, scriptStep)
	trace := &nodeReadTrace{
		raw: stats.Raw, filtered: stats.Filtered, duplicates: stats.Duplicates,
		final: len(result), sources: resultSources, steps: steps,
	}
	return result, trace, nil
}
