package manager

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// subStoreRegexEntry 描述 Sub-Store 正则操作中的单条表达式及替换文本。
type subStoreRegexEntry struct {
	Expr string `json:"expr"`
	Now  string `json:"now"`
}

// parseSubStoreProcess 解析 Sub-Store 的 process 数组并映射到原生处理配置。
func parseSubStoreProcess(raw json.RawMessage, spec *Spec) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var operations []map[string]json.RawMessage
	if json.Unmarshal(raw, &operations) != nil {
		return fmt.Errorf("%w: process must be an array", ErrInvalid)
	}
	for _, op := range operations {
		if subStoreOperationDisabled(op) {
			continue
		}
		if err := applySubStoreOperation(op, spec); err != nil {
			return err
		}
	}
	return nil
}

// subStoreOperationDisabled 判断单个 process 操作是否被标记为禁用。
func subStoreOperationDisabled(op map[string]json.RawMessage) bool {
	var disabled bool
	if raw, ok := op["disabled"]; ok {
		_ = json.Unmarshal(raw, &disabled)
	}
	return disabled
}

// subStoreOperationType 读取 process 操作的 type 字段。
func subStoreOperationType(op map[string]json.RawMessage) (string, error) {
	var typ string
	if raw, ok := op["type"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &typ) != nil {
			return "", fmt.Errorf("%w: process type must be a string", ErrInvalid)
		}
	}
	return typ, nil
}

// applySubStoreOperation 按操作类型分派到对应的转换逻辑。
func applySubStoreOperation(op map[string]json.RawMessage, spec *Spec) error {
	typ, err := subStoreOperationType(op)
	if err != nil {
		return err
	}
	switch typ {
	case "Regex Filter":
		return applySubStoreRegexFilter(op, spec)
	case "Regex Rename Operator":
		return applySubStoreRegexRename(op, spec)
	case "Regex Delete Operator":
		return applySubStoreRegexDelete(op, spec)
	case "Sort Operator":
		spec.Processing.Sort = true
		return nil
	case "Script Filter", "Script Operator":
		return applySubStoreScript(op, spec)
	default:
		return fmt.Errorf("%w: process operation %s", errSubStoreUnsupported, typ)
	}
}

// subStoreArgs 解析 process 操作中的 args 对象。
func subStoreArgs(op map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	raw, ok := op["args"]
	if !ok || string(raw) == "null" {
		return map[string]json.RawMessage{}, nil
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return nil, fmt.Errorf("%w: process args must be an object", ErrInvalid)
	}
	return args, nil
}

// parseSubStoreRegexEntries 将正则列表解析为统一的表达式条目，兼容字符串和对象两种形式。
func parseSubStoreRegexEntries(raw json.RawMessage) ([]subStoreRegexEntry, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, fmt.Errorf("%w: regex must be an array", ErrInvalid)
	}
	entries := make([]subStoreRegexEntry, 0, len(items))
	for _, item := range items {
		var text string
		if json.Unmarshal(item, &text) == nil {
			entries = append(entries, subStoreRegexEntry{Expr: text})
			continue
		}
		var entry subStoreRegexEntry
		if json.Unmarshal(item, &entry) != nil {
			return nil, fmt.Errorf("%w: invalid regex entry", ErrInvalid)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// applySubStoreRegexFilter 将 Regex Filter 映射为 Include 或 Exclude 正则。
func applySubStoreRegexFilter(op map[string]json.RawMessage, spec *Spec) error {
	args, err := subStoreArgs(op)
	if err != nil {
		return err
	}
	var patterns []string
	if raw, ok := args["regex"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &patterns) != nil {
			return fmt.Errorf("%w: regex must be a string array", ErrInvalid)
		}
	}
	var keep bool
	if raw, ok := args["keep"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &keep) != nil {
			return fmt.Errorf("%w: keep must be a boolean", ErrInvalid)
		}
	}
	pattern := strings.Join(patterns, "|")
	if keep {
		spec.Processing.Include = pattern
	} else {
		spec.Processing.Exclude = pattern
	}
	return nil
}

// applySubStoreRegexRename 将 Regex Rename Operator 追加到重命名列表。
func applySubStoreRegexRename(op map[string]json.RawMessage, spec *Spec) error {
	args, err := subStoreArgs(op)
	if err != nil {
		return err
	}
	entries, err := parseSubStoreRegexEntries(args["regex"])
	if err != nil {
		return err
	}
	for _, entry := range entries {
		spec.Processing.Rename = append(spec.Processing.Rename, subscription.Rename{Pattern: entry.Expr, Replacement: entry.Now})
	}
	return nil
}

// applySubStoreRegexDelete 将 Regex Delete Operator 作为替换为空串的重命名追加。
func applySubStoreRegexDelete(op map[string]json.RawMessage, spec *Spec) error {
	args, err := subStoreArgs(op)
	if err != nil {
		return err
	}
	entries, err := parseSubStoreRegexEntries(args["regex"])
	if err != nil {
		return err
	}
	for _, entry := range entries {
		spec.Processing.Rename = append(spec.Processing.Rename, subscription.Rename{Pattern: entry.Expr, Replacement: ""})
	}
	return nil
}

// applySubStoreScript 将脚本类操作写入 spec.Script，并拒绝缺失内容或链接模式。
func applySubStoreScript(op map[string]json.RawMessage, spec *Spec) error {
	args, err := subStoreArgs(op)
	if err != nil {
		return err
	}
	var mode string
	if raw, ok := args["mode"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &mode) != nil {
			return fmt.Errorf("%w: script mode must be a string", ErrInvalid)
		}
	}
	if mode != "" && mode != "script" {
		return fmt.Errorf("%w: script mode %s", errSubStoreUnsupported, mode)
	}
	content, err := subStoreScriptContent(args)
	if err != nil {
		return err
	}
	spec.Script = content
	return nil
}

// subStoreScriptContent 从脚本参数中提取非空脚本内容。
func subStoreScriptContent(args map[string]json.RawMessage) (string, error) {
	raw, ok := args["content"]
	if !ok || string(raw) == "null" {
		return "", fmt.Errorf("%w: script content missing", errSubStoreUnsupported)
	}
	var content string
	if json.Unmarshal(raw, &content) != nil || content == "" {
		return "", fmt.Errorf("%w: script content missing", errSubStoreUnsupported)
	}
	return content, nil
}

// applySubStoreFlatFields 读取顶层 script 与 template 字段并写入 spec。
func applySubStoreFlatFields(doc subStoreDocument, spec *Spec) error {
	fields := []struct {
		key    string
		target *string
	}{{"script", &spec.Script}, {"template", &spec.Template}}
	for _, field := range fields {
		raw, ok := doc[field.key]
		if !ok || string(raw) == "null" {
			continue
		}
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return fmt.Errorf("%w: %s must be a string", ErrInvalid, field.key)
		}
		*field.target = value
	}
	return nil
}
