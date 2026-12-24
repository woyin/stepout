package manager

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// mihomoRef 记录策略组引用及其所在行号。
type mihomoRef struct {
	name string
	line int
}

// mihomoGroup 保存策略组引用关系用于引用与循环检查。
type mihomoGroup struct {
	name string
	line int
	refs []mihomoRef
	uses []mihomoRef
}

// mihomoDefinitions 汇总 Mihomo 配置中已声明的资源名称。
type mihomoDefinitions struct {
	names          map[string]bool
	proxies        map[string]int
	groups         map[string]*mihomoGroup
	extraGroups    []*mihomoGroup
	groupOrder     []string
	proxyProviders map[string]bool
	ruleProviders  map[string]bool
}

var configBuiltinGroupNames = []string{"DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL"}

var configDNSFieldTypes = map[string]string{
	"enable":                  "bool",
	"ipv6":                    "bool",
	"use-hosts":               "bool",
	"use-system-hosts":        "bool",
	"respect-rules":           "bool",
	"prefer-h3":               "bool",
	"listen":                  "string",
	"enhanced-mode":           "string",
	"fake-ip-range":           "string",
	"fake-ip-filter-mode":     "string",
	"cache-algorithm":         "string",
	"nameserver":              "strings",
	"fallback":                "strings",
	"default-nameserver":      "strings",
	"proxy-server-nameserver": "strings",
	"direct-nameserver":       "strings",
	"fake-ip-filter":          "strings",
	"nameserver-policy":       "map",
	"fallback-filter":         "map",
	"hosts":                   "map",
}

// newMihomoDefinitions 创建带内置策略组名称的定义集合。
func newMihomoDefinitions() *mihomoDefinitions {
	defs := &mihomoDefinitions{
		names:          map[string]bool{},
		proxies:        map[string]int{},
		groups:         map[string]*mihomoGroup{},
		proxyProviders: map[string]bool{},
		ruleProviders:  map[string]bool{},
	}
	for _, name := range configBuiltinGroupNames {
		defs.names[name] = true
	}
	return defs
}

// checkMihomoConfig 执行 Mihomo/Clash YAML 的结构、引用与规则检查。
func checkMihomoConfig(content string) (configCheckResult, error) {
	root, err := parseConfigYAML(content)
	if err != nil {
		if syntax, ok := err.(*configYAMLSyntaxError); ok {
			st := newConfigCheckState()
			st.add("error", syntax.line, "YAML 语法错误")
			return st.result(), nil
		}
		return configCheckResult{}, err
	}
	st := newConfigCheckState()
	if root == nil {
		st.add("error", 1, "配置根节点必须为映射")
		return st.result(), nil
	}
	root = configNode(root)
	if root == nil || root.Kind != yaml.MappingNode {
		st.add("error", configNodeLine(root, 1), "配置根节点必须为映射")
		return st.result(), nil
	}
	checkMihomoDNS(st, root)
	defs, err := collectMihomoDefinitions(st, root)
	if err != nil {
		return configCheckResult{}, err
	}
	checkMihomoRefs(st, defs)
	if rulesNode, _ := configMapLookup(root, "rules"); rulesNode != nil {
		scope := &configRuleScope{names: defs.names, ruleProviders: defs.ruleProviders, validateNames: true, validateRuleSets: true}
		if err := checkRulesNode(st, rulesNode, scope); err != nil {
			return configCheckResult{}, err
		}
	}
	return st.result(), nil
}

// checkMihomoDNS 检查 dns 映射中常见字段的类型是否正确。
func checkMihomoDNS(st *configCheckState, root *yaml.Node) {
	node, keyNode := configMapLookup(root, "dns")
	if node == nil {
		return
	}
	mapping := configNode(node)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		st.add("error", configNodeLine(node, configNodeLine(keyNode, 1)), "dns 必须为映射")
		return
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key := configNode(mapping.Content[i])
		name, ok := configScalarString(key)
		if !ok {
			continue
		}
		expected, known := configDNSFieldTypes[name]
		if !known || configNodeMatchesType(mapping.Content[i+1], expected) {
			continue
		}
		st.add("error", configNodeLine(key, mapping.Line), configTypeMessage("DNS 字段", name))
	}
}

// collectMihomoDefinitions 收集代理、provider 与策略组声明。
func collectMihomoDefinitions(st *configCheckState, root *yaml.Node) (*mihomoDefinitions, error) {
	defs := newMihomoDefinitions()
	if err := collectMihomoProxies(st, root, defs); err != nil {
		return nil, err
	}
	if err := collectMihomoProviders(st, root, defs); err != nil {
		return nil, err
	}
	if err := collectMihomoGroups(st, root, defs); err != nil {
		return nil, err
	}
	return defs, nil
}

// collectMihomoProxies 校验代理列表结构并记录代理名称。
func collectMihomoProxies(st *configCheckState, root *yaml.Node, defs *mihomoDefinitions) error {
	node, keyNode := configMapLookup(root, "proxies")
	if node == nil {
		return nil
	}
	seq := configNode(node)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		st.add("error", configNodeLine(node, configNodeLine(keyNode, 1)), "proxies 必须为序列")
		return nil
	}
	if len(seq.Content) > configCheckMaxProxies {
		return &configCheckLimitError{message: "代理节点数量超过限制"}
	}
	for _, raw := range seq.Content {
		collectMihomoProxyEntry(st, raw, seq.Line, defs)
	}
	return nil
}

// collectMihomoProxyEntry 校验单个代理条目并记录其名称。
func collectMihomoProxyEntry(st *configCheckState, raw *yaml.Node, fallbackLine int, defs *mihomoDefinitions) {
	item := configNode(raw)
	if item == nil || item.Kind != yaml.MappingNode {
		st.add("error", configNodeLine(item, fallbackLine), "代理条目必须为映射")
		return
	}
	nameNode, _ := configMapLookup(item, "name")
	name, ok := configScalarString(nameNode)
	line := configNodeLine(nameNode, item.Line)
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		st.add("error", line, "代理缺少有效名称")
		return
	}
	if defs.names[name] {
		st.add("error", line, "代理名称重复")
		return
	}
	defs.names[name] = true
	defs.proxies[name] = line
}

// collectMihomoProviders 收集代理 provider 与规则 provider 名称。
func collectMihomoProviders(st *configCheckState, root *yaml.Node, defs *mihomoDefinitions) error {
	if err := collectMihomoProviderMapping(st, root, "proxy-providers", defs.proxyProviders, defs.names); err != nil {
		return err
	}
	return collectMihomoProviderMapping(st, root, "rule-providers", defs.ruleProviders, nil)
}

// collectMihomoProviderMapping 校验 provider 映射结构并记录名称。
func collectMihomoProviderMapping(st *configCheckState, root *yaml.Node, field string, out map[string]bool, names map[string]bool) error {
	node, keyNode := configMapLookup(root, field)
	if node == nil {
		return nil
	}
	mapping := configNode(node)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		st.add("error", configNodeLine(node, configNodeLine(keyNode, 1)), field+" 必须为映射")
		return nil
	}
	if len(mapping.Content)/2 > configCheckMaxProviders {
		return &configCheckLimitError{message: "provider 数量超过限制"}
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		collectMihomoProviderEntry(st, mapping, i, out, names)
	}
	return nil
}

// collectMihomoProviderEntry 校验单个 provider 条目并记录其名称。
func collectMihomoProviderEntry(st *configCheckState, mapping *yaml.Node, index int, out map[string]bool, names map[string]bool) {
	key := configNode(mapping.Content[index])
	value := configNode(mapping.Content[index+1])
	line := configNodeLine(key, mapping.Line)
	name, ok := configScalarString(key)
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		st.add("error", line, "provider 名称无效")
		return
	}
	if value == nil || value.Kind != yaml.MappingNode {
		st.add("error", configNodeLine(value, line), "provider 定义必须为映射")
	}
	if out[name] {
		st.add("error", line, "provider 名称重复")
		return
	}
	out[name] = true
	if names == nil {
		return
	}
	if names[name] {
		st.add("error", line, "provider 名称重复")
		return
	}
	names[name] = true
}

// collectMihomoGroups 校验策略组列表并收集引用关系。
func collectMihomoGroups(st *configCheckState, root *yaml.Node, defs *mihomoDefinitions) error {
	node, keyNode := configMapLookup(root, "proxy-groups")
	if node == nil {
		return nil
	}
	seq := configNode(node)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		st.add("error", configNodeLine(node, configNodeLine(keyNode, 1)), "proxy-groups 必须为序列")
		return nil
	}
	if len(seq.Content) > configCheckMaxGroups {
		return &configCheckLimitError{message: "策略组数量超过限制"}
	}
	for _, raw := range seq.Content {
		collectMihomoGroup(st, raw, seq.Line, defs)
	}
	return nil
}

// collectMihomoGroup 校验单个策略组并记录其名称、引用与空组问题。
func collectMihomoGroup(st *configCheckState, raw *yaml.Node, fallbackLine int, defs *mihomoDefinitions) {
	item := configNode(raw)
	if item == nil || item.Kind != yaml.MappingNode {
		st.add("error", configNodeLine(item, fallbackLine), "策略组条目必须为映射")
		return
	}
	nameNode, _ := configMapLookup(item, "name")
	name, ok := configScalarString(nameNode)
	line := configNodeLine(nameNode, item.Line)
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		st.add("error", line, "策略组缺少有效名称")
		return
	}
	duplicate := defs.names[name]
	if duplicate {
		st.add("error", line, "策略组名称重复")
	} else {
		defs.names[name] = true
	}
	group := &mihomoGroup{name: name, line: line}
	group.refs = readConfigStringList(st, item, "proxies", "策略组 proxies 必须为字符串列表", line)
	group.uses = readConfigStringList(st, item, "use", "策略组 use 必须为字符串列表", line)
	includeAll := configGroupIncludeAll(st, item, line)
	if len(group.refs) == 0 && len(group.uses) == 0 && !includeAll {
		st.add("error", line, "策略组为空")
	}
	if !duplicate {
		defs.groups[name] = group
		defs.groupOrder = append(defs.groupOrder, name)
	} else {
		defs.extraGroups = append(defs.extraGroups, group)
	}
}

// readConfigStringList 读取策略组内的字符串引用列表并报告类型错误。
func readConfigStringList(st *configCheckState, item *yaml.Node, field, message string, line int) []mihomoRef {
	node, _ := configMapLookup(item, field)
	if node == nil {
		return nil
	}
	seq := configNode(node)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		st.add("error", configNodeLine(node, line), message)
		return nil
	}
	refs := make([]mihomoRef, 0, len(seq.Content))
	for _, raw := range seq.Content {
		value, ok := configScalarString(raw)
		value = strings.TrimSpace(value)
		if !ok || value == "" {
			st.add("error", configNodeLine(raw, line), message)
			continue
		}
		refs = append(refs, mihomoRef{name: value, line: configNodeLine(raw, line)})
	}
	return refs
}

// configGroupIncludeAll 判断策略组是否通过包含全部节点避免空组。
func configGroupIncludeAll(st *configCheckState, item *yaml.Node, line int) bool {
	include := false
	for _, field := range []string{"include-all", "include-all-proxies", "include-all-providers"} {
		node, keyNode := configMapLookup(item, field)
		if node == nil {
			continue
		}
		value, ok := configScalarBool(node)
		if !ok {
			st.add("error", configNodeLine(keyNode, line), configTypeMessage("策略组字段", field))
			continue
		}
		if value {
			include = true
		}
	}
	return include
}

// checkMihomoRefs 校验策略组引用、provider 引用并检测循环引用。
func checkMihomoRefs(st *configCheckState, defs *mihomoDefinitions) {
	for _, name := range defs.groupOrder {
		checkMihomoGroupRefs(st, defs, defs.groups[name])
	}
	for _, group := range defs.extraGroups {
		checkMihomoGroupRefs(st, defs, group)
	}
	checkMihomoCycles(st, defs)
}

// checkMihomoGroupRefs 校验单个策略组的节点与 provider 引用。
func checkMihomoGroupRefs(st *configCheckState, defs *mihomoDefinitions, group *mihomoGroup) {
	for _, ref := range group.refs {
		if !defs.names[ref.name] {
			st.add("error", ref.line, "策略组引用了未定义的节点或策略组")
		}
	}
	for _, ref := range group.uses {
		if !defs.proxyProviders[ref.name] {
			st.add("error", ref.line, "策略组引用了未定义的 provider")
		}
	}
}

// checkMihomoCycles 遍历策略组引用图并标记循环引用。
func checkMihomoCycles(st *configCheckState, defs *mihomoDefinitions) {
	state := make(map[string]int, len(defs.groups))
	for _, name := range defs.groupOrder {
		if state[name] == 0 {
			checkMihomoCycleDFS(st, defs, name, state)
		}
	}
}

// checkMihomoCycleDFS 深度遍历策略组图并在回边处报告循环引用。
func checkMihomoCycleDFS(st *configCheckState, defs *mihomoDefinitions, name string, state map[string]int) {
	state[name] = 1
	group := defs.groups[name]
	for _, ref := range group.refs {
		if _, isGroup := defs.groups[ref.name]; !isGroup {
			continue
		}
		if state[ref.name] == 1 {
			st.add("error", ref.line, "策略组存在循环引用")
			continue
		}
		if state[ref.name] == 0 {
			checkMihomoCycleDFS(st, defs, ref.name, state)
		}
	}
	state[name] = 2
}
