package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// baselineVersion 是当前基线文件格式版本号。
const baselineVersion = 1

// BaselineFunc 记录基线中单个函数允许的上限与注释状态。
type BaselineFunc struct {
	Complexity int  `json:"complexity"`
	Documented bool `json:"documented"`
}

// Baseline 是按函数身份与导出项身份记录的继承例外表。
type Baseline struct {
	Version       int                     `json:"version"`
	Packages      []string                `json:"packages"`
	Functions     map[string]BaselineFunc `json:"functions"`
	ExportedItems map[string]bool         `json:"exported_items"`
}

// baselineFromAnalysis 根据当前扫描结果构造基线快照。
func baselineFromAnalysis(a *Analysis) *Baseline {
	b := &Baseline{
		Version:       baselineVersion,
		Functions:     make(map[string]BaselineFunc, len(a.Functions)),
		ExportedItems: make(map[string]bool, len(a.ExportedItems)),
	}
	for _, pkg := range a.Packages {
		b.Packages = append(b.Packages, pkg.Package)
	}
	for _, f := range a.Functions {
		b.Functions[funcKey(f)] = BaselineFunc{Complexity: f.Complexity, Documented: f.Documented}
	}
	for _, it := range a.ExportedItems {
		b.ExportedItems[it.Key] = it.Documented
	}
	return b
}

// writeBaseline 将基线以格式化 JSON 写入指定路径。
func writeBaseline(path string, b *Baseline) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o644)
}

// readBaseline 读取并校验基线文件。
func readBaseline(path string) (*Baseline, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("解析基线失败: %w", err)
	}
	if b.Version != baselineVersion {
		return nil, fmt.Errorf("不支持的基线版本: %d", b.Version)
	}
	if b.Functions == nil {
		b.Functions = map[string]BaselineFunc{}
	}
	if b.ExportedItems == nil {
		b.ExportedItems = map[string]bool{}
	}
	return &b, nil
}
