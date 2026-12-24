package scriptvm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// sampleNodes 返回测试使用的最小节点集合。
func sampleNodes() []subscription.Node {
	return []subscription.Node{
		{"name": "alpha", "type": "trojan", "server": "a.example", "port": 443, "password": "secret-a"},
		{"name": "beta", "type": "ss", "server": "b.example", "port": 8443, "cipher": "aes-128-gcm", "password": "secret-b"},
	}
}

// mustErr 断言错误匹配预期哨兵错误。
func mustErr(t *testing.T, err error, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

// assertNoLeak 断言错误信息不包含敏感片段。
func assertNoLeak(t *testing.T, err error, secret string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked secret fragment %q: %v", secret, err)
	}
}

// TestRunOperatorSyncAndIsolation 验证同步 operator 的转换结果与输入隔离。
func TestRunOperatorSyncAndIsolation(t *testing.T) {
	source := `function operator(proxies) {
  proxies[0].name = "alpha-renamed";
  proxies[1].extra = {nested: [1, true]};
  return proxies;
}`
	nodes := sampleNodes()
	out, err := Run(context.Background(), source, nodes)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(out))
	}
	if out[0]["name"] != "alpha-renamed" {
		t.Fatalf("unexpected first name: %v", out[0]["name"])
	}
	if nodes[0]["name"] != "alpha" {
		t.Fatalf("input node was mutated: %v", nodes[0]["name"])
	}
	if out[1]["extra"] == nil {
		t.Fatal("expected nested field in second node")
	}
}

// TestRunFilterMaskAndIsolation 验证 filter 返回布尔数组时的筛选与副本隔离。
func TestRunFilterMaskAndIsolation(t *testing.T) {
	nodes := sampleNodes()
	out, err := Run(context.Background(), `function filter(proxies) { return [false, true]; }`, nodes)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 node, got %d", len(out))
	}
	if out[0]["name"] != "beta" {
		t.Fatalf("unexpected selected node: %v", out[0]["name"])
	}
	out[0]["name"] = "mutated"
	if nodes[1]["name"] != "beta" {
		t.Fatalf("mask output shares input map: %v", nodes[1]["name"])
	}
}

// TestRunAsyncAndPromise 验证异步函数与已兑现 Promise 的支持。
func TestRunAsyncAndPromise(t *testing.T) {
	cases := []struct {
		name       string
		source     string
		wantName   string
		wantLength int
	}{
		{
			name:       "promise_resolve",
			source:     `function operator(proxies) { return Promise.resolve(proxies.slice(0, 1)); }`,
			wantName:   "alpha",
			wantLength: 1,
		},
		{
			name:       "async_operator",
			source:     `async function operator(proxies) { await Promise.resolve(); return proxies.slice(1); }`,
			wantName:   "beta",
			wantLength: 1,
		},
		{
			name:       "async_filter",
			source:     `async function filter(proxies) { await Promise.resolve(); return [true, false]; }`,
			wantName:   "alpha",
			wantLength: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Run(context.Background(), tc.source, sampleNodes())
			if err != nil {
				t.Fatalf("run failed: %v", err)
			}
			if len(out) != tc.wantLength {
				t.Fatalf("expected %d nodes, got %d", tc.wantLength, len(out))
			}
			if out[0]["name"] != tc.wantName {
				t.Fatalf("unexpected name: %v", out[0]["name"])
			}
		})
	}
}

// TestRunOperatorBooleanMask 验证 operator 也可返回布尔掩码。
func TestRunOperatorBooleanMask(t *testing.T) {
	out, err := Run(context.Background(), `function operator(proxies) { return [false, true]; }`, sampleNodes())
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(out) != 1 || out[0]["name"] != "beta" {
		t.Fatalf("unexpected mask result: %v", out)
	}
}

// TestRunEmptyResult 验证返回空数组时得到非 nil 的空切片。
func TestRunEmptyResult(t *testing.T) {
	out, err := Run(context.Background(), `function operator() { return []; }`, sampleNodes())
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if out == nil || len(out) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", out)
	}
}

// TestRunMissingEntry 验证缺少入口函数时返回固定错误。
func TestRunMissingEntry(t *testing.T) {
	for _, source := range []string{"", "var value = 1;"} {
		_, err := Run(context.Background(), source, sampleNodes())
		mustErr(t, err, ErrMissingEntry)
	}
}

// TestRunSyntaxAndRuntimeErrorsSanitized 验证语法与运行时错误不泄露脚本秘密。
func TestRunSyntaxAndRuntimeErrorsSanitized(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   error
		secret string
	}{
		{
			name:   "syntax",
			source: `function operator() { const SECRET_TOKEN = ; }`,
			want:   ErrSyntax,
			secret: "SECRET_TOKEN",
		},
		{
			name:   "runtime",
			source: `function operator() { throw new Error("SECRET_TOKEN"); }`,
			want:   ErrRuntime,
			secret: "SECRET_TOKEN",
		},
		{
			name:   "require_missing",
			source: `function operator() { require("SECRET_FS"); return []; }`,
			want:   ErrRuntime,
			secret: "SECRET_FS",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Run(context.Background(), tc.source, sampleNodes())
			mustErr(t, err, tc.want)
			assertNoLeak(t, err, tc.secret)
		})
	}
}

// TestRunNativeModulesHidden 验证原生模块相关全局变量未暴露。
func TestRunNativeModulesHidden(t *testing.T) {
	source := `function operator(proxies) {
  var names = [typeof require, typeof process, typeof module, typeof exports];
  if (names.join(",") !== "undefined,undefined,undefined,undefined") {
    throw new Error("native module exposed");
  }
  return proxies;
}`
	out, err := Run(context.Background(), source, sampleNodes())
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(out))
	}
}

// TestRunTimeout 验证无限循环会在上下文超时后中断。
func TestRunTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := Run(ctx, `function operator() { while (true) {} }`, sampleNodes())
	mustErr(t, err, ErrTimeout)
}

// TestRunPreCanceled 验证已取消的上下文立即失败。
func TestRunPreCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Run(ctx, `function operator(proxies) { return proxies; }`, sampleNodes())
	mustErr(t, err, ErrCanceled)
}

// TestRunCanceledDuringLoop 验证执行期间取消上下文会中断脚本。
func TestRunCanceledDuringLoop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	_, err := Run(ctx, `function operator() { while (true) {} }`, sampleNodes())
	mustErr(t, err, ErrCanceled)
}

// TestRunInputLimits 验证源码长度、节点数量与输入序列化限制。
func TestRunInputLimits(t *testing.T) {
	largeSource := strings.Repeat("a", maxSourceBytes+1)
	manyNodes := make([]subscription.Node, maxNodes+1)
	largeNode := []subscription.Node{{"name": strings.Repeat("a", maxJSONBytes+1)}}
	cases := []struct {
		name   string
		source string
		nodes  []subscription.Node
		want   error
	}{
		{"source_size", largeSource, sampleNodes(), ErrScriptTooLarge},
		{"node_count", `function operator(p) { return p; }`, manyNodes, ErrTooManyNodes},
		{"nil_node", `function operator(p) { return p; }`, []subscription.Node{nil}, ErrInvalidInput},
		{"marshal_error", `function operator(p) { return p; }`, []subscription.Node{{"bad": make(chan int)}}, ErrInvalidInput},
		{"input_size", `function operator(p) { return p; }`, largeNode, ErrInputTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Run(context.Background(), tc.source, tc.nodes)
			mustErr(t, err, tc.want)
		})
	}
}

// TestRunInvalidResultCases 验证非法返回值、拒绝与未兑现 Promise 的错误分类。
func TestRunInvalidResultCases(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   error
		secret string
	}{
		{"scalar", `function operator() { return "x"; }`, ErrInvalidResult, ""},
		{"number_array", `function operator() { return [1, 2]; }`, ErrInvalidResult, ""},
		{"null_element", `function operator() { return [null]; }`, ErrInvalidResult, ""},
		{"short_mask", `function operator() { return [true]; }`, ErrInvalidResult, ""},
		{"mixed_array", `function operator() { return [true, {}]; }`, ErrInvalidResult, ""},
		{"undefined", `function operator() { return undefined; }`, ErrInvalidResult, ""},
		{"circular", `function operator() { var a = {}; a.self = a; return [a]; }`, ErrInvalidResult, ""},
		{"rejected", `function operator() { return Promise.reject(new Error("SECRET_REJECT")); }`, ErrPromiseRejected, "SECRET_REJECT"},
		{"pending", `function operator() { return new Promise(function () {}); }`, ErrPromisePending, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Run(context.Background(), tc.source, sampleNodes())
			mustErr(t, err, tc.want)
			if tc.secret != "" {
				assertNoLeak(t, err, tc.secret)
			}
		})
	}
}

// TestRunOutputNodeLimit 验证脚本返回超过上限的节点数组会被拒绝。
func TestRunOutputNodeLimit(t *testing.T) {
	source := "function operator() { var out = []; for (var i = 0; i < " +
		strconv.Itoa(maxNodes+1) + "; i++) { out.push({name: \"n\"}); } return out; }"
	_, err := Run(context.Background(), source, sampleNodes())
	mustErr(t, err, ErrTooManyNodes)
}

// TestRunStackOverflow 验证递归过深会返回执行资源限制错误。
func TestRunStackOverflow(t *testing.T) {
	_, err := Run(context.Background(), `function operator() { return operator(); }`, sampleNodes())
	mustErr(t, err, ErrScriptLimit)
}

// TestRunJSONNumberNormalization 验证输出 JSON 数字保持整数与浮点类型。
func TestRunJSONNumberNormalization(t *testing.T) {
	source := `function operator() {
  return [{name: "n", type: "ss", server: "s", port: 443, nested: {ratio: 1.5, list: [1, true, null]}}];
}`
	out, err := Run(context.Background(), source, sampleNodes())
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if out[0]["port"] != 443 {
		t.Fatalf("expected integer port, got %#v", out[0]["port"])
	}
	nested := out[0]["nested"].(map[string]any)
	if nested["ratio"] != 1.5 {
		t.Fatalf("expected float ratio, got %#v", nested["ratio"])
	}
}

// TestRunBuiltinsB64ArgumentsConsole 验证常用内建函数、$arguments 与 console。
func TestRunBuiltinsB64ArgumentsConsole(t *testing.T) {
	source := `function operator(proxies) {
  console.log("ignored");
  $arguments.marker = 1;
  var encoded = b64e("hello你好");
  var decoded = b64d(encoded);
  proxies[0].name = decoded + "-" + Object.keys($arguments).length;
  proxies[1].name = [b64e(), b64d(), b64e(null), b64e(123)].join("|");
  return proxies;
}`
	out, err := Run(context.Background(), source, sampleNodes())
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if out[0]["name"] != "hello你好-1" {
		t.Fatalf("unexpected first name: %v", out[0]["name"])
	}
	if out[1]["name"] != "|||MTIz" {
		t.Fatalf("unexpected second name: %v", out[1]["name"])
	}
}

// TestRunB64Variants 验证 b64d 支持标准、URL 安全以及无填充编码。
func TestRunB64Variants(t *testing.T) {
	raw := []byte("hello~>")
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, encoding := range encodings {
		encoded := encoding.EncodeToString(raw)
		source := `function operator(proxies) { proxies[0].name = b64d("` + encoded + `"); return proxies; }`
		out, err := Run(context.Background(), source, sampleNodes())
		if err != nil {
			t.Fatalf("run failed for %q: %v", encoded, err)
		}
		if out[0]["name"] != "hello~>" {
			t.Fatalf("unexpected decode for %q: %v", encoded, out[0]["name"])
		}
	}
}

// TestRunB64InvalidSanitized 验证非法 Base64 的错误不泄露输入。
func TestRunB64InvalidSanitized(t *testing.T) {
	_, err := Run(context.Background(), `function operator() { b64d("SECRET_B64!!!"); return []; }`, sampleNodes())
	mustErr(t, err, ErrRuntime)
	assertNoLeak(t, err, "SECRET_B64")
}

// TestRunB64InvalidCaught 验证脚本可以捕获 Base64 解码异常。
func TestRunB64InvalidCaught(t *testing.T) {
	source := `function operator(proxies) {
  try { b64d("!!!"); } catch (e) { proxies[0].name = "caught"; }
  return proxies;
}`
	out, err := Run(context.Background(), source, sampleNodes())
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if out[0]["name"] != "caught" {
		t.Fatalf("expected caught marker, got %v", out[0]["name"])
	}
}

// TestRunProxyUtilsYAML 验证 ProxyUtils.yaml 与全局 yaml 的读写往返。
func TestRunProxyUtilsYAML(t *testing.T) {
	source := `function operator(proxies) {
  var data = ProxyUtils.yaml.safeLoad("a: 1\nb:\n  - x\n  - y\nflag: true\n");
  var dumped = ProxyUtils.yaml.safeDump({a: data.a, b: data.b, flag: data.flag, empty: null});
  var round = yaml.safeLoad(dumped);
  proxies[0].name = round.b.join("-") + ":" + round.a + ":" + round.flag + ":" + round.empty;
  return proxies;
}`
	out, err := Run(context.Background(), source, sampleNodes())
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if out[0]["name"] != "x-y:1:true:null" {
		t.Fatalf("unexpected YAML result: %v", out[0]["name"])
	}
}

// TestRunYAMLInvalidSanitized 验证 YAML 解析失败时不泄露文档内容。
func TestRunYAMLInvalidSanitized(t *testing.T) {
	source := `function operator() { return [{name: ProxyUtils.yaml.safeLoad("SECRET_YAML: [")}]; }`
	_, err := Run(context.Background(), source, sampleNodes())
	mustErr(t, err, ErrRuntime)
	assertNoLeak(t, err, "SECRET_YAML")
}

// TestYAMLLoadSuccess 验证空文档与基础映射加载。
func TestYAMLLoadSuccess(t *testing.T) {
	empty, err := loadYAMLToJSON("")
	if err != nil || empty != "null" {
		t.Fatalf("unexpected empty YAML result %q, %v", empty, err)
	}
	loaded, err := loadYAMLToJSON("a: 1\nb: [x, y]\n")
	if err != nil || !strings.Contains(loaded, `"a":1`) {
		t.Fatalf("unexpected YAML load result %q, %v", loaded, err)
	}
}

// TestYAMLLoadRejectsInvalid 验证多文档、非法语法、超长输入与嵌套过深被拒绝。
func TestYAMLLoadRejectsInvalid(t *testing.T) {
	if _, err := loadYAMLToJSON("a: 1\n---\nb: 2\n"); !errors.Is(err, ErrInvalidYAML) {
		t.Fatalf("expected multi-document error, got %v", err)
	}
	if _, err := loadYAMLToJSON("secret: ["); !errors.Is(err, ErrInvalidYAML) {
		t.Fatalf("expected invalid yaml error, got %v", err)
	}
	if _, err := loadYAMLToJSON(strings.Repeat("a", maxYAMLInputBytes+1)); !errors.Is(err, ErrYAMLTooLarge) {
		t.Fatalf("expected size error, got %v", err)
	}
	deep := strings.Repeat("[", maxYAMLDepth+2) + "0" + strings.Repeat("]", maxYAMLDepth+2)
	if _, err := loadYAMLToJSON(deep); !errors.Is(err, ErrInvalidYAML) {
		t.Fatalf("expected depth error, got %v", err)
	}
}

// TestYAMLNormalizationGuards 验证非字符串键、数量与深度预算以及默认分支。
func TestYAMLNormalizationGuards(t *testing.T) {
	normalized, err := normalizeYAML(map[any]any{1: "x"}, &yamlBudget{}, 0)
	if err != nil {
		t.Fatalf("normalize failed: %v", err)
	}
	object := normalized.(map[string]any)
	if object["1"] != "x" {
		t.Fatalf("unexpected normalized object: %#v", object)
	}
	if _, err := normalizeYAML("x", &yamlBudget{count: maxYAMLValues}, 0); !errors.Is(err, ErrInvalidYAML) {
		t.Fatalf("expected count budget error, got %v", err)
	}
	if _, err := normalizeYAML("x", &yamlBudget{}, maxYAMLDepth+1); !errors.Is(err, ErrInvalidYAML) {
		t.Fatalf("expected depth budget error, got %v", err)
	}
	scalar, err := normalizeYAML("plain", &yamlBudget{}, 0)
	if err != nil || scalar != "plain" {
		t.Fatalf("unexpected scalar result: %#v, %v", scalar, err)
	}
}

// TestYAMLDumpHelpers 验证安全导出对空输入、非法 JSON 与正常对象的处理。
func TestYAMLDumpHelpers(t *testing.T) {
	if _, err := dumpJSONToYAML(""); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("expected empty error, got %v", err)
	}
	if _, err := dumpJSONToYAML("{bad"); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("expected invalid json error, got %v", err)
	}
	dumped, err := dumpJSONToYAML(`{"a":1,"b":["x"]}`)
	if err != nil || !strings.Contains(dumped, "a: 1") {
		t.Fatalf("unexpected dump result %q, %v", dumped, err)
	}
}

// TestStatusFromVM 验证驱动状态到固定哨兵错误的映射。
func TestStatusFromVM(t *testing.T) {
	cases := []struct {
		name  string
		set   bool
		value any
		want  error
	}{
		{"unset", false, nil, ErrRuntime},
		{"undefined", true, goja.Undefined(), ErrRuntime},
		{"ok", true, "ok", nil},
		{"missing", true, "missing", ErrMissingEntry},
		{"rejected", true, "rejected", ErrPromiseRejected},
		{"pending", true, "pending", ErrPromisePending},
		{"type", true, "type", ErrInvalidResult},
		{"serialize", true, "serialize", ErrInvalidResult},
		{"unknown", true, "other", ErrRuntime},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vm := goja.New()
			if tc.set {
				_ = vm.Set("__scriptvm_status__", tc.value)
			}
			got := statusFromVM(vm)
			if tc.want == nil && got != nil {
				t.Fatalf("expected nil error, got %v", got)
			}
			if tc.want != nil && !errors.Is(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestContextErrorMapping 验证上下文取消与超时映射到不同哨兵错误。
func TestContextErrorMapping(t *testing.T) {
	if !errors.Is(contextError(context.Canceled), ErrCanceled) {
		t.Fatal("expected canceled mapping")
	}
	if !errors.Is(contextError(context.DeadlineExceeded), ErrTimeout) {
		t.Fatal("expected timeout mapping")
	}
}

// TestMapExecutionErrorSanitized 验证底层异常被替换为固定错误。
func TestMapExecutionErrorSanitized(t *testing.T) {
	err := mapExecutionError(context.Background(), errors.New("SECRET_DETAIL"))
	mustErr(t, err, ErrRuntime)
	assertNoLeak(t, err, "SECRET_DETAIL")
}

// TestRecoverRunSanitized 验证执行恐慌被恢复且不泄露恐慌内容。
func TestRecoverRunSanitized(t *testing.T) {
	out := []subscription.Node{{"name": "x"}}
	var err error
	func() {
		defer recoverRun(&out, &err)
		panic("SECRET_PANIC")
	}()
	if out != nil {
		t.Fatalf("expected output cleared, got %#v", out)
	}
	mustErr(t, err, ErrRuntime)
	assertNoLeak(t, err, "SECRET_PANIC")
}

// TestCollectOutputGuards 验证输出缺失、非法 JSON、非数组、空数组与超限保护。
func TestCollectOutputGuards(t *testing.T) {
	vm := goja.New()
	if _, err := collectOutput(vm, nil); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("expected missing output error, got %v", err)
	}
	_ = vm.Set("__scriptvm_output__", "not json")
	if _, err := collectOutput(vm, nil); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("expected invalid json error, got %v", err)
	}
	_ = vm.Set("__scriptvm_output__", `{}`)
	if _, err := collectOutput(vm, nil); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("expected non-array error, got %v", err)
	}
	_ = vm.Set("__scriptvm_output__", "[]")
	out, err := collectOutput(vm, nil)
	if err != nil || out == nil || len(out) != 0 {
		t.Fatalf("unexpected empty result: %#v, %v", out, err)
	}
	_ = vm.Set("__scriptvm_output__", strings.Repeat("a", maxJSONBytes+1))
	if _, err := collectOutput(vm, nil); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("expected output size error, got %v", err)
	}
}

// TestJSONNumberParsing 验证 JSON 数字归一化辅助函数。
func TestJSONNumberParsing(t *testing.T) {
	cases := []struct {
		input string
		want  any
	}{
		{"42", 42},
		{"1.5", 1.5},
		{"bad", "bad"},
	}
	for _, tc := range cases {
		got := parseJSONNumber(json.Number(tc.input))
		if got != tc.want {
			t.Fatalf("input %q: got %#v, want %#v", tc.input, got, tc.want)
		}
	}
	value := map[string]any{"a": json.Number("7"), "b": []any{json.Number("2.5")}}
	normalized := normalizeJSONNumbers(value).(map[string]any)
	if normalized["a"] != 7 {
		t.Fatalf("unexpected normalized int: %#v", normalized["a"])
	}
	items := normalized["b"].([]any)
	if items[0] != 2.5 {
		t.Fatalf("unexpected normalized float: %#v", items[0])
	}
}
