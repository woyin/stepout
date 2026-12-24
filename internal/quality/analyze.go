package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// maxFunctionComplexity 是单个函数允许的最大圈复杂度。
const maxFunctionComplexity = 10

// FuncMetric 记录单个函数的身份与质量指标。
type FuncMetric struct {
	Package    string
	Receiver   string
	Name       string
	Complexity int
	Documented bool
	Exported   bool
	IsLiteral  bool
}

// ExportedItem 记录一个导出声明项的注释状态。
type ExportedItem struct {
	Key        string
	Package    string
	Kind       string
	Name       string
	Documented bool
}

// PackageReport 汇总单个包的统计结果。
type PackageReport struct {
	Package             string
	Files               int
	Functions           int
	DocumentedFunctions int
	ExportedItems       int
	DocumentedExports   int
	AvgComplexity       float64
	MaxComplexity       int
}

// Analysis 是全部生产 Go 文件的分析结果。
type Analysis struct {
	Packages      []PackageReport
	Total         PackageReport
	Functions     []FuncMetric
	ExportedItems []ExportedItem
}

// packageAcc 在扫描阶段累计单个包的文件与函数指标。
type packageAcc struct {
	files       int
	funcCount   int
	funcSum     int
	funcMax     int
	funcDoc     int
	exportCount int
	exportDoc   int
}

// funcKey 按包、接收者和名称构造与行号无关的函数身份。
func funcKey(f FuncMetric) string {
	return f.Package + "|" + f.Receiver + "|" + f.Name
}

// itemKey 按类型、包、接收者和名称构造导出项身份。
func itemKey(kind, pkg, recv, name string) string {
	if recv != "" {
		return kind + "|" + pkg + "|" + recv + "|" + name
	}
	return kind + "|" + pkg + "|" + name
}

// skipDir 判断目录是否属于隐藏、vendor 或 docs 等应跳过范围。
func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "vendor" || name == "docs"
}

// loadGoFiles 递归收集根目录下需要分析的生产 Go 文件。
func loadGoFiles(root string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("根路径不是目录: %s", root)
	}
	var files []string
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != root && skipDir(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Strings(files)
	return files, nil
}

// packageDir 返回文件所属包相对项目根的斜杠路径。
func packageDir(root, file string) (string, error) {
	rel, err := filepath.Rel(root, filepath.Dir(file))
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

// normalizeCommentLine 去掉单行注释标记与两侧空白。
func normalizeCommentLine(text string) string {
	line := strings.TrimSpace(text)
	line = strings.TrimPrefix(line, "//")
	line = strings.TrimPrefix(line, "/*")
	line = strings.TrimSuffix(line, "*/")
	return strings.TrimSpace(line)
}

// skipCommentLine 判断是否为无说明意义的空行或工具指令行。
func skipCommentLine(line string) bool {
	if line == "" || strings.HasPrefix(line, "go:") || strings.HasPrefix(line, "nolint") {
		return true
	}
	return strings.HasPrefix(line, "line ") || strings.HasPrefix(line, "+build") || strings.HasPrefix(line, "lint:")
}

// cleanCommentText 提取注释组中所有有效说明文字。
func cleanCommentText(group *ast.CommentGroup) string {
	var text strings.Builder
	for _, comment := range group.List {
		line := normalizeCommentLine(comment.Text)
		if skipCommentLine(line) {
			continue
		}
		text.WriteString(line)
	}
	return text.String()
}

// countHan 统计文本中的汉字个数。
func countHan(text string) int {
	han := 0
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			han++
		}
	}
	return han
}

// meaningfulComment 判断注释组是否包含有意义的中文说明文字。
func meaningfulComment(group *ast.CommentGroup) bool {
	if group == nil {
		return false
	}
	return countHan(cleanCommentText(group)) >= 2
}

// complexityOfNode 统计节点内分支与逻辑运算带来的圈复杂度。
func complexityOfNode(node ast.Node) int {
	if node == nil {
		return 1
	}
	complexity := 1
	ast.Inspect(node, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
			complexity++
		case *ast.CaseClause:
			if len(t.List) > 0 {
				complexity++
			}
		case *ast.CommClause:
			if t.Comm != nil {
				complexity++
			}
		case *ast.BinaryExpr:
			if t.Op == token.LAND || t.Op == token.LOR {
				complexity++
			}
		}
		return true
	})
	return complexity
}

// collectFuncLiterals 递归统计函数字面量的复杂度并生成稳定名称。
func collectFuncLiterals(pkg, recv, parent string, body *ast.BlockStmt, out *[]FuncMetric) {
	if body == nil {
		return
	}
	counter := 0
	ast.Inspect(body, func(node ast.Node) bool {
		lit, ok := node.(*ast.FuncLit)
		if !ok {
			return true
		}
		counter++
		name := parent + "$lit" + strconv.Itoa(counter)
		*out = append(*out, FuncMetric{
			Package:    pkg,
			Receiver:   recv,
			Name:       name,
			Complexity: complexityOfNode(lit.Body),
			Documented: true,
			IsLiteral:  true,
		})
		collectFuncLiterals(pkg, recv, name, lit.Body, out)
		return false
	})
}

// receiverName 提取方法接收者的基础类型名。
func receiverName(fn *ast.FuncDecl) string {
	if fn == nil || fn.Recv == nil || len(fn.Recv.List) == 0 {
		return ""
	}
	expr := fn.Recv.List[0].Type
	for {
		switch t := expr.(type) {
		case *ast.StarExpr:
			expr = t.X
		case *ast.IndexExpr:
			expr = t.X
		case *ast.IndexListExpr:
			expr = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

// collectExportedSpec 收集类型或值声明中的导出项及其注释状态。
func collectExportedSpec(pkg string, decl *ast.GenDecl, spec ast.Spec, items *[]ExportedItem) {
	doc := decl.Doc
	switch s := spec.(type) {
	case *ast.TypeSpec:
		if s.Doc != nil {
			doc = s.Doc
		}
		if ast.IsExported(s.Name.Name) {
			*items = append(*items, ExportedItem{
				Key:        itemKey("type", pkg, "", s.Name.Name),
				Package:    pkg,
				Kind:       "type",
				Name:       s.Name.Name,
				Documented: meaningfulComment(doc),
			})
		}
	case *ast.ValueSpec:
		if s.Doc != nil {
			doc = s.Doc
		}
		kind := strings.ToLower(decl.Tok.String())
		for _, ident := range s.Names {
			if !ast.IsExported(ident.Name) {
				continue
			}
			*items = append(*items, ExportedItem{
				Key:        itemKey(kind, pkg, "", ident.Name),
				Package:    pkg,
				Kind:       kind,
				Name:       ident.Name,
				Documented: meaningfulComment(doc),
			})
		}
	}
}

// analyzePackage 解析单个文件的声明并追加函数与导出项指标。
func analyzePackage(root, path string, funcs *[]FuncMetric, items *[]ExportedItem) (string, error) {
	pkg, err := packageDir(root, path)
	if err != nil {
		return "", err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return "", fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			recv := receiverName(d)
			doc := meaningfulComment(d.Doc)
			*funcs = append(*funcs, FuncMetric{
				Package:    pkg,
				Receiver:   recv,
				Name:       d.Name.Name,
				Complexity: complexityOfNode(d.Body),
				Documented: doc,
				Exported:   ast.IsExported(d.Name.Name),
			})
			collectFuncLiterals(pkg, recv, d.Name.Name, d.Body, funcs)
			if ast.IsExported(d.Name.Name) {
				kind := "func"
				if recv != "" {
					kind = "method"
				}
				*items = append(*items, ExportedItem{
					Key:        itemKey(kind, pkg, recv, d.Name.Name),
					Package:    pkg,
					Kind:       kind,
					Name:       d.Name.Name,
					Documented: doc,
				})
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				collectExportedSpec(pkg, d, spec, items)
			}
		}
	}
	return pkg, nil
}

// fillPackageReport 根据累加器生成单包报告。
func fillPackageReport(pkg string, acc *packageAcc) PackageReport {
	report := PackageReport{
		Package:             pkg,
		Files:               acc.files,
		Functions:           acc.funcCount,
		DocumentedFunctions: acc.funcDoc,
		ExportedItems:       acc.exportCount,
		DocumentedExports:   acc.exportDoc,
		MaxComplexity:       acc.funcMax,
	}
	if acc.funcCount > 0 {
		report.AvgComplexity = float64(acc.funcSum) / float64(acc.funcCount)
	}
	return report
}

// ensureAcc 获取或创建包累加器。
func ensureAcc(accs map[string]*packageAcc, pkg string) *packageAcc {
	acc := accs[pkg]
	if acc == nil {
		acc = &packageAcc{}
		accs[pkg] = acc
	}
	return acc
}

// accumulateFunctions 将函数指标累加到所属包统计。
func accumulateFunctions(accs map[string]*packageAcc, funcs []FuncMetric) {
	for i := range funcs {
		f := funcs[i]
		if f.IsLiteral {
			continue
		}
		acc := ensureAcc(accs, f.Package)
		acc.funcCount++
		acc.funcSum += f.Complexity
		if f.Complexity > acc.funcMax {
			acc.funcMax = f.Complexity
		}
		if f.Documented {
			acc.funcDoc++
		}
	}
}

// accumulateItems 将导出项指标累加到所属包统计。
func accumulateItems(accs map[string]*packageAcc, items []ExportedItem) {
	for _, it := range items {
		acc := ensureAcc(accs, it.Package)
		acc.exportCount++
		if it.Documented {
			acc.exportDoc++
		}
	}
}

// sortedPackageNames 返回排序后的包名列表。
func sortedPackageNames(accs map[string]*packageAcc) []string {
	names := make([]string, 0, len(accs))
	for name := range accs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// totalComplexitySum 统计所有非字面量函数的复杂度总和。
func totalComplexitySum(funcs []FuncMetric) int {
	sum := 0
	for _, f := range funcs {
		if !f.IsLiteral {
			sum += f.Complexity
		}
	}
	return sum
}

// appendPackageReports 生成各包报告并累加总计字段。
func appendPackageReports(result *Analysis, accs map[string]*packageAcc) {
	for _, name := range sortedPackageNames(accs) {
		report := fillPackageReport(name, accs[name])
		result.Packages = append(result.Packages, report)
		result.Total.Files += report.Files
		result.Total.Functions += report.Functions
		result.Total.DocumentedFunctions += report.DocumentedFunctions
		result.Total.ExportedItems += report.ExportedItems
		result.Total.DocumentedExports += report.DocumentedExports
		if report.MaxComplexity > result.Total.MaxComplexity {
			result.Total.MaxComplexity = report.MaxComplexity
		}
	}
	if result.Total.Functions > 0 {
		result.Total.AvgComplexity = float64(totalComplexitySum(result.Functions)) / float64(result.Total.Functions)
	}
}

// buildAnalysis 汇总函数、导出项指标并生成各包报告。
func buildAnalysis(accs map[string]*packageAcc, funcs []FuncMetric, items []ExportedItem) *Analysis {
	sort.Slice(funcs, func(i, j int) bool { return funcKey(funcs[i]) < funcKey(funcs[j]) })
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	accumulateFunctions(accs, funcs)
	accumulateItems(accs, items)
	result := &Analysis{Functions: funcs, ExportedItems: items}
	appendPackageReports(result, accs)
	return result
}

// analyze 扫描根目录并返回完整分析结果。
func analyze(root string) (*Analysis, error) {
	files, err := loadGoFiles(root)
	if err != nil {
		return nil, err
	}
	accs := make(map[string]*packageAcc)
	var funcs []FuncMetric
	var items []ExportedItem
	for _, path := range files {
		pkg, err := analyzePackage(root, path, &funcs, &items)
		if err != nil {
			return nil, err
		}
		acc := accs[pkg]
		if acc == nil {
			acc = &packageAcc{}
			accs[pkg] = acc
		}
		acc.files++
	}
	return buildAnalysis(accs, funcs, items), nil
}
