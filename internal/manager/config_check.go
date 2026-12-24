package manager

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// configCheckMaxRequestBytes 限制配置检查请求体读取上限。
	configCheckMaxRequestBytes = 4 << 20
	// configCheckMaxContentBytes 限制待检查配置正文大小。
	configCheckMaxContentBytes = 512 << 10
	// configCheckMaxLineBytes 限制配置单行长度。
	configCheckMaxLineBytes = 4096
	// configCheckMaxYAMLNodes 限制 YAML 原始节点数量。
	configCheckMaxYAMLNodes = 20000
	// configCheckMaxYAMLDepth 限制 YAML 嵌套深度。
	configCheckMaxYAMLDepth = 64
	// configCheckMaxAliases 限制 YAML 别名节点数量。
	configCheckMaxAliases = 128
	// configCheckMaxExpandedNodes 限制 YAML 别名展开后的节点规模。
	configCheckMaxExpandedNodes = 50000
	// configCheckMaxProxies 限制代理节点数量。
	configCheckMaxProxies = 1024
	// configCheckMaxGroups 限制策略组数量。
	configCheckMaxGroups = 512
	// configCheckMaxProviders 限制 provider 数量。
	configCheckMaxProviders = 512
	// configCheckMaxRules 限制规则条数。
	configCheckMaxRules = 2048
	// configCheckMaxIssues 限制返回的问题条数。
	configCheckMaxIssues = 100
)

var configYAMLLinePattern = regexp.MustCompile("line ([0-9]+)")

// configCheckRequest 表示配置检查接口的请求体。
type configCheckRequest struct {
	// Format 指定检查格式，仅支持 mihomo 或 rules。
	Format string `json:"format"`
	// Content 为待检查的配置文本。
	Content string `json:"content"`
}

// configCheckIssue 表示单条静态检查问题。
type configCheckIssue struct {
	// Severity 为 error 或 warning。
	Severity string `json:"severity"`
	// Line 为问题所在行号。
	Line int `json:"line"`
	// Message 为不包含原文的提示信息。
	Message string `json:"message"`
}

// configCheckResult 表示配置检查接口的裸响应结构。
type configCheckResult struct {
	// Valid 表示是否存在 error 级别问题。
	Valid bool `json:"valid"`
	// Issues 为按行号排序的问题列表。
	Issues []configCheckIssue `json:"issues"`
	// Truncated 表示问题数量是否超过返回上限。
	Truncated bool `json:"truncated"`
}

// configCheckLimitError 表示输入或解析规模超过硬限制。
type configCheckLimitError struct {
	message string
}

// Error 返回可直接展示的中文限制提示。
func (e *configCheckLimitError) Error() string { return e.message }

// configYAMLSyntaxError 表示 YAML 语法错误及行号。
type configYAMLSyntaxError struct {
	line int
}

// Error 返回不含原文的 YAML 语法错误提示。
func (e *configYAMLSyntaxError) Error() string { return "YAML 语法错误" }

// configCheckState 保存检查过程中的问题列表与截断状态。
type configCheckState struct {
	issues    []configCheckIssue
	truncated bool
}

// newConfigCheckState 创建带非空问题列表的检查状态。
func newConfigCheckState() *configCheckState {
	return &configCheckState{issues: make([]configCheckIssue, 0)}
}

// add 追加一条问题，超过输出上限后仅标记截断。
func (s *configCheckState) add(severity string, line int, message string) {
	if line < 1 {
		line = 1
	}
	if len(s.issues) >= configCheckMaxIssues {
		s.truncated = true
		return
	}
	s.issues = append(s.issues, configCheckIssue{Severity: severity, Line: line, Message: message})
}

// result 按行号稳定排序并计算整体有效性。
func (s *configCheckState) result() configCheckResult {
	sort.SliceStable(s.issues, func(i, j int) bool { return s.issues[i].Line < s.issues[j].Line })
	valid := true
	for _, issue := range s.issues {
		if issue.Severity == "error" {
			valid = false
			break
		}
	}
	return configCheckResult{Valid: valid, Issues: s.issues, Truncated: s.truncated}
}

// configCheck 处理管理域私有的配置静态检查请求。
func (h *Handler) configCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	req, ok := h.decodeConfigCheckRequest(w, gated)
	if !ok {
		return
	}
	result, err := runConfigCheck(req.Format, req.Content)
	if err != nil {
		h.error(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	h.json(w, http.StatusOK, result)
}

// decodeConfigCheckRequest 严格解码 JSON 请求并检查格式与正文大小。
func (h *Handler) decodeConfigCheckRequest(w http.ResponseWriter, r *http.Request) (configCheckRequest, bool) {
	var req configCheckRequest
	if !h.jsonRequest(w, r) {
		return req, false
	}
	controller := http.NewResponseController(w)
	if deadline, ok := r.Context().Deadline(); ok {
		_ = controller.SetReadDeadline(deadline)
	}
	defer controller.SetReadDeadline(time.Time{})
	r.Body = http.MaxBytesReader(w, r.Body, configCheckMaxRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			h.error(w, http.StatusRequestEntityTooLarge, "配置内容超过大小限制")
		} else {
			h.error(w, http.StatusBadRequest, "invalid JSON request")
		}
		return req, false
	}
	if r.Context().Err() != nil {
		h.error(w, http.StatusRequestTimeout, "request cancelled")
		return req, false
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		h.error(w, http.StatusBadRequest, "exactly one JSON document is required")
		return req, false
	}
	if len(req.Content) > configCheckMaxContentBytes {
		h.error(w, http.StatusRequestEntityTooLarge, "配置内容超过大小限制")
		return req, false
	}
	if req.Format != "mihomo" && req.Format != "rules" {
		h.error(w, http.StatusBadRequest, "format must be mihomo or rules")
		return req, false
	}
	return req, true
}

// runConfigCheck 校验通用输入限制并分发到对应格式检查器。
func runConfigCheck(format, content string) (configCheckResult, error) {
	if len(content) > configCheckMaxContentBytes {
		return configCheckResult{}, &configCheckLimitError{message: "配置内容超过大小限制"}
	}
	if err := checkConfigLineLength(content); err != nil {
		return configCheckResult{}, err
	}
	if format == "rules" {
		return checkRulesConfig(content)
	}
	return checkMihomoConfig(content)
}

// checkConfigLineLength 拒绝超过单行字节上限的配置。
func checkConfigLineLength(content string) error {
	for _, line := range strings.Split(content, "\n") {
		if len(strings.TrimSuffix(line, "\r")) > configCheckMaxLineBytes {
			return &configCheckLimitError{message: "单行长度超过限制"}
		}
	}
	return nil
}

// parseConfigYAML 解析单个 YAML 文档并执行节点、深度与别名预算检查。
func parseConfigYAML(content string) (*yaml.Node, error) {
	decoder := yaml.NewDecoder(bytes.NewReader([]byte(content)))
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, &configYAMLSyntaxError{line: extractConfigYAMLLine(err.Error())}
	}
	root := configDocumentRoot(&doc)
	if root != nil {
		if err := validateConfigYAMLBudget(root); err != nil {
			return nil, err
		}
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		line := 1
		if err == nil {
			line = configNodeLine(configDocumentRoot(&extra), 1)
		} else {
			line = extractConfigYAMLLine(err.Error())
		}
		return nil, &configYAMLSyntaxError{line: line}
	}
	return root, nil
}

// configDocumentRoot 从文档节点中取出首个内容节点。
func configDocumentRoot(doc *yaml.Node) *yaml.Node {
	if doc == nil {
		return nil
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil
		}
		return doc.Content[0]
	}
	return doc
}

// extractConfigYAMLLine 从 YAML 错误文本中提取行号，不回显错误原文。
func extractConfigYAMLLine(message string) int {
	match := configYAMLLinePattern.FindStringSubmatch(message)
	if len(match) != 2 {
		return 1
	}
	line := 0
	for _, ch := range match[1] {
		if ch < '0' || ch > '9' {
			return 1
		}
		line = line*10 + int(ch-'0')
		if line > 1<<30 {
			return 1
		}
	}
	if line < 1 {
		return 1
	}
	return line
}

// validateConfigYAMLBudget 迭代检查原始节点规模并限制别名展开总量。
func validateConfigYAMLBudget(root *yaml.Node) error {
	aliases, err := validateConfigYAMLRawBudget(root)
	if err != nil {
		return err
	}
	return validateConfigYAMLAliasBudget(root, aliases)
}

// validateConfigYAMLRawBudget 检查原始节点数、嵌套深度与别名节点数量。
func validateConfigYAMLRawBudget(root *yaml.Node) (int, error) {
	type item struct {
		node  *yaml.Node
		depth int
	}
	stack := []item{{node: root}}
	nodes, aliases := 0, 0
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current.node == nil {
			continue
		}
		nodes++
		if nodes > configCheckMaxYAMLNodes {
			return 0, &configCheckLimitError{message: "YAML 节点数量超过限制"}
		}
		if current.depth > configCheckMaxYAMLDepth {
			return 0, &configCheckLimitError{message: "YAML 嵌套深度超过限制"}
		}
		if current.node.Kind == yaml.AliasNode {
			aliases++
			if aliases > configCheckMaxAliases {
				return 0, &configCheckLimitError{message: "YAML 别名数量超过限制"}
			}
			continue
		}
		for _, child := range current.node.Content {
			stack = append(stack, item{node: child, depth: current.depth + 1})
		}
	}
	return aliases, nil
}

// validateConfigYAMLAliasBudget 限制别名展开后的总节点规模。
func validateConfigYAMLAliasBudget(root *yaml.Node, aliases int) error {
	if aliases == 0 {
		return nil
	}
	total, err := expandedConfigYAMLSize(root, map[*yaml.Node]bool{}, map[*yaml.Node]int{}, 0)
	if err != nil {
		return err
	}
	if total > configCheckMaxExpandedNodes {
		return &configCheckLimitError{message: "YAML 别名展开超过限制"}
	}
	return nil
}

// expandedConfigYAMLSize 估算别名展开后的节点总量并阻止指数级放大。
func expandedConfigYAMLSize(node *yaml.Node, stack map[*yaml.Node]bool, memo map[*yaml.Node]int, depth int) (int, error) {
	if node == nil {
		return 0, nil
	}
	if depth > configCheckMaxYAMLDepth+configCheckMaxAliases {
		return 0, &configCheckLimitError{message: "YAML 别名展开超过限制"}
	}
	if node.Kind == yaml.AliasNode {
		return expandedConfigYAMLAlias(node, stack, memo, depth)
	}
	total := 1
	for _, child := range node.Content {
		size, err := expandedConfigYAMLSize(child, stack, memo, depth+1)
		if err != nil {
			return 0, err
		}
		total += size
		if total > configCheckMaxExpandedNodes {
			return 0, &configCheckLimitError{message: "YAML 别名展开超过限制"}
		}
	}
	return total, nil
}

// expandedConfigYAMLAlias 计算单个别名引用目标并缓存其结果。
func expandedConfigYAMLAlias(node *yaml.Node, stack map[*yaml.Node]bool, memo map[*yaml.Node]int, depth int) (int, error) {
	if node.Alias == nil {
		return 1, nil
	}
	if stack[node.Alias] {
		return 0, &configCheckLimitError{message: "YAML 别名存在循环引用"}
	}
	size, ok := memo[node.Alias]
	if !ok {
		stack[node.Alias] = true
		var err error
		size, err = expandedConfigYAMLSize(node.Alias, stack, memo, depth+1)
		delete(stack, node.Alias)
		if err != nil {
			return 0, err
		}
		if size > configCheckMaxExpandedNodes {
			size = configCheckMaxExpandedNodes + 1
		}
		memo[node.Alias] = size
	}
	if size+1 > configCheckMaxExpandedNodes {
		return 0, &configCheckLimitError{message: "YAML 别名展开超过限制"}
	}
	return size + 1, nil
}

// configNode 解开别名节点链并返回真实节点。
func configNode(node *yaml.Node) *yaml.Node {
	for i := 0; i <= configCheckMaxAliases && node != nil && node.Kind == yaml.AliasNode; i++ {
		node = node.Alias
	}
	return node
}

// configNodeLine 返回节点行号并在缺失时使用回退行号。
func configNodeLine(node *yaml.Node, fallback int) int {
	if node != nil && node.Line > 0 {
		return node.Line
	}
	if fallback > 0 {
		return fallback
	}
	return 1
}

// configMapLookup 在映射节点中查找指定键并返回值节点与键节点。
func configMapLookup(node *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	node = configNode(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode := configNode(node.Content[i])
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode || keyNode.Value != key {
			continue
		}
		return node.Content[i+1], keyNode
	}
	return nil, nil
}

// configScalarString 判断节点是否为字符串标量并返回其值。
func configScalarString(node *yaml.Node) (string, bool) {
	node = configNode(node)
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
		return "", false
	}
	return node.Value, true
}

// configScalarBool 判断节点是否为布尔标量并返回其值。
func configScalarBool(node *yaml.Node) (bool, bool) {
	node = configNode(node)
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
		return false, false
	}
	switch strings.ToLower(node.Value) {
	case "true", "yes", "on":
		return true, true
	case "false", "no", "off":
		return false, true
	}
	return false, false
}

// configNodeMatchesType 检查节点是否符合预期的 YAML 字段类型。
func configNodeMatchesType(node *yaml.Node, expected string) bool {
	node = configNode(node)
	if node == nil {
		return false
	}
	switch expected {
	case "bool":
		_, ok := configScalarBool(node)
		return ok
	case "string":
		_, ok := configScalarString(node)
		return ok
	case "map":
		return node.Kind == yaml.MappingNode
	case "strings":
		return configStringSequence(node)
	}
	return true
}

// configStringSequence 判断节点是否为字符串序列。
func configStringSequence(node *yaml.Node) bool {
	node = configNode(node)
	if node == nil || node.Kind != yaml.SequenceNode {
		return false
	}
	for _, child := range node.Content {
		if _, ok := configScalarString(child); !ok {
			return false
		}
	}
	return true
}

// configTypeMessage 生成不含用户内容的字段类型错误提示。
func configTypeMessage(prefix, field string) string {
	return fmt.Sprintf("%s %s 类型错误", prefix, field)
}
