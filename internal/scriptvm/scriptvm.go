// Package scriptvm 在 Goja 解释器中运行受信任管理员编写的订阅处理脚本。
// 脚本通过 JSON 副本读写节点，支持同步返回值以及已兑现的 Promise。
package scriptvm

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// 执行与数据规模限制，用于在 256MB 进程预算内约束脚本行为。
const (
	maxSourceBytes    = 256 << 10
	maxExecutionTime  = 2 * time.Second
	maxCallStackDepth = 256
	maxJSONBytes      = subscription.MaxInputBytes
	maxNodes          = subscription.MaxNodes
	maxYAMLInputBytes = 1 << 20
	maxYAMLDepth      = 64
	maxYAMLValues     = 200000
)

// 导出的固定错误，所有执行失败都映射到这些不含用户数据的消息。
var (
	// ErrScriptTooLarge 表示脚本源码超过允许的最大字节数。
	ErrScriptTooLarge = errors.New("script source exceeds size limit")
	// ErrTooManyNodes 表示输入或输出节点数量超过限制。
	ErrTooManyNodes = errors.New("node count exceeds limit")
	// ErrInputTooLarge 表示输入节点序列化后超过大小限制。
	ErrInputTooLarge = errors.New("script input exceeds size limit")
	// ErrInvalidInput 表示输入节点包含空节点、不可序列化值或非法结构。
	ErrInvalidInput = errors.New("invalid input nodes")
	// ErrSyntax 表示脚本源码存在语法错误。
	ErrSyntax = errors.New("script syntax error")
	// ErrRuntime 表示脚本执行时抛出异常。
	ErrRuntime = errors.New("script execution failed")
	// ErrScriptLimit 表示脚本超过调用栈等执行资源限制。
	ErrScriptLimit = errors.New("script exceeded execution limits")
	// ErrTimeout 表示脚本执行超时并被中断。
	ErrTimeout = errors.New("script execution timed out")
	// ErrCanceled 表示执行被调用方上下文取消。
	ErrCanceled = errors.New("script execution canceled")
	// ErrMissingEntry 表示脚本未定义 operator 或 filter 入口函数。
	ErrMissingEntry = errors.New("script must define operator or filter")
	// ErrPromiseRejected 表示脚本返回的 Promise 已拒绝。
	ErrPromiseRejected = errors.New("script promise rejected")
	// ErrPromisePending 表示脚本返回的 Promise 尚未兑现。
	ErrPromisePending = errors.New("script promise is not settled")
	// ErrInvalidResult 表示脚本返回值不是受支持的节点数组或布尔数组。
	ErrInvalidResult = errors.New("script returned an invalid result")
	// ErrOutputTooLarge 表示脚本输出超过大小限制。
	ErrOutputTooLarge = errors.New("script output exceeds size limit")
	// ErrYAMLTooLarge 表示 YAML 输入超过大小限制。
	ErrYAMLTooLarge = errors.New("yaml input exceeds size limit")
	// ErrInvalidYAML 表示 YAML 文档无效、超过结构限制或包含多文档。
	ErrInvalidYAML = errors.New("invalid yaml document")
)

// Run 执行订阅脚本并返回与输入隔离的节点结果。
// 脚本可定义 operator(proxies) 或 filter(proxies)，同步返回或返回已兑现 Promise；
// 返回节点数组时直接作为结果，返回等长布尔数组时按掩码筛选输入节点。
func Run(ctx context.Context, source string, nodes []subscription.Node) (out []subscription.Node, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	defer recoverRun(&out, &err)
	if err = validateInput(source, nodes); err != nil {
		return nil, err
	}
	input, err := marshalNodes(nodes)
	if err != nil {
		return nil, err
	}
	return executeScript(ctx, source, input, nodes)
}

// validateInput 检查源码长度与输入节点数量是否超过限制。
func validateInput(source string, nodes []subscription.Node) error {
	if len(source) > maxSourceBytes {
		return ErrScriptTooLarge
	}
	if len(nodes) > maxNodes {
		return ErrTooManyNodes
	}
	return nil
}

// marshalNodes 校验并序列化输入节点，确保进入脚本的是纯 JSON 数据。
func marshalNodes(nodes []subscription.Node) ([]byte, error) {
	for _, node := range nodes {
		if node == nil {
			return nil, ErrInvalidInput
		}
	}
	data, err := json.Marshal(nodes)
	if err != nil {
		return nil, ErrInvalidInput
	}
	if len(data) > maxJSONBytes {
		return nil, ErrInputTooLarge
	}
	return data, nil
}

// executeScript 在独立 Goja 运行时中编译并执行脚本及其驱动代码。
func executeScript(ctx context.Context, source string, input []byte, nodes []subscription.Node) ([]subscription.Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, contextError(err)
	}
	program, err := goja.Compile("subscription-script.js", source, false)
	if err != nil {
		return nil, ErrSyntax
	}
	vm := goja.New()
	if err := setupRuntime(vm); err != nil {
		return nil, ErrRuntime
	}
	runCtx, cancel := context.WithTimeout(ctx, maxExecutionTime)
	defer cancel()
	stop := startInterruptWatcher(runCtx, vm)
	defer stop()
	if _, err := vm.RunProgram(program); err != nil {
		return nil, mapExecutionError(runCtx, err)
	}
	if err := runDriver(runCtx, vm, input); err != nil {
		return nil, err
	}
	return collectOutput(vm, nodes)
}

// runDriver 注入输入 JSON 并运行驱动脚本以读取入口函数返回值。
func runDriver(ctx context.Context, vm *goja.Runtime, input []byte) error {
	if err := vm.Set("__scriptvm_input__", string(input)); err != nil {
		return ErrRuntime
	}
	if _, err := vm.RunString(driverScript); err != nil {
		return mapExecutionError(ctx, err)
	}
	return statusFromVM(vm)
}

// statusFromVM 将驱动脚本写入的状态转换为固定哨兵错误。
func statusFromVM(vm *goja.Runtime) error {
	statusValue := vm.Get("__scriptvm_status__")
	if statusValue == nil || goja.IsUndefined(statusValue) {
		return ErrRuntime
	}
	err, ok := statusErrors[statusValue.String()]
	if !ok {
		return ErrRuntime
	}
	return err
}

// collectOutput 读取驱动输出并解析节点数组或布尔掩码。
func collectOutput(vm *goja.Runtime, nodes []subscription.Node) ([]subscription.Node, error) {
	outputValue := vm.Get("__scriptvm_output__")
	if outputValue == nil || goja.IsUndefined(outputValue) {
		return nil, ErrInvalidResult
	}
	encoded := outputValue.String()
	if len(encoded) > maxJSONBytes {
		return nil, ErrOutputTooLarge
	}
	parsed, err := decodeJSONValue(encoded)
	if err != nil {
		return nil, ErrInvalidResult
	}
	items, ok := parsed.([]any)
	if !ok {
		return nil, ErrInvalidResult
	}
	if len(items) > maxNodes {
		return nil, ErrTooManyNodes
	}
	if len(items) == 0 {
		return []subscription.Node{}, nil
	}
	if isBoolMask(items) {
		return applyMask(items, nodes)
	}
	return nodesFromItems(items)
}

// isBoolMask 判断数组元素是否全部为布尔值。
func isBoolMask(items []any) bool {
	for _, item := range items {
		if _, ok := item.(bool); !ok {
			return false
		}
	}
	return true
}

// applyMask 按布尔掩码筛选输入节点并返回彼此隔离的副本。
func applyMask(items []any, nodes []subscription.Node) ([]subscription.Node, error) {
	if len(items) != len(nodes) {
		return nil, ErrInvalidResult
	}
	output := make([]subscription.Node, 0, len(nodes))
	for index, item := range items {
		if item.(bool) {
			output = append(output, copyNode(nodes[index]))
		}
	}
	return output, nil
}

// copyNode 浅拷贝节点映射，避免筛选结果修改调用方输入。
func copyNode(node subscription.Node) subscription.Node {
	copied := make(subscription.Node, len(node))
	for key, value := range node {
		copied[key] = value
	}
	return copied
}

// nodesFromItems 校验脚本返回的节点对象数组并转换为节点切片。
func nodesFromItems(items []any) ([]subscription.Node, error) {
	output := make([]subscription.Node, 0, len(items))
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok || object == nil {
			return nil, ErrInvalidResult
		}
		output = append(output, subscription.Node(object))
	}
	return output, nil
}

// decodeJSONValue 解析 JSON 并统一归一化其中的数字类型。
func decodeJSONValue(encoded string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, ErrInvalidResult
	}
	return normalizeJSONNumbers(value), nil
}

// normalizeJSONNumbers 递归将 JSON 数字转换为整数或浮点数。
func normalizeJSONNumbers(value any) any {
	switch typed := value.(type) {
	case json.Number:
		return parseJSONNumber(typed)
	case map[string]any:
		for key, item := range typed {
			typed[key] = normalizeJSONNumbers(item)
		}
		return typed
	case []any:
		for index, item := range typed {
			typed[index] = normalizeJSONNumbers(item)
		}
		return typed
	default:
		return value
	}
}

// parseJSONNumber 将 JSON 数字文本解析为整数、浮点数或保留原字符串。
func parseJSONNumber(number json.Number) any {
	if integer, err := strconv.ParseInt(number.String(), 10, 64); err == nil {
		return int(integer)
	}
	if float, err := strconv.ParseFloat(number.String(), 64); err == nil {
		return float
	}
	return number.String()
}

// mapExecutionError 将 Goja 执行错误映射为不泄露细节的固定错误。
func mapExecutionError(ctx context.Context, err error) error {
	var interrupted *goja.InterruptedError
	if errors.As(err, &interrupted) {
		return contextError(ctx.Err())
	}
	var overflow *goja.StackOverflowError
	if errors.As(err, &overflow) {
		return ErrScriptLimit
	}
	return ErrRuntime
}

// contextError 将上下文错误映射为取消或超时哨兵错误。
func contextError(err error) error {
	if errors.Is(err, context.Canceled) {
		return ErrCanceled
	}
	return ErrTimeout
}

// startInterruptWatcher 监听上下文取消并中断正在运行的脚本。
func startInterruptWatcher(ctx context.Context, vm *goja.Runtime) func() {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			vm.Interrupt(ctx.Err())
		case <-done:
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-stopped
			vm.ClearInterrupt()
		})
	}
}

// recoverRun 捕获执行过程中的恐慌并转换为固定运行时错误。
func recoverRun(out *[]subscription.Node, err *error) {
	if recovered := recover(); recovered != nil {
		*out = nil
		*err = ErrRuntime
	}
}
