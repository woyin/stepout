package manager

import (
	"net"
	"strings"

	"gopkg.in/yaml.v3"
)

// configRuleScope 保存规则目标与规则集引用校验上下文。
type configRuleScope struct {
	names            map[string]bool
	ruleProviders    map[string]bool
	validateNames    bool
	validateRuleSets bool
}

// configParsedRule 表示解析后的单条规则字段。
type configParsedRule struct {
	line    int
	typ     string
	payload string
	target  string
	options string
}

// configRuleCondition 记录相同匹配条件的首条规则目标。
type configRuleCondition struct {
	target string
	line   int
}

// checkRulesConfig 检查逐行或 YAML 规则文本并返回问题列表。
func checkRulesConfig(content string) (configCheckResult, error) {
	st := newConfigCheckState()
	scope := &configRuleScope{}
	if configLooksLikeYAMLRules(content) {
		root, err := parseConfigYAML(content)
		if err != nil {
			if syntax, ok := err.(*configYAMLSyntaxError); ok {
				st.add("error", syntax.line, "YAML 语法错误")
				return st.result(), nil
			}
			return configCheckResult{}, err
		}
		if err := checkRulesYAMLRoot(st, root, scope); err != nil {
			return configCheckResult{}, err
		}
		return st.result(), nil
	}
	if err := checkRulesLines(st, content, scope); err != nil {
		return configCheckResult{}, err
	}
	return st.result(), nil
}

// configLooksLikeYAMLRules 判断首条有效内容是否呈 YAML 规则结构。
func configLooksLikeYAMLRules(content string) bool {
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return configRuleYAMLStart(line)
	}
	return false
}

// configRuleYAMLStart 判断单行是否以 YAML 列表或映射开头。
func configRuleYAMLStart(line string) bool {
	if line == "-" || strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "[") {
		return true
	}
	return strings.HasPrefix(line, "{") || strings.HasPrefix(line, "rules:") || strings.HasPrefix(line, "---")
}

// checkRulesYAMLRoot 处理 YAML 规则列表或包含 rules 的映射文档。
func checkRulesYAMLRoot(st *configCheckState, root *yaml.Node, scope *configRuleScope) error {
	root = configNode(root)
	if root == nil {
		return nil
	}
	switch root.Kind {
	case yaml.SequenceNode:
		return checkRulesNode(st, root, scope)
	case yaml.MappingNode:
		node, _ := configMapLookup(root, "rules")
		if node == nil {
			st.add("error", configNodeLine(root, 1), "缺少 rules 列表")
			return nil
		}
		return checkRulesNode(st, node, scope)
	default:
		st.add("error", configNodeLine(root, 1), "rules 必须为序列")
		return nil
	}
}

// checkRulesNode 校验 YAML 规则序列中的每个字符串条目。
func checkRulesNode(st *configCheckState, node *yaml.Node, scope *configRuleScope) error {
	seq := configNode(node)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		st.add("error", configNodeLine(node, 1), "rules 必须为序列")
		return nil
	}
	if len(seq.Content) > configCheckMaxRules {
		return &configCheckLimitError{message: "规则数量超过限制"}
	}
	rules := make([]configParsedRule, 0, len(seq.Content))
	for _, raw := range seq.Content {
		item := configNode(raw)
		if item == nil || item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
			st.add("error", configNodeLine(item, seq.Line), "规则条目必须为字符串")
			continue
		}
		if err := appendConfigRulesText(st, item.Value, configNodeLine(item, seq.Line), scope, &rules); err != nil {
			return err
		}
	}
	checkRulesList(st, rules, scope)
	return nil
}

// appendConfigRulesText 按行解析规则文本并追加到规则切片。
func appendConfigRulesText(st *configCheckState, text string, startLine int, scope *configRuleScope, rules *[]configParsedRule) error {
	for offset, raw := range strings.Split(text, "\n") {
		lineNo := startLine + offset
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(*rules) >= configCheckMaxRules {
			return &configCheckLimitError{message: "规则数量超过限制"}
		}
		rule, ok := parseConfigRule(line, lineNo)
		if !ok {
			st.add("error", lineNo, "规则语法无效")
			continue
		}
		*rules = append(*rules, rule)
	}
	return nil
}

// checkRulesLines 按行解析纯文本规则并执行重复与冲突检查。
func checkRulesLines(st *configCheckState, content string, scope *configRuleScope) error {
	rules := make([]configParsedRule, 0)
	for index, raw := range strings.Split(content, "\n") {
		lineNo := index + 1
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(rules) >= configCheckMaxRules {
			return &configCheckLimitError{message: "规则数量超过限制"}
		}
		rule, ok := parseConfigRule(line, lineNo)
		if !ok {
			st.add("error", lineNo, "规则语法无效")
			continue
		}
		rules = append(rules, rule)
	}
	checkRulesList(st, rules, scope)
	return nil
}

// parseConfigRule 将单行规则拆分为类型、载荷、目标与附加选项。
func parseConfigRule(text string, line int) (configParsedRule, bool) {
	fields, ok := splitConfigRuleFields(text)
	if !ok {
		return configParsedRule{}, false
	}
	return buildConfigRule(fields, line)
}

// buildConfigRule 根据拆分后的字段构造规则结构。
func buildConfigRule(fields []string, line int) (configParsedRule, bool) {
	if len(fields) < 2 {
		return configParsedRule{}, false
	}
	typ := strings.ToUpper(strings.TrimSpace(fields[0]))
	if typ == "" {
		return configParsedRule{}, false
	}
	if typ == "MATCH" || typ == "FINAL" {
		return buildConfigCatchAllRule(fields, line, typ)
	}
	if len(fields) < 3 {
		return configParsedRule{}, false
	}
	if fields[1] == "" || fields[2] == "" {
		return configParsedRule{}, false
	}
	options := ""
	if len(fields) > 3 {
		options = strings.Join(fields[3:], ",")
	}
	return configParsedRule{line: line, typ: typ, payload: fields[1], target: fields[2], options: options}, true
}

// buildConfigCatchAllRule 构造 MATCH 或 FINAL 兜底规则。
func buildConfigCatchAllRule(fields []string, line int, typ string) (configParsedRule, bool) {
	if len(fields) != 2 || fields[1] == "" {
		return configParsedRule{}, false
	}
	return configParsedRule{line: line, typ: typ, target: fields[1]}, true
}

// splitConfigRuleFields 按括号深度拆分逗号分隔规则字段。
func splitConfigRuleFields(text string) ([]string, bool) {
	parts := make([]string, 0, 3)
	depth, start := 0, 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return nil, false
			}
			depth--
		case ',':
			if depth == 0 {
				part := strings.TrimSpace(text[start:i])
				if part == "" {
					return nil, false
				}
				parts = append(parts, part)
				start = i + 1
			}
		}
	}
	if depth != 0 {
		return nil, false
	}
	last := strings.TrimSpace(text[start:])
	if last == "" {
		return nil, false
	}
	parts = append(parts, last)
	return parts, true
}

// checkRulesList 检查规则语义、重复、冲突与 MATCH 遮挡。
func checkRulesList(st *configCheckState, rules []configParsedRule, scope *configRuleScope) {
	conditions := make(map[string]configRuleCondition, len(rules))
	matchSeen := false
	for _, rule := range rules {
		if matchSeen {
			st.add("warning", rule.line, "MATCH 之后的规则不可达")
		}
		checkRuleSemantics(st, rule, scope)
		checkRuleDuplicate(st, rule, conditions)
		if rule.typ == "MATCH" || rule.typ == "FINAL" {
			matchSeen = true
		}
	}
}

// checkRuleDuplicate 记录同条件规则并报告重复或目标冲突。
func checkRuleDuplicate(st *configCheckState, rule configParsedRule, conditions map[string]configRuleCondition) {
	key := configRuleConditionKey(rule)
	previous, exists := conditions[key]
	if !exists {
		conditions[key] = configRuleCondition{target: rule.target, line: rule.line}
		return
	}
	if previous.target == rule.target {
		st.add("warning", rule.line, "规则重复")
		return
	}
	st.add("warning", rule.line, "规则冲突")
}

// checkRuleSemantics 校验规则集引用、CIDR 与目标策略引用。
func checkRuleSemantics(st *configCheckState, rule configParsedRule, scope *configRuleScope) {
	if rule.typ == "RULE-SET" && scope.validateRuleSets {
		if !scope.ruleProviders[rule.payload] {
			st.add("error", rule.line, "RULE-SET 引用了未定义的规则集")
		}
	}
	if requireV6, ok := configCIDRFamily(rule.typ); ok {
		if message := validateConfigCIDR(requireV6, rule.payload); message != "" {
			st.add("error", rule.line, message)
		}
	}
	if scope.validateNames && !scope.names[rule.target] {
		st.add("error", rule.line, "规则引用了未定义的策略组或节点")
	}
}

// configCIDRFamily 判断规则类型是否属于 CIDR 并返回是否要求 IPv6。
func configCIDRFamily(typ string) (bool, bool) {
	if !strings.Contains(typ, "IP-CIDR") {
		return false, false
	}
	return strings.HasSuffix(typ, "6"), true
}

// validateConfigCIDR 校验 CIDR 语法及地址族是否匹配规则类型。
func validateConfigCIDR(requireV6 bool, payload string) string {
	_, network, err := net.ParseCIDR(payload)
	if err != nil {
		return "CIDR 格式无效"
	}
	isV4 := network.IP.To4() != nil
	if requireV6 && isV4 {
		return "CIDR 地址族与规则类型不匹配"
	}
	if !requireV6 && !isV4 {
		return "CIDR 地址族与规则类型不匹配"
	}
	return ""
}

// configRuleConditionKey 生成用于重复与冲突判断的条件键。
func configRuleConditionKey(rule configParsedRule) string {
	payload := strings.TrimSpace(rule.payload)
	if strings.HasPrefix(rule.typ, "DOMAIN") || rule.typ == "GEOSITE" || rule.typ == "RULE-SET" {
		payload = strings.ToLower(payload)
	}
	return rule.typ + "\x00" + payload
}
