package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// minTotalCoverage 是总体语句覆盖率最低百分比。
const minTotalCoverage = 80

// minNewPackageCoverage 是无基线新包的最低语句覆盖率百分比。
const minNewPackageCoverage = 85

// CoverPackage 记录单个包的语句覆盖统计。
type CoverPackage struct {
	Package    string
	Statements int
	Covered    int
}

// CoverReport 是覆盖率 profile 的汇总结果。
type CoverReport struct {
	Total    CoverPackage
	Packages []CoverPackage
}

// readModule 从根目录 go.mod 读取模块路径。
func readModule(root string) string {
	file, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	return ""
}

// resolveCoverPackage 根据模块名或已知包集合推导覆盖文件的包目录。
func resolveCoverPackage(file, module string, known map[string]bool) string {
	normalized := filepath.ToSlash(file)
	if module != "" && strings.HasPrefix(normalized, module+"/") {
		return path.Dir(strings.TrimPrefix(normalized, module+"/"))
	}
	dir := path.Dir(normalized)
	best := ""
	for pkg := range known {
		if pkg == "." {
			continue
		}
		if dir == pkg || strings.HasSuffix(dir, "/"+pkg) {
			if len(pkg) > len(best) {
				best = pkg
			}
		}
	}
	if best != "" {
		return best
	}
	return dir
}

// coverCounter 记录单个包的语句总数与覆盖数。
type coverCounter struct {
	total   int
	covered int
}

// parseCoverPoint 解析覆盖行的位置、语句数与执行次数。
func parseCoverPoint(fields []string) (string, int, int, error) {
	if len(fields) != 3 {
		return "", 0, 0, fmt.Errorf("无效覆盖行字段数: %d", len(fields))
	}
	pos := fields[0]
	idx := strings.LastIndex(pos, ":")
	if idx <= 0 {
		return "", 0, 0, fmt.Errorf("无效覆盖位置: %s", pos)
	}
	stmts, err := strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, 0, fmt.Errorf("无效语句数: %s", fields[1])
	}
	count, err := strconv.Atoi(fields[2])
	if err != nil {
		return "", 0, 0, fmt.Errorf("无效执行次数: %s", fields[2])
	}
	return pos[:idx], stmts, count, nil
}

// parsedCoverLine 表示解析后的覆盖行数据。
type parsedCoverLine struct {
	pkg   string
	stmts int
	count int
}

// parseCoverLine 解析单行覆盖数据并识别可跳过行。
func parseCoverLine(line, module string, known map[string]bool) (parsedCoverLine, bool, error) {
	if line == "" || strings.HasPrefix(line, "mode:") {
		return parsedCoverLine{}, true, nil
	}
	fields := strings.Fields(line)
	file, stmts, count, err := parseCoverPoint(fields)
	if err != nil {
		return parsedCoverLine{}, false, err
	}
	return parsedCoverLine{
		pkg:   resolveCoverPackage(file, module, known),
		stmts: stmts,
		count: count,
	}, false, nil
}

// accumulateCoverLine 将解析结果累加到包统计映射。
func accumulateCoverLine(parsed parsedCoverLine, stats map[string]*coverCounter) {
	c := stats[parsed.pkg]
	if c == nil {
		c = &coverCounter{}
		stats[parsed.pkg] = c
	}
	c.total += parsed.stmts
	if parsed.count > 0 {
		c.covered += parsed.stmts
	}
}

// buildCoverReport 根据包统计映射生成排序后的覆盖率报告。
func buildCoverReport(stats map[string]*coverCounter) *CoverReport {
	report := &CoverReport{}
	for pkg, c := range stats {
		report.Packages = append(report.Packages, CoverPackage{Package: pkg, Statements: c.total, Covered: c.covered})
		report.Total.Statements += c.total
		report.Total.Covered += c.covered
	}
	sort.Slice(report.Packages, func(i, j int) bool { return report.Packages[i].Package < report.Packages[j].Package })
	return report
}

// parseCoverProfile 解析 Go 覆盖 profile 并汇总各包语句覆盖数。
func parseCoverProfile(profilePath, module string, known map[string]bool) (*CoverReport, error) {
	file, err := os.Open(profilePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stats := make(map[string]*coverCounter)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	entries := 0
	for scanner.Scan() {
		parsed, skip, err := parseCoverLine(strings.TrimSpace(scanner.Text()), module, known)
		if err != nil {
			return nil, err
		}
		if skip {
			continue
		}
		accumulateCoverLine(parsed, stats)
		entries++
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if entries == 0 {
		return nil, errors.New("覆盖 profile 不包含有效语句")
	}
	return buildCoverReport(stats), nil
}

// evaluateCover 检查总体覆盖率与基线外新包覆盖率是否达标。
func evaluateCover(rep *CoverReport, b *Baseline) []string {
	var violations []string
	if rep.Total.Statements == 0 || rep.Total.Covered*100 < rep.Total.Statements*minTotalCoverage {
		violations = append(violations, fmt.Sprintf("总体覆盖率 %.1f%% 低于 %d%%", formatRate(rep.Total.Covered, rep.Total.Statements), minTotalCoverage))
	}
	inherited := map[string]bool{}
	if b != nil {
		for _, pkg := range b.Packages {
			inherited[filepath.ToSlash(pkg)] = true
		}
	}
	for _, pkg := range rep.Packages {
		if inherited[pkg.Package] {
			continue
		}
		if pkg.Statements == 0 || pkg.Covered*100 < pkg.Statements*minNewPackageCoverage {
			violations = append(violations, fmt.Sprintf("新包 %s 覆盖率 %.1f%% 低于 %d%%", pkg.Package, formatRate(pkg.Covered, pkg.Statements), minNewPackageCoverage))
		}
	}
	return violations
}

// printCover 输出覆盖率汇总与逐包明细。
func printCover(w io.Writer, rep *CoverReport) {
	fmt.Fprintf(w, "覆盖率总计: %.1f%% (%d/%d 语句)\n",
		formatRate(rep.Total.Covered, rep.Total.Statements), rep.Total.Covered, rep.Total.Statements)
	for _, pkg := range rep.Packages {
		fmt.Fprintf(w, "包 %s 覆盖率 %.1f%% (%d/%d 语句)\n",
			pkg.Package, formatRate(pkg.Covered, pkg.Statements), pkg.Covered, pkg.Statements)
	}
}
