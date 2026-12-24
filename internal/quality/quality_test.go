package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFixture 在临时目录写入相对路径文件并返回根目录。
func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("创建目录失败: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("写入文件失败: %v", err)
		}
	}
	return root
}

// baseFixture 返回满足规范的最小项目源码。
func baseFixture() map[string]string {
	return map[string]string{
		"go.mod":                "module example.com/demo\n\ngo 1.25\n",
		"main.go":               "package main\n\n// Run 执行入口逻辑。\nfunc Run(a, b bool) int {\n\tif a && b {\n\t\treturn 1\n\t}\n\treturn 0\n}\n",
		"internal/demo/demo.go": "package demo\n\n// 常量说明。\nconst Max = 10\n\n// Service 提供服务能力。\ntype Service struct{}\n\n// Handle 处理请求并兼容旧逻辑。\nfunc (s *Service) Handle(x int) int {\n\tif x > 0 || x < -5 {\n\t\tfor i := 0; i < x; i++ {\n\t\t\tswitch i {\n\t\t\tcase 1:\n\t\t\t\treturn i\n\t\t\tcase 2:\n\t\t\t\treturn i + 1\n\t\t\t}\n\t\t}\n\t}\n\treturn 0\n}\n\n// helper 是内部辅助函数。\nfunc helper() {}\n",
	}
}

// TestComplexityCountsBooleans 验证复杂度统计包含逻辑与或。
func TestComplexityCountsBooleans(t *testing.T) {
	root := writeFixture(t, baseFixture())
	a, err := analyze(root)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	found := false
	for _, f := range a.Functions {
		if f.Name == "Run" {
			found = true
			if f.Complexity != 3 {
				t.Fatalf("Run 复杂度应为 3，实际 %d", f.Complexity)
			}
			if !f.Documented {
				t.Fatalf("Run 应识别到中文注释")
			}
		}
		if f.Name == "Handle" && f.Complexity != 6 {
			t.Fatalf("Handle 复杂度应为 6，实际 %d", f.Complexity)
		}
	}
	if !found {
		t.Fatal("未找到 Run")
	}
}

// TestRunReportAndSkipRules 验证报告输出与跳过测试文件、文档目录。
func TestRunReportAndSkipRules(t *testing.T) {
	files := baseFixture()
	files["internal/demo/demo_test.go"] = "package demo\n\nfunc TestNothing() { if true { } }\n"
	files[".hidden/hidden.go"] = "package hidden\n\nfunc Bad() { if true {} }\n"
	files["vendor/v/v.go"] = "package v\n\nfunc Bad() { if true {} }\n"
	files["docs/doc.go"] = "package docs\n\nfunc Bad() { if true {} }\n"
	files["internal/other/other.go"] = "package other\n\n// Exported 缺少中文注释的函数。\nfunc Exported() {\n\tif true && true {\n\t}\n}\n"
	root := writeFixture(t, files)
	var out, errOut strings.Builder
	code := run([]string{"-root", root}, &out, &errOut)
	if code != 0 {
		t.Fatalf("应通过检查，code=%d out=%s err=%s", code, out.String(), errOut.String())
	}
	text := out.String()
	if !strings.Contains(text, "internal/demo") || !strings.Contains(text, "总计") {
		t.Fatalf("输出缺少包或总计: %s", text)
	}
	if strings.Contains(text, "vendor") || strings.Contains(text, "hidden") {
		t.Fatalf("不应包含被跳过目录: %s", text)
	}
	if strings.Contains(text, "demo_test") {
		t.Fatalf("不应包含测试文件: %s", text)
	}
}

// TestViolationsWithoutBaseline 验证无基线时拦截复杂度和注释违规。
func TestViolationsWithoutBaseline(t *testing.T) {
	files := map[string]string{
		"bad.go": "package main\n\n// Exported 坏函数。\nfunc Exported(a, b, c, d bool) {\n\tif a && b || c && d {\n\t\tif a {\n\t\t\tif b {\n\t\t\t\tif c {\n\t\t\t\t\tif d {\n\t\t\t\t\t\tif a && c {\n\t\t\t\t\t\t}\n\t\t\t\t\t}\n\t\t\t\t}\n\t\t\t}\n\t\t}\n\t}\n}\n\nfunc undoc() {}\n\ntype ExportedType struct{}\n",
	}
	root := writeFixture(t, files)
	var out, errOut strings.Builder
	code := run([]string{"-root", root}, &out, &errOut)
	if code != 1 {
		t.Fatalf("应返回违规，code=%d out=%s", code, out.String())
	}
	text := out.String()
	if !strings.Contains(text, "复杂度") || !strings.Contains(text, "ExportedType") {
		t.Fatalf("输出缺少违规信息: %s", text)
	}
	if !strings.Contains(text, "新增函数注释率") {
		t.Fatalf("输出缺少函数注释率: %s", text)
	}
}

// TestBaselineIdentityAcrossLineShift 验证基线按函数身份匹配且能拦住新违规。
func TestBaselineIdentityAcrossLineShift(t *testing.T) {
	oldFunc := "// Old 旧函数。\nfunc Old(a, b, c bool) {\n\tif a && b && c {\n\t\tif a {\n\t\t\tif b {\n\t\t\t\tif c {\n\t\t\t\t\tif a {\n\t\t\t\t\t\tif b {\n\t\t\t\t\t\t\tif c {\n\t\t\t\t\t\t\t\tif a && b {\n\t\t\t\t\t\t\t\t}\n\t\t\t\t\t\t\t}\n\t\t\t\t\t\t}\n\t\t\t\t\t}\n\t\t\t\t}\n\t\t\t}\n\t\t}\n\t}\n}\n"
	root := writeFixture(t, map[string]string{
		"a.go": "package main\n\n" + oldFunc + "\n// Kept 保留函数。\nfunc Kept() {}\n",
	})
	baselinePath := filepath.Join(t.TempDir(), "baseline.json")
	var out, errOut strings.Builder
	code := run([]string{"-root", root, "-write-baseline", baselinePath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("生成基线失败: code=%d err=%s", code, errOut.String())
	}
	data, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatalf("读取基线失败: %v", err)
	}
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatalf("解析基线失败: %v", err)
	}
	entry, ok := b.Functions[".||Old"]
	if !ok || entry.Complexity <= 10 {
		t.Fatalf("基线应有 Old 的复杂例外: %+v", b.Functions)
	}
	if b.Version != baselineVersion || len(b.Packages) == 0 {
		t.Fatalf("基线元数据异常: %+v", b)
	}
	newBad := "func NewBad() {\n\tif true {\n\t\tif true {\n\t\t\tif true {\n\t\t\t\tif true {\n\t\t\t\t\tif true {\n\t\t\t\t\t\tif true {\n\t\t\t\t\t\t\tif true {\n\t\t\t\t\t\t\t\tif true {\n\t\t\t\t\t\t\t\t\tif true {\n\t\t\t\t\t\t\t\t\t\tif true {\n\t\t\t\t\t\t\t\t\t\t}\n\t\t\t\t\t\t\t\t\t}\n\t\t\t\t\t\t\t\t}\n\t\t\t\t\t\t\t}\n\t\t\t\t\t\t}\n\t\t\t\t\t}\n\t\t\t\t}\n\t\t\t}\n\t\t}\n\t}\n}\n"
	shifted := "package main\n\n\n\n" + oldFunc + "\n// Kept 保留函数。\nfunc Kept() {}\n\n" + newBad
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(shifted), 0o644); err != nil {
		t.Fatalf("写回失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"-root", root, "-baseline", baselinePath}, &out, &errOut)
	if code != 1 {
		t.Fatalf("应仅因新违规失败，code=%d out=%s", code, out.String())
	}
	text := out.String()
	if !strings.Contains(text, "NewBad") || strings.Contains(text, ".||Old 复杂度") {
		t.Fatalf("基线匹配错误: %s", text)
	}
}

// TestBaselineGrandfathersExportedItems 验证基线可放行已继承未注释导出项。
func TestBaselineGrandfathersExportedItems(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"legacy.go": "package main\n\ntype Legacy struct{}\n\nfunc Old() { if true { } }\n",
	})
	baselinePath := filepath.Join(t.TempDir(), "baseline.json")
	var out, errOut strings.Builder
	if code := run([]string{"-root", root, "-write-baseline", baselinePath}, &out, &errOut); code != 0 {
		t.Fatalf("生成基线失败 code=%d err=%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root, "-baseline", baselinePath}, &out, &errOut); code != 0 {
		t.Fatalf("既有导出项应被基线放行 code=%d out=%s", code, out.String())
	}
	withNew := "package main\n\ntype Legacy struct{}\n\nfunc Old() { if true { } }\n\ntype NewThing struct{}\n"
	if err := os.WriteFile(filepath.Join(root, "legacy.go"), []byte(withNew), 0o644); err != nil {
		t.Fatalf("写回失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root, "-baseline", baselinePath}, &out, &errOut); code != 1 {
		t.Fatalf("新导出项未注释应失败 code=%d out=%s", code, out.String())
	}
	if !strings.Contains(out.String(), "NewThing") {
		t.Fatalf("应指出 NewThing: %s", out.String())
	}
}

// TestFunctionCommentRateThreshold 验证新增函数注释率阈值。
func TestFunctionCommentRateThreshold(t *testing.T) {
	var decls strings.Builder
	decls.WriteString("package main\n\n")
	decls.WriteString("// Doc 已注释函数。\nfunc Doc() {}\n")
	for i := 0; i < 3; i++ {
		fmt.Fprintf(&decls, "func undoc%d() {}\n", i)
	}
	decls.WriteString("func short() {}\n")
	root := writeFixture(t, map[string]string{"a.go": decls.String()})
	var out, errOut strings.Builder
	code := run([]string{"-root", root}, &out, &errOut)
	if code != 1 {
		t.Fatalf("注释率不足应失败 code=%d", code)
	}
	if !strings.Contains(out.String(), "新增函数注释率") {
		t.Fatalf("缺少注释率输出: %s", out.String())
	}
}

// TestCoverageChecks 验证总覆盖率与无基线新包覆盖率门槛。
func TestCoverageChecks(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"go.mod":              "module example.com/demo\n\ngo 1.25\n",
		"a.go":                "package main\n\n// Main 入口。\nfunc Main() {}\n",
		"internal/old/old.go": "package old\n\n// Old 旧包。\nfunc Old() {}\n",
	})
	profile := "mode: atomic\nexample.com/demo/a.go:1.1,2.2 1 1\nexample.com/demo/internal/old/old.go:1.1,20.2 10 1\n"
	coverPath := filepath.Join(t.TempDir(), "cover.out")
	if err := os.WriteFile(coverPath, []byte(profile), 0o644); err != nil {
		t.Fatalf("写 cover 失败: %v", err)
	}
	var out, errOut strings.Builder
	code := run([]string{"-root", root, "-cover", coverPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("覆盖率应通过 code=%d out=%s err=%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "覆盖率总计") || !strings.Contains(out.String(), "internal/old") {
		t.Fatalf("缺少覆盖率输出: %s", out.String())
	}
	lowProfile := "mode: atomic\nexample.com/demo/a.go:1.1,2.2 10 1\nexample.com/demo/internal/new/new.go:1.1,2.2 10 1\nexample.com/demo/internal/new/new.go:3.1,4.2 5 0\n"
	lowPath := filepath.Join(t.TempDir(), "low.out")
	if err := os.WriteFile(lowPath, []byte(lowProfile), 0o644); err != nil {
		t.Fatalf("写 cover 失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"-root", root, "-cover", lowPath}, &out, &errOut)
	if code != 1 {
		t.Fatalf("新包覆盖率不足应失败 code=%d out=%s", code, out.String())
	}
	if !strings.Contains(out.String(), "internal/new") || !strings.Contains(out.String(), "85") {
		t.Fatalf("应指出新包阈值: %s", out.String())
	}
	base := Baseline{Version: baselineVersion, Packages: []string{"internal/new"}, Functions: map[string]BaselineFunc{}, ExportedItems: map[string]bool{}}
	basePath := filepath.Join(t.TempDir(), "b.json")
	data, _ := json.Marshal(base)
	if err := os.WriteFile(basePath, data, 0o644); err != nil {
		t.Fatalf("写基线失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"-root", root, "-baseline", basePath, "-cover", lowPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("基线内包不应被 85%% 拦截 code=%d out=%s", code, out.String())
	}
	badTotal := "mode: atomic\nexample.com/demo/a.go:1.1,2.2 10 1\nexample.com/demo/a.go:3.1,4.2 10 0\n"
	badPath := filepath.Join(t.TempDir(), "bad.out")
	if err := os.WriteFile(badPath, []byte(badTotal), 0o644); err != nil {
		t.Fatalf("写 cover 失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"-root", root, "-cover", badPath}, &out, &errOut)
	if code != 1 {
		t.Fatalf("总覆盖率不足应失败 code=%d", code)
	}
}

// TestCoverageErrors 验证覆盖文件缺失或损坏时的错误处理。
func TestCoverageErrors(t *testing.T) {
	root := writeFixture(t, baseFixture())
	var out, errOut strings.Builder
	if code := run([]string{"-root", root, "-cover", filepath.Join(root, "missing.out")}, &out, &errOut); code != 2 {
		t.Fatalf("缺失覆盖文件应返回 2，实际 %d", code)
	}
	badPath := filepath.Join(t.TempDir(), "bad.out")
	if err := os.WriteFile(badPath, []byte("mode: atomic\nnot-a-valid-line\n"), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root, "-cover", badPath}, &out, &errOut); code != 2 {
		t.Fatalf("损坏覆盖文件应返回 2，实际 %d", code)
	}
	emptyPath := filepath.Join(t.TempDir(), "empty.out")
	if err := os.WriteFile(emptyPath, []byte("mode: atomic\n"), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root, "-cover", emptyPath}, &out, &errOut); code != 2 {
		t.Fatalf("空覆盖 profile 应返回 2，实际 %d", code)
	}
}

// TestErrorPaths 验证参数、根目录与基线解析错误路径。
func TestErrorPaths(t *testing.T) {
	var out, errOut strings.Builder
	if code := run([]string{"-unknown"}, &out, &errOut); code != 2 {
		t.Fatalf("未知参数应返回 2，实际 %d", code)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"extra"}, &out, &errOut); code != 2 {
		t.Fatalf("多余参数应返回 2，实际 %d", code)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", filepath.Join(t.TempDir(), "nope")}, &out, &errOut); code != 2 {
		t.Fatalf("不存在根目录应返回 2，实际 %d", code)
	}
	root := writeFixture(t, baseFixture())
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root, "-baseline", filepath.Join(root, "missing.json")}, &out, &errOut); code != 2 {
		t.Fatalf("缺失基线应返回 2，实际 %d", code)
	}
	badBase := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badBase, []byte("{"), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root, "-baseline", badBase}, &out, &errOut); code != 2 {
		t.Fatalf("损坏基线应返回 2，实际 %d", code)
	}
	wrongVersion := filepath.Join(t.TempDir(), "v.json")
	if err := os.WriteFile(wrongVersion, []byte("{\"version\":99}"), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root, "-baseline", wrongVersion}, &out, &errOut); code != 2 {
		t.Fatalf("版本不匹配基线应返回 2，实际 %d", code)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root, "-write-baseline", filepath.Join(root, "blocked", "b.json")}, &out, &errOut); code != 0 {
		t.Fatalf("应自动创建基线目录，实际 %d err=%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	badRoot := writeFixture(t, map[string]string{"bad.go": "package main\nfunc {\n"})
	if code := run([]string{"-root", badRoot}, &out, &errOut); code != 2 {
		t.Fatalf("语法错误源码应返回 2，实际 %d", code)
	}
}

// TestHelperCoverageFunctions 直接覆盖注释判定、接收者解析与路径工具分支。
func TestHelperCoverageFunctions(t *testing.T) {
	if meaningfulComment(nil) {
		t.Fatal("nil 注释应为 false")
	}
	if meaningfulComment(commentGroup("//go:noinline")) {
		t.Fatal("指令注释不应视为有效中文注释")
	}
	if !meaningfulComment(commentGroup("// 处理请求逻辑")) {
		t.Fatal("中文注释应有效")
	}
	if meaningfulComment(commentGroup("// English only")) {
		t.Fatal("英文注释不应视为中文注释")
	}
	if receiverName(nil) != "" {
		t.Fatal("nil 接收者应为空")
	}
	root := writeFixture(t, map[string]string{
		"a.go": "package main\n\ntype G[T any] struct{}\n\n// M 泛型方法。\nfunc (g *G[T]) M() {}\n\nfunc outer() {\n\tf := func() { if true { } }\n\tf()\n\tg := func() func() { return func() {} }\n\tg()()\n}\n",
	})
	a, err := analyze(root)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	seenLit := false
	for _, f := range a.Functions {
		if strings.Contains(f.Name, "$lit") {
			seenLit = true
		}
		if f.Receiver != "G" && f.Receiver != "" {
			t.Fatalf("接收者解析异常: %q", f.Receiver)
		}
	}
	if !seenLit {
		t.Fatal("应统计函数字面量")
	}
	if module := readModule(root); module != "" {
		t.Fatalf("无 go.mod 时应返回空模块名，实际 %q", module)
	}
	if got := resolveCoverPackage("github.com/x/y/internal/a/a.go", "github.com/x/y", nil); got != "internal/a" {
		t.Fatalf("模块裁剪失败: %q", got)
	}
	if got := resolveCoverPackage("/tmp/x/internal/a/a.go", "", map[string]bool{"internal/a": true}); got != "internal/a" {
		t.Fatalf("后缀匹配失败: %q", got)
	}
	if got := resolveCoverPackage("foo.go", "", nil); got != "." {
		t.Fatalf("根目录解析失败: %q", got)
	}
}

// commentGroup 构造仅含单行文本的注释组。
func commentGroup(text string) *ast.CommentGroup {
	return &ast.CommentGroup{List: []*ast.Comment{{Text: text}}}
}
