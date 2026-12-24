package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// options 保存命令行解析后的路径参数。
type options struct {
	root         string
	baselinePath string
	writePath    string
	coverPath    string
}

// parseOptions 解析命令行参数并返回配置对象。
func parseOptions(args []string, errOut io.Writer) (*options, error) {
	flags := flag.NewFlagSet("quality", flag.ContinueOnError)
	flags.SetOutput(errOut)
	opts := &options{}
	flags.StringVar(&opts.root, "root", ".", "项目根目录")
	flags.StringVar(&opts.baselinePath, "baseline", "", "继承例外基线文件路径")
	flags.StringVar(&opts.writePath, "write-baseline", "", "生成基线文件的路径")
	flags.StringVar(&opts.coverPath, "cover", "", "Go 覆盖率 profile 文件路径")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if flags.NArg() > 0 {
		return nil, errors.New("不支持位置参数")
	}
	return opts, nil
}

// prepareBaseline 按需生成或读取基线文件。
func prepareBaseline(opts *options, analysis *Analysis, out io.Writer) (*Baseline, error) {
	var baseline *Baseline
	if opts.writePath != "" {
		generated := baselineFromAnalysis(analysis)
		if err := writeBaseline(opts.writePath, generated); err != nil {
			return nil, fmt.Errorf("写入基线失败: %w", err)
		}
		fmt.Fprintf(out, "已生成基线: %s (%d 个函数, %d 个导出项)\n", opts.writePath, len(generated.Functions), len(generated.ExportedItems))
		baseline = generated
	}
	if opts.baselinePath != "" {
		loaded, err := readBaseline(opts.baselinePath)
		if err != nil {
			return nil, fmt.Errorf("读取基线失败: %w", err)
		}
		baseline = loaded
	}
	return baseline, nil
}

// run 解析命令行参数并执行分析与门禁检查，返回退出码。
func run(args []string, out, errOut io.Writer) int {
	opts, err := parseOptions(args, errOut)
	if err != nil {
		fmt.Fprintf(errOut, "参数错误: %v\n", err)
		return 2
	}
	analysis, err := analyze(opts.root)
	if err != nil {
		fmt.Fprintf(errOut, "分析失败: %v\n", err)
		return 2
	}
	baseline, err := prepareBaseline(opts, analysis, out)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	res := evaluate(analysis, baseline)
	printAnalysis(out, analysis, res)
	printViolations(out, "违规:", res.Violations)
	exitCode := 0
	if len(res.Violations) > 0 {
		exitCode = 1
	}
	if opts.coverPath != "" {
		code := runCover(opts.root, opts.coverPath, baseline, analysis, out, errOut)
		if code != 0 {
			exitCode = code
		}
	}
	return exitCode
}

// runCover 读取覆盖 profile 并输出检查结果，返回门禁退出码。
func runCover(root, coverPath string, baseline *Baseline, analysis *Analysis, out, errOut io.Writer) int {
	module := readModule(root)
	known := make(map[string]bool, len(analysis.Packages))
	for _, pkg := range analysis.Packages {
		known[pkg.Package] = true
	}
	report, err := parseCoverProfile(coverPath, module, known)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(errOut, "读取覆盖文件失败: %v\n", err)
			return 2
		}
		fmt.Fprintf(errOut, "解析覆盖文件失败: %v\n", err)
		return 2
	}
	violations := evaluateCover(report, baseline)
	printCover(out, report)
	printViolations(out, "覆盖率违规:", violations)
	if len(violations) > 0 {
		return 1
	}
	return 0
}

// main 是 quality 命令入口。
func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
