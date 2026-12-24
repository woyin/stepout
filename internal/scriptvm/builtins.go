package scriptvm

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/dop251/goja"
	"gopkg.in/yaml.v3"
)

// base64Encodings 列出 b64d 依次尝试的标准与 URL 安全编码。
var base64Encodings = []*base64.Encoding{
	base64.StdEncoding,
	base64.RawStdEncoding,
	base64.URLEncoding,
	base64.RawURLEncoding,
}

// argumentString 读取指定位置的参数并统一转换为字符串。
func argumentString(call goja.FunctionCall, index int) string {
	if index >= len(call.Arguments) {
		return ""
	}
	value := call.Argument(index)
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return ""
	}
	return value.String()
}

// b64Encode 返回将 UTF-8 文本编码为标准 Base64 的脚本函数。
func b64Encode(vm *goja.Runtime) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		text := argumentString(call, 0)
		return vm.ToValue(base64.StdEncoding.EncodeToString([]byte(text)))
	}
}

// b64Decode 返回支持多种 Base64 变体的脚本解码函数。
func b64Decode(vm *goja.Runtime) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		text := strings.Join(strings.Fields(argumentString(call, 0)), "")
		for _, encoding := range base64Encodings {
			if decoded, err := encoding.DecodeString(text); err == nil {
				return vm.ToValue(string(decoded))
			}
		}
		panic(vm.NewGoError(errors.New("invalid base64")))
	}
}

// yamlSafeLoad 返回将受限 YAML 文本解析为 JSON 兼容值的桥接函数。
func yamlSafeLoad(vm *goja.Runtime) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		encoded, err := loadYAMLToJSON(argumentString(call, 0))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(encoded)
	}
}

// yamlSafeDump 返回将 JSON 文本安全导出为 YAML 的桥接函数。
func yamlSafeDump(vm *goja.Runtime) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		encoded, err := dumpJSONToYAML(argumentString(call, 0))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(encoded)
	}
}

// loadYAMLToJSON 解析单个 YAML 文档并返回受大小限制的 JSON 文本。
func loadYAMLToJSON(text string) (string, error) {
	if len(text) > maxYAMLInputBytes {
		return "", ErrYAMLTooLarge
	}
	value, err := decodeSingleYAML([]byte(text))
	if err != nil {
		return "", err
	}
	normalized, err := normalizeYAML(value, &yamlBudget{}, 0)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return "", ErrInvalidYAML
	}
	if len(encoded) > maxJSONBytes {
		return "", ErrOutputTooLarge
	}
	return string(encoded), nil
}

// decodeSingleYAML 解码唯一 YAML 文档并拒绝多文档输入。
func decodeSingleYAML(data []byte) (any, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var value any
	err := decoder.Decode(&value)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrInvalidYAML
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, ErrInvalidYAML
	}
	return value, nil
}

// yamlBudget 记录 YAML 归一化过程中的深度与节点数量预算。
type yamlBudget struct {
	count int
}

// consume 检查当前深度与累计节点数量是否超过限制。
func (budget *yamlBudget) consume(depth int) error {
	budget.count++
	if depth > maxYAMLDepth {
		return ErrInvalidYAML
	}
	if budget.count > maxYAMLValues {
		return ErrInvalidYAML
	}
	return nil
}

// normalizeYAML 递归转换 YAML 值，确保键为字符串且规模受限。
func normalizeYAML(value any, budget *yamlBudget, depth int) (any, error) {
	if err := budget.consume(depth); err != nil {
		return nil, err
	}
	switch typed := value.(type) {
	case map[string]any:
		return normalizeStringMap(typed, budget, depth)
	case map[any]any:
		return normalizeAnyMap(typed, budget, depth)
	case []any:
		return normalizeSlice(typed, budget, depth)
	default:
		return value, nil
	}
}

// normalizeStringMap 递归归一化字符串键映射的所有值。
func normalizeStringMap(input map[string]any, budget *yamlBudget, depth int) (map[string]any, error) {
	output := make(map[string]any, len(input))
	for key, item := range input {
		normalized, err := normalizeYAML(item, budget, depth+1)
		if err != nil {
			return nil, err
		}
		output[key] = normalized
	}
	return output, nil
}

// normalizeAnyMap 将任意键映射转换为字符串键映射并递归归一化。
func normalizeAnyMap(input map[any]any, budget *yamlBudget, depth int) (map[string]any, error) {
	output := make(map[string]any, len(input))
	for key, item := range input {
		normalized, err := normalizeYAML(item, budget, depth+1)
		if err != nil {
			return nil, err
		}
		output[fmt.Sprint(key)] = normalized
	}
	return output, nil
}

// normalizeSlice 递归归一化数组中的每个元素。
func normalizeSlice(input []any, budget *yamlBudget, depth int) ([]any, error) {
	output := make([]any, len(input))
	for index, item := range input {
		normalized, err := normalizeYAML(item, budget, depth+1)
		if err != nil {
			return nil, err
		}
		output[index] = normalized
	}
	return output, nil
}

// dumpJSONToYAML 将受限 JSON 文本解析并导出为 YAML 文本。
func dumpJSONToYAML(text string) (string, error) {
	if len(text) == 0 || len(text) > maxJSONBytes {
		return "", ErrInvalidResult
	}
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return "", ErrInvalidResult
	}
	normalized, err := normalizeYAML(value, &yamlBudget{}, 0)
	if err != nil {
		return "", err
	}
	dumped, err := yaml.Marshal(normalized)
	if err != nil {
		return "", ErrInvalidYAML
	}
	if len(dumped) > maxJSONBytes {
		return "", ErrOutputTooLarge
	}
	return string(dumped), nil
}
