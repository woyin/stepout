package profile

import (
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

// surgeFieldSpecs 定义 Surge 目标下各协议允许的节点字段，未列出的字段会被明确拒绝。
var surgeFieldSpecs = map[string]string{
	"ss":        "name type server port cipher password udp tfo",
	"http":      "name type server port username password tls servername sni skip-cert-verify tfo",
	"socks5":    "name type server port username password tls servername sni skip-cert-verify udp tfo",
	"trojan":    "name type server port password tls servername sni skip-cert-verify udp tfo network ws-opts reality-opts alpn client-fingerprint",
	"vmess":     "name type server port uuid cipher alterId tls servername sni skip-cert-verify udp tfo network ws-opts grpc-opts reality-opts alpn client-fingerprint",
	"vless":     "name type server port uuid flow packet-encoding tls servername sni skip-cert-verify udp tfo network ws-opts grpc-opts reality-opts alpn client-fingerprint",
	"hysteria2": "name type server port password tls servername sni skip-cert-verify obfs obfs-password up down",
	"tuic":      "name type server port uuid password tls servername sni skip-cert-verify alpn udp-relay-mode",
	"anytls":    "name type server port password tls servername sni skip-cert-verify udp tfo network reality-opts alpn client-fingerprint packet-encoding",
}

// surgeRequiredFields 定义各协议必须非空提供的凭据字段。
var surgeRequiredFields = map[string][]string{
	"ss":        {"cipher", "password"},
	"trojan":    {"password"},
	"hysteria2": {"password"},
	"anytls":    {"password"},
	"vmess":     {"uuid"},
	"vless":     {"uuid"},
	"tuic":      {"uuid", "password"},
}

// surgeMandatoryTLS 列出默认强制 TLS 的协议。
var surgeMandatoryTLS = map[string]bool{"trojan": true, "hysteria2": true, "anytls": true, "tuic": true}

// surgeTypeNames 保存 Surge 中与内部协议名不同的目标类型名。
var surgeTypeNames = map[string]string{"tuic": "tuic-v5"}

// surgeVMessCiphers 保存 VMess 加密方式到 Surge 参数的允许映射。
var surgeVMessCiphers = map[string]string{
	"auto":                   "auto",
	"aes-128-gcm":            "aes-128-gcm",
	"chacha20-poly1305":      "chacha20-poly1305",
	"chacha20-ietf-poly1305": "chacha20-poly1305",
	"none":                   "none",
}

// surgeTLSOptions 列出存在时必须启用 TLS 的字段。
var surgeTLSOptions = []string{"sni", "servername", "skip-cert-verify", "alpn", "client-fingerprint", "reality-opts"}

// surgeBoolFields 列出必须为布尔值的字段。
var surgeBoolFields = []string{"tls", "skip-cert-verify", "udp", "tfo"}

// surgeStringFields 列出必须为字符串的字段。
var surgeStringFields = []string{"password", "uuid", "username", "cipher", "sni", "servername", "network", "flow", "client-fingerprint", "obfs", "obfs-password", "udp-relay-mode", "packet-encoding"}

// surgeAllowed 由字段说明构建出的协议允许字段集合。
var surgeAllowed = buildSurgeAllowed()

// surgeBuilders 将协议名映射到对应的参数生成函数。
var surgeBuilders = map[string]func(subscription.Node) ([]string, error){
	"ss":        surgeSSParams,
	"http":      surgeHTTPParams,
	"socks5":    surgeSOCKS5Params,
	"trojan":    surgeTrojanParams,
	"vmess":     surgeVMessParams,
	"vless":     surgeVLESSParams,
	"hysteria2": surgeHY2Params,
	"tuic":      surgeTUICParams,
	"anytls":    surgeAnyTLSParams,
}

// buildSurgeAllowed 将字段说明字符串展开为便于查询的集合映射。
func buildSurgeAllowed() map[string]map[string]bool {
	out := make(map[string]map[string]bool, len(surgeFieldSpecs))
	for protocol, spec := range surgeFieldSpecs {
		set := map[string]bool{}
		for _, key := range strings.Fields(spec) {
			set[key] = true
		}
		out[protocol] = set
	}
	return out
}

// surgeIdentity 保存解析并校验后的节点基础身份信息。
type surgeIdentity struct {
	name   string
	typ    string
	server string
	port   int
}

// writeSurge 将节点流式写入含 [Proxy] 的 Surge 配置，并支持模板替换该段落。
func writeSurge(w io.Writer, nodes []subscription.Node, template string) error {
	if err := checkDuplicateNames(nodes); err != nil {
		return err
	}
	if strings.TrimSpace(template) == "" {
		return writeDefaultSurge(w, nodes)
	}
	prefix, suffix, err := prepareSurgeTemplate(template)
	if err != nil {
		return err
	}
	if err := writeText(w, prefix); err != nil {
		return err
	}
	if err := writeText(w, "[Proxy]\n"); err != nil {
		return err
	}
	if err := streamSurgeProxies(w, nodes); err != nil {
		return err
	}
	return writeText(w, suffix)
}

// writeDefaultSurge 在空模板时输出包含通用段落、代理和策略组的完整 Surge 配置。
func writeDefaultSurge(w io.Writer, nodes []subscription.Node) error {
	if err := writeText(w, "[General]\nloglevel = notify\n\n[Proxy]\n"); err != nil {
		return err
	}
	if err := streamSurgeProxies(w, nodes); err != nil {
		return err
	}
	if err := writeText(w, "\n[Proxy Group]\nPROXY = select, AUTO, DIRECT\nAUTO = url-test, "); err != nil {
		return err
	}
	if err := streamSurgeNames(w, nodes); err != nil {
		return err
	}
	return writeText(w, ", url=http://www.gstatic.com/generate_204, interval=300, tolerance=50\n\n[Rule]\nGEOIP,CN,DIRECT\nFINAL,PROXY\n")
}

// prepareSurgeTemplate 校验模板大小并切分 [Proxy] 前后需要保留的原文。
func prepareSurgeTemplate(template string) (string, string, error) {
	if len(template) > maxTemplateBytes {
		return "", "", errors.New("template exceeds 8 MiB")
	}
	prefix, suffix, found, err := splitSurgeTemplate(template)
	if err != nil {
		return "", "", err
	}
	if !found {
		return ensureTrailingNewline(template), "", nil
	}
	return prefix, suffix, nil
}

// surgeScanState 保存 Surge 模板扫描过程中的段落边界和尾随注释位置。
type surgeScanState struct {
	start  int
	end    int
	suffix int
	found  bool
	ended  bool
}

// consume 处理一行模板文本并更新扫描状态。
func (s *surgeScanState) consume(line string, offset, next int) error {
	if isSurgeProxyHeader(line) {
		return s.startProxy(offset, next)
	}
	if s.found && !s.ended {
		return s.consumeBody(line, offset, next)
	}
	return nil
}

// startProxy 标记 [Proxy] 段落起点并拒绝重复段落头。
func (s *surgeScanState) startProxy(offset, next int) error {
	if s.found {
		return errors.New("template contains multiple [Proxy] sections")
	}
	s.found = true
	s.start = offset
	s.end = next
	s.suffix = -1
	return nil
}

// consumeBody 扫描 [Proxy] 段落正文并保留段落尾部空行与注释。
func (s *surgeScanState) consumeBody(line string, offset, next int) error {
	if isSurgeSectionHeader(line) {
		if s.suffix >= 0 {
			s.end = s.suffix
		} else {
			s.end = offset
		}
		s.ended = true
		return nil
	}
	if isSurgeTriviaLine(line) {
		if s.suffix < 0 {
			s.suffix = offset
		}
		return nil
	}
	s.suffix = -1
	s.end = next
	return nil
}

// splitSurgeTemplate 定位唯一 [Proxy] 段落并返回其前后原文。
func splitSurgeTemplate(template string) (string, string, bool, error) {
	state := surgeScanState{end: len(template), suffix: -1}
	offset := 0
	for offset < len(template) {
		lineEnd, next := nextLineBounds(template, offset)
		line := strings.TrimSpace(strings.TrimSuffix(template[offset:lineEnd], "\r"))
		if err := state.consume(line, offset, next); err != nil {
			return "", "", false, err
		}
		offset = next
	}
	if !state.found {
		return "", template, false, nil
	}
	return template[:state.start], template[state.end:], true, nil
}

// isSurgeTriviaLine 判断 Surge 模板行是否为空白或注释。
func isSurgeTriviaLine(line string) bool {
	if line == "" {
		return true
	}
	return strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//")
}

// isSurgeProxyHeader 判断去空白后的行是否为 [Proxy] 段落头。
func isSurgeProxyHeader(line string) bool {
	return strings.EqualFold(line, "[Proxy]")
}

// isSurgeSectionHeader 判断去空白后的行是否为 Surge 段落头。
func isSurgeSectionHeader(line string) bool {
	return len(line) > 2 && line[0] == '[' && line[len(line)-1] == ']'
}

// streamSurgeNames 按逗号分隔流式写出节点名，用于自动生成的策略组。
func streamSurgeNames(w io.Writer, nodes []subscription.Node) error {
	for index, node := range nodes {
		name, ok := node["name"].(string)
		if !ok || name == "" {
			return errors.New("invalid node name")
		}
		if index > 0 {
			if err := writeText(w, ", "); err != nil {
				return err
			}
		}
		if err := writeText(w, name); err != nil {
			return err
		}
	}
	return nil
}

// streamSurgeProxies 逐节点生成 Surge 代理行并立即写入输出。
func streamSurgeProxies(w io.Writer, nodes []subscription.Node) error {
	for index, node := range nodes {
		line, err := surgeLine(node)
		if err != nil {
			return fmt.Errorf("node %d (%s): %w", index+1, clashNodeLabel(node), err)
		}
		if err := writeText(w, line+"\n"); err != nil {
			return err
		}
	}
	return nil
}

// surgeLine 校验单个节点并拼出完整的 Surge 代理配置行。
func surgeLine(node subscription.Node) (string, error) {
	id, err := parseSurgeIdentity(node)
	if err != nil {
		return "", err
	}
	if err := validateSurgeFields(node, id.typ); err != nil {
		return "", err
	}
	if err := validateSurgeTypes(node); err != nil {
		return "", err
	}
	if err := validateSurgeRequired(node, id.typ); err != nil {
		return "", err
	}
	params, err := surgeParams(node, id.typ)
	if err != nil {
		return "", err
	}
	fields := make([]string, 0, len(params)+3)
	fields = append(fields, surgeTypeName(id.typ), id.server, strconv.Itoa(id.port))
	fields = append(fields, params...)
	return id.name + " = " + strings.Join(fields, ", "), nil
}

// parseSurgeIdentity 校验并解析节点名称、协议、服务器和端口。
func parseSurgeIdentity(node subscription.Node) (surgeIdentity, error) {
	name, err := parseSurgeName(node)
	if err != nil {
		return surgeIdentity{}, err
	}
	typ, err := parseSurgeType(node)
	if err != nil {
		return surgeIdentity{}, err
	}
	server, port, err := parseSurgeServerPort(node)
	if err != nil {
		return surgeIdentity{}, err
	}
	return surgeIdentity{name: name, typ: typ, server: server, port: port}, nil
}

// parseSurgeName 校验节点名称长度、控制字符和 Surge 分隔符限制。
func parseSurgeName(node subscription.Node) (string, error) {
	name, ok := node["name"].(string)
	if !ok || name == "" {
		return "", errors.New("node name must contain 1–512 bytes without control lines")
	}
	if len(name) > 512 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("node name must contain 1–512 bytes without control lines")
	}
	if strings.ContainsAny(name, "=,[]#;") || strings.TrimSpace(name) != name {
		return "", errors.New("node name contains unsupported Surge delimiters")
	}
	return name, nil
}

// parseSurgeType 校验并规范化协议类型字符串。
func parseSurgeType(node subscription.Node) (string, error) {
	raw, ok := node["type"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", errors.New("node requires string field type")
	}
	return strings.ToLower(strings.TrimSpace(raw)), nil
}

// parseSurgeServerPort 校验服务器字符和端口范围。
func parseSurgeServerPort(node subscription.Node) (string, int, error) {
	server, ok := node["server"].(string)
	if !ok || server == "" || strings.ContainsAny(server, "\r\n\t /\x00,;#\"\\") {
		return "", 0, errors.New("invalid node server")
	}
	port, err := surgeInteger(node["port"])
	if err != nil || port < 1 || port > 65535 {
		return "", 0, errors.New("invalid node port")
	}
	return server, port, nil
}

// validateSurgeFields 按协议允许字段集合检查节点，遇到未知字段即失败。
func validateSurgeFields(node subscription.Node, typ string) error {
	allowed, ok := surgeAllowed[typ]
	if !ok {
		return fmt.Errorf("unsupported Surge protocol %q", typ)
	}
	unknown := []string{}
	for key := range node {
		if !allowed[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fmt.Errorf("unsupported field %s", strings.Join(unknown, ", "))
}

// validateSurgeTypes 校验布尔字段和字符串字段的基础类型。
func validateSurgeTypes(node subscription.Node) error {
	if err := validateSurgeBoolFields(node); err != nil {
		return err
	}
	return validateSurgeStringFields(node)
}

// validateSurgeBoolFields 检查布尔字段类型是否合法。
func validateSurgeBoolFields(node subscription.Node) error {
	for _, key := range surgeBoolFields {
		if value, ok := node[key]; ok {
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s must be boolean", key)
			}
		}
	}
	return nil
}

// validateSurgeStringFields 检查字符串字段类型是否合法。
func validateSurgeStringFields(node subscription.Node) error {
	for _, key := range surgeStringFields {
		if value, ok := node[key]; ok {
			if _, ok := value.(string); !ok {
				return fmt.Errorf("%s must be string", key)
			}
		}
	}
	return nil
}

// validateSurgeRequired 检查协议要求的凭据字段是否非空。
func validateSurgeRequired(node subscription.Node, typ string) error {
	for _, key := range surgeRequiredFields[typ] {
		if value, ok := node[key].(string); !ok || value == "" {
			return fmt.Errorf("%s requires %s", typ, key)
		}
	}
	return nil
}

// surgeParams 按协议查找并执行对应的参数生成函数。
func surgeParams(node subscription.Node, typ string) ([]string, error) {
	build, ok := surgeBuilders[typ]
	if !ok {
		return nil, fmt.Errorf("unsupported Surge protocol %q", typ)
	}
	return build(node)
}

// surgeTypeName 返回协议在 Surge 配置中使用的类型名。
func surgeTypeName(typ string) string {
	if mapped, ok := surgeTypeNames[typ]; ok {
		return mapped
	}
	return typ
}

// surgeText 将任意字段值转换为文本，nil 返回空串。
func surgeText(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

// surgeInteger 将整数或数字字符串转换为 int，拒绝小数和溢出值。
func surgeInteger(value any) (int, error) {
	switch number := value.(type) {
	case int:
		return number, nil
	case int64:
		return int(number), nil
	case float64:
		if number != math.Trunc(number) {
			return 0, errors.New("integer required")
		}
		return int(number), nil
	case uint64:
		if number > uint64(^uint(0)>>1) {
			return 0, errors.New("number out of range")
		}
		return int(number), nil
	default:
		return strconv.Atoi(surgeText(value))
	}
}

// surgeQuote 校验并必要时引用 Surge 参数值，阻止换行注入和逗号破坏。
func surgeQuote(value string) (string, error) {
	if strings.ContainsAny(value, "\r\n\x00") {
		return "", errors.New("target text cannot contain control characters")
	}
	if value == "" || strings.ContainsAny(value, ", \t#;") {
		if strings.ContainsAny(value, "\"\\") {
			return "", errors.New("quoted value cannot contain quote or backslash")
		}
		return "\"" + value + "\"", nil
	}
	return value, nil
}

// surgeKeyValue 生成经过转义校验的 key=value 参数。
func surgeKeyValue(key, value string) (string, error) {
	quoted, err := surgeQuote(value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}
	return key + "=" + quoted, nil
}

// surgeBoolValue 读取可选布尔字段，返回值和是否存在。
func surgeBoolValue(node subscription.Node, key string) (bool, bool, error) {
	raw, ok := node[key]
	if !ok {
		return false, false, nil
	}
	value, ok := raw.(bool)
	if !ok {
		return false, true, fmt.Errorf("%s must be boolean", key)
	}
	return value, true, nil
}

// surgeAddBool 在字段存在时追加对应布尔参数。
func surgeAddBool(params []string, node subscription.Node, key, param string) ([]string, error) {
	value, present, err := surgeBoolValue(node, key)
	if err != nil {
		return nil, err
	}
	if !present {
		return params, nil
	}
	return append(params, param+"="+strconv.FormatBool(value)), nil
}

// surgeAddString 在字段存在时追加对应字符串参数。
func surgeAddString(params []string, node subscription.Node, src, dst string) ([]string, error) {
	raw, ok := node[src]
	if !ok {
		return params, nil
	}
	kv, err := surgeKeyValue(dst, surgeText(raw))
	if err != nil {
		return nil, err
	}
	return append(params, kv), nil
}

// surgeAddRequired 追加协议必需字段参数。
func surgeAddRequired(params []string, node subscription.Node, src, dst string) ([]string, error) {
	kv, err := surgeKeyValue(dst, surgeText(node[src]))
	if err != nil {
		return nil, err
	}
	return append(params, kv), nil
}

// surgeIsSecure 判断节点按协议语义是否启用 TLS。
func surgeIsSecure(node subscription.Node, typ string) bool {
	if value, ok := node["tls"].(bool); ok {
		return value
	}
	return surgeMandatoryTLS[typ]
}

// surgeCheckTLS 校验强制 TLS 协议、TLS 专属字段与冲突设置。
func surgeCheckTLS(node subscription.Node, typ string) error {
	value, present, err := surgeBoolValue(node, "tls")
	if err != nil {
		return err
	}
	if surgeMandatoryTLS[typ] && present && !value {
		return fmt.Errorf("%s requires TLS", typ)
	}
	if surgeIsSecure(node, typ) {
		return nil
	}
	for _, key := range surgeTLSOptions {
		if _, ok := node[key]; ok {
			return fmt.Errorf("%s requires TLS", key)
		}
	}
	return nil
}

// surgeApplyTLS 追加通用 TLS 开关、SNI 和证书校验参数。
func surgeApplyTLS(params []string, node subscription.Node, typ string) ([]string, error) {
	if err := surgeCheckTLS(node, typ); err != nil {
		return nil, err
	}
	var err error
	params, err = surgeAddBool(params, node, "tls", "tls")
	if err != nil {
		return nil, err
	}
	sni, err := surgeSNI(node)
	if err != nil {
		return nil, err
	}
	if sni != "" {
		kv, err := surgeKeyValue("sni", sni)
		if err != nil {
			return nil, err
		}
		params = append(params, kv)
	}
	params, err = surgeAddBool(params, node, "skip-cert-verify", "skip-cert-verify")
	if err != nil {
		return nil, err
	}
	return params, nil
}

// surgeSNI 解析 servername/sni 并拒绝互相冲突的值。
func surgeSNI(node subscription.Node) (string, error) {
	first, _ := node["servername"].(string)
	second, _ := node["sni"].(string)
	if first != "" && second != "" && first != second {
		return "", errors.New("conflicting sni and servername")
	}
	if first != "" {
		return first, nil
	}
	return second, nil
}

// surgeAddAlpn 在字段存在时追加 ALPN 数组参数。
func surgeAddAlpn(params []string, node subscription.Node) ([]string, error) {
	raw, ok := node["alpn"]
	if !ok {
		return params, nil
	}
	values, err := surgeAlpnValues(raw)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return params, nil
	}
	kv, err := surgeKeyValue("alpn", strings.Join(values, ","))
	if err != nil {
		return nil, err
	}
	return append(params, kv), nil
}

// surgeAlpnValues 将 ALPN 字段解析为字符串列表并校验取值。
func surgeAlpnValues(raw any) ([]string, error) {
	switch list := raw.(type) {
	case []any:
		return surgeAlpnAny(list)
	case []string:
		return surgeAlpnStrings(list)
	default:
		return nil, errors.New("alpn must be an array")
	}
}

// surgeAlpnAny 校验 []any 形式的 ALPN 列表。
func surgeAlpnAny(list []any) ([]string, error) {
	values := make([]string, 0, len(list))
	for _, item := range list {
		value, ok := item.(string)
		if !ok || value == "" || strings.ContainsAny(value, "\r\n,") {
			return nil, errors.New("invalid alpn")
		}
		values = append(values, value)
	}
	return values, nil
}

// surgeAlpnStrings 校验 []string 形式的 ALPN 列表。
func surgeAlpnStrings(list []string) ([]string, error) {
	values := make([]string, 0, len(list))
	for _, value := range list {
		if value == "" || strings.ContainsAny(value, "\r\n,") {
			return nil, errors.New("invalid alpn")
		}
		values = append(values, value)
	}
	return values, nil
}

// surgeAddUDPTFO 追加 UDP 中继和 TCP Fast Open 参数。
func surgeAddUDPTFO(params []string, node subscription.Node) ([]string, error) {
	params, err := surgeAddBool(params, node, "udp", "udp-relay")
	if err != nil {
		return nil, err
	}
	return surgeAddBool(params, node, "tfo", "tfo")
}

// surgeAddALPNAndFP 追加 ALPN 与客户端指纹参数。
func surgeAddALPNAndFP(params []string, node subscription.Node) ([]string, error) {
	params, err := surgeAddAlpn(params, node)
	if err != nil {
		return nil, err
	}
	return surgeAddString(params, node, "client-fingerprint", "client-fingerprint")
}

// surgeSSParams 生成 Shadowsocks 协议参数。
func surgeSSParams(node subscription.Node) ([]string, error) {
	cipher, err := surgeKeyValue("encrypt-method", surgeText(node["cipher"]))
	if err != nil {
		return nil, err
	}
	password, err := surgeKeyValue("password", surgeText(node["password"]))
	if err != nil {
		return nil, err
	}
	params := []string{cipher, password}
	return surgeAddUDPTFO(params, node)
}

// surgeHTTPParams 生成 HTTP 协议参数。
func surgeHTTPParams(node subscription.Node) ([]string, error) {
	return surgeHTTPStyleParams(node, "http")
}

// surgeSOCKS5Params 生成 SOCKS5 协议参数。
func surgeSOCKS5Params(node subscription.Node) ([]string, error) {
	return surgeHTTPStyleParams(node, "socks5")
}

// surgeHTTPStyleParams 生成 HTTP 或 SOCKS5 协议参数，支持可选认证与 TLS。
func surgeHTTPStyleParams(node subscription.Node, typ string) ([]string, error) {
	params, err := surgeApplyTLS(nil, node, typ)
	if err != nil {
		return nil, err
	}
	params, err = surgeAddString(params, node, "username", "username")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddString(params, node, "password", "password")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddUDPTFO(params, node)
	if err != nil {
		return nil, err
	}
	return params, nil
}

// surgeTrojanParams 生成 Trojan 协议参数并保留传输与 Reality 设置。
func surgeTrojanParams(node subscription.Node) ([]string, error) {
	params, err := surgeApplyTLS(nil, node, "trojan")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddRequired(params, node, "password", "password")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddUDPTFO(params, node)
	if err != nil {
		return nil, err
	}
	params, err = surgeAddALPNAndFP(params, node)
	if err != nil {
		return nil, err
	}
	return surgeAddTransportAndReality(params, node, "trojan")
}

// surgeVMessParams 生成 VMess 协议参数并保留 AEAD、加密方式与传输设置。
func surgeVMessParams(node subscription.Node) ([]string, error) {
	params, err := surgeApplyTLS(nil, node, "vmess")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddRequired(params, node, "uuid", "username")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddVMessIdentity(params, node)
	if err != nil {
		return nil, err
	}
	params, err = surgeAddUDPTFO(params, node)
	if err != nil {
		return nil, err
	}
	params, err = surgeAddALPNAndFP(params, node)
	if err != nil {
		return nil, err
	}
	return surgeAddTransportAndReality(params, node, "vmess")
}

// surgeAddVMessIdentity 校验 alterId 并追加 VMess AEAD 与加密方式参数。
func surgeAddVMessIdentity(params []string, node subscription.Node) ([]string, error) {
	if raw, ok := node["alterId"]; ok {
		value, err := surgeInteger(raw)
		if err != nil || value < 0 {
			return nil, errors.New("invalid alterId")
		}
		if value != 0 {
			return nil, errors.New("nonzero alterId has no Surge mapping")
		}
	}
	params = append(params, "vmess-aead=true")
	return surgeAddVMessCipher(params, node)
}

// surgeAddVMessCipher 将存在的 VMess cipher 映射为 Surge 加密参数。
func surgeAddVMessCipher(params []string, node subscription.Node) ([]string, error) {
	raw, ok := node["cipher"]
	if !ok {
		return params, nil
	}
	cipher := surgeText(raw)
	if cipher == "" {
		cipher = "auto"
	}
	mapped, err := surgeNormalizeVMessCipher(cipher)
	if err != nil {
		return nil, err
	}
	kv, err := surgeKeyValue("encrypt-method", mapped)
	if err != nil {
		return nil, err
	}
	return append(params, kv), nil
}

// surgeNormalizeVMessCipher 校验并规范化 VMess 加密方式名称。
func surgeNormalizeVMessCipher(cipher string) (string, error) {
	mapped, ok := surgeVMessCiphers[cipher]
	if !ok {
		return "", fmt.Errorf("unsupported Surge VMess cipher %q", cipher)
	}
	return mapped, nil
}

// surgeVLESSParams 生成 VLESS 协议参数并处理 flow 与 packet-encoding。
func surgeVLESSParams(node subscription.Node) ([]string, error) {
	params, err := surgeApplyTLS(nil, node, "vless")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddRequired(params, node, "uuid", "username")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddVLESSFlow(params, node)
	if err != nil {
		return nil, err
	}
	if err := surgeRejectPacketEncoding(node); err != nil {
		return nil, err
	}
	params, err = surgeAddUDPTFO(params, node)
	if err != nil {
		return nil, err
	}
	params, err = surgeAddALPNAndFP(params, node)
	if err != nil {
		return nil, err
	}
	return surgeAddTransportAndReality(params, node, "vless")
}

// surgeAddVLESSFlow 校验 flow 与 TCP/TLS 约束并追加 VLESS flow 参数。
func surgeAddVLESSFlow(params []string, node subscription.Node) ([]string, error) {
	raw, ok := node["flow"]
	if !ok {
		return params, nil
	}
	flow := surgeText(raw)
	if flow == "" {
		return params, nil
	}
	if flow != "xtls-rprx-vision" {
		return nil, errors.New("flow requires xtls-rprx-vision over TCP+TLS/Reality")
	}
	if surgeNetworkName(node) != "tcp" || !surgeIsSecure(node, "vless") {
		return nil, errors.New("flow requires xtls-rprx-vision over TCP+TLS/Reality")
	}
	kv, err := surgeKeyValue("vless-flow", flow)
	if err != nil {
		return nil, err
	}
	return append(params, kv), nil
}

// surgeRejectPacketEncoding 在 Surge 无法保留 packet-encoding 时明确拒绝。
func surgeRejectPacketEncoding(node subscription.Node) error {
	if _, ok := node["packet-encoding"]; ok {
		return errors.New("packet-encoding has no Surge mapping")
	}
	return nil
}

// surgeHY2Params 生成 Hysteria2 参数并保留混淆和上下行带宽。
func surgeHY2Params(node subscription.Node) ([]string, error) {
	params, err := surgeApplyTLS(nil, node, "hysteria2")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddRequired(params, node, "password", "password")
	if err != nil {
		return nil, err
	}
	params, err = surgeHY2Obfs(params, node)
	if err != nil {
		return nil, err
	}
	return surgeHY2Bandwidth(params, node)
}

// surgeHY2Obfs 校验并追加 Hysteria2 混淆参数。
func surgeHY2Obfs(params []string, node subscription.Node) ([]string, error) {
	enabled := false
	if raw, ok := node["obfs"]; ok {
		value := surgeText(raw)
		if value != "" {
			if value != "salamander" {
				return nil, errors.New("unsupported HY2 obfs")
			}
			kv, err := surgeKeyValue("obfs", value)
			if err != nil {
				return nil, err
			}
			params = append(params, kv)
			enabled = true
		}
	}
	raw, ok := node["obfs-password"]
	if !ok {
		return params, nil
	}
	if !enabled {
		return nil, errors.New("obfs-password requires obfs")
	}
	kv, err := surgeKeyValue("obfs-password", surgeText(raw))
	if err != nil {
		return nil, err
	}
	return append(params, kv), nil
}

// surgeHY2Bandwidth 校验并追加 Hysteria2 上下行带宽参数。
func surgeHY2Bandwidth(params []string, node subscription.Node) ([]string, error) {
	pairs := [][2]string{{"up", "upload-bandwidth"}, {"down", "download-bandwidth"}}
	for _, pair := range pairs {
		raw, ok := node[pair[0]]
		if !ok {
			continue
		}
		value, err := surgeInteger(raw)
		if err != nil || value <= 0 {
			return nil, fmt.Errorf("%s must be positive integer Mbps", pair[0])
		}
		params = append(params, pair[1]+"="+strconv.Itoa(value))
	}
	return params, nil
}

// surgeTUICParams 生成 TUIC 参数并保留 ALPN 与 UDP 中继模式。
func surgeTUICParams(node subscription.Node) ([]string, error) {
	params, err := surgeApplyTLS(nil, node, "tuic")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddRequired(params, node, "uuid", "uuid")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddRequired(params, node, "password", "password")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddAlpn(params, node)
	if err != nil {
		return nil, err
	}
	return surgeAddTUICMode(params, node)
}

// surgeAddTUICMode 校验并追加 TUIC 的 UDP 中继模式参数。
func surgeAddTUICMode(params []string, node subscription.Node) ([]string, error) {
	raw, ok := node["udp-relay-mode"]
	if !ok {
		return params, nil
	}
	value := surgeText(raw)
	if value != "native" && value != "quic" {
		return nil, errors.New("invalid udp-relay-mode")
	}
	kv, err := surgeKeyValue("udp-relay-mode", value)
	if err != nil {
		return nil, err
	}
	return append(params, kv), nil
}

// surgeAnyTLSParams 生成 AnyTLS 参数并保留 TLS、UDP、ALPN 和 Reality 设置。
func surgeAnyTLSParams(node subscription.Node) ([]string, error) {
	params, err := surgeApplyTLS(nil, node, "anytls")
	if err != nil {
		return nil, err
	}
	params, err = surgeAddRequired(params, node, "password", "password")
	if err != nil {
		return nil, err
	}
	if network := surgeText(node["network"]); network != "" && network != "tcp" {
		return nil, errors.New("AnyTLS requires native TLS transport")
	}
	if err := surgeRejectPacketEncoding(node); err != nil {
		return nil, err
	}
	params, err = surgeAddUDPTFO(params, node)
	if err != nil {
		return nil, err
	}
	params, err = surgeAddALPNAndFP(params, node)
	if err != nil {
		return nil, err
	}
	return surgeAddReality(params, node, "anytls")
}

// surgeAddTransportAndReality 追加传输层参数和 Reality 参数。
func surgeAddTransportAndReality(params []string, node subscription.Node, typ string) ([]string, error) {
	transport, err := surgeTransport(node)
	if err != nil {
		return nil, err
	}
	params = append(params, transport...)
	return surgeAddReality(params, node, typ)
}

// surgeNetworkName 返回节点的网络传输名称，缺省为 tcp。
func surgeNetworkName(node subscription.Node) string {
	if value := surgeText(node["network"]); value != "" {
		return value
	}
	return "tcp"
}

// surgeTransportPair 校验 ws-opts/grpc-opts 与 network 字段配对关系。
func surgeTransportPair(node subscription.Node, network string) error {
	if node["ws-opts"] != nil && network != "ws" {
		return errors.New("ws-opts require network=ws")
	}
	if node["grpc-opts"] != nil && network != "grpc" {
		return errors.New("grpc-opts require network=grpc")
	}
	return nil
}

// surgeTransport 根据网络类型生成 WS/gRPC 参数并拒绝未知传输。
func surgeTransport(node subscription.Node) ([]string, error) {
	network := surgeNetworkName(node)
	if err := surgeTransportPair(node, network); err != nil {
		return nil, err
	}
	switch network {
	case "tcp":
		return nil, nil
	case "ws":
		return surgeWS(node)
	case "grpc":
		return surgeGRPC(node)
	default:
		return nil, fmt.Errorf("unsupported transport %s", network)
	}
}

// surgeWS 校验并生成 WebSocket 传输参数。
func surgeWS(node subscription.Node) ([]string, error) {
	raw := node["ws-opts"]
	if raw == nil {
		return []string{"ws=true"}, nil
	}
	opts, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("ws-opts must be an object")
	}
	if err := surgeOnlyKeys(opts, "path headers"); err != nil {
		return nil, err
	}
	path, err := surgeWSPath(opts)
	if err != nil {
		return nil, err
	}
	pathParam, err := surgeKeyValue("ws-path", path)
	if err != nil {
		return nil, err
	}
	params := []string{"ws=true", pathParam}
	host, err := surgeWSHeaders(opts["headers"])
	if err != nil {
		return nil, err
	}
	if host == "" {
		return params, nil
	}
	hostParam, err := surgeKeyValue("ws-headers", "Host:"+host)
	if err != nil {
		return nil, err
	}
	return append(params, hostParam), nil
}

// surgeWSPath 解析 WS 路径字段，缺省或空串使用根路径 /。
func surgeWSPath(opts map[string]any) (string, error) {
	raw, ok := opts["path"]
	if !ok {
		return "/", nil
	}
	path, ok := raw.(string)
	if !ok {
		return "", errors.New("WS path must be string")
	}
	if path == "" {
		return "/", nil
	}
	return path, nil
}

// surgeWSHeaders 校验 WS 头仅支持单个一致的 Host，并返回其值。
func surgeWSHeaders(raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	headers, ok := raw.(map[string]any)
	if !ok {
		return "", errors.New("WS headers must be an object")
	}
	host := ""
	for key, value := range headers {
		if !strings.EqualFold(key, "Host") {
			return "", errors.New("only WS Host header is supported by target")
		}
		text, ok := value.(string)
		if !ok || strings.ContainsAny(text, "\r\n") {
			return "", errors.New("invalid WS header")
		}
		if host != "" && host != text {
			return "", errors.New("conflicting WS Host headers")
		}
		host = text
	}
	return host, nil
}

// surgeGRPC 校验并生成 gRPC 传输参数。
func surgeGRPC(node subscription.Node) ([]string, error) {
	raw := node["grpc-opts"]
	if raw == nil {
		return nil, errors.New("grpc-opts required")
	}
	opts, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("grpc-opts must be an object")
	}
	if err := surgeOnlyKeys(opts, "grpc-service-name"); err != nil {
		return nil, err
	}
	service := ""
	if value, ok := opts["grpc-service-name"]; ok {
		text, valid := value.(string)
		if !valid {
			return nil, errors.New("grpc-service-name must be string")
		}
		service = text
	}
	kv, err := surgeKeyValue("grpc-service-name", service)
	if err != nil {
		return nil, err
	}
	return []string{"grpc=true", kv}, nil
}

// surgeOnlyKeys 校验映射中不存在允许列表之外的键。
func surgeOnlyKeys(values map[string]any, allowed string) error {
	set := map[string]bool{}
	for _, key := range strings.Fields(allowed) {
		set[key] = true
	}
	unknown := []string{}
	for key := range values {
		if !set[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fmt.Errorf("unsupported field %s", strings.Join(unknown, ", "))
}

// surgeAddReality 追加 Reality 参数并校验安全与传输前置条件。
func surgeAddReality(params []string, node subscription.Node, typ string) ([]string, error) {
	raw := node["reality-opts"]
	if raw == nil {
		return params, nil
	}
	if err := validateSurgeRealityContext(node, typ); err != nil {
		return nil, err
	}
	pubkey, sid, hasSid, err := parseSurgeReality(raw)
	if err != nil {
		return nil, err
	}
	kv, err := surgeKeyValue("reality-pbk", pubkey)
	if err != nil {
		return nil, err
	}
	params = append(params, kv)
	if !hasSid {
		return params, nil
	}
	sidParam, err := surgeKeyValue("reality-sid", sid)
	if err != nil {
		return nil, err
	}
	return append(params, sidParam), nil
}

// validateSurgeRealityContext 校验 Reality 必须启用 TLS、使用 TCP/gRPC 且未跳过证书校验。
func validateSurgeRealityContext(node subscription.Node, typ string) error {
	if !surgeIsSecure(node, typ) {
		return errors.New("Reality requires TLS")
	}
	network := surgeNetworkName(node)
	if network != "tcp" && network != "grpc" {
		return errors.New("Reality requires TCP/gRPC with TLS")
	}
	if value, ok := node["skip-cert-verify"].(bool); ok && value {
		return errors.New("skip-cert-verify is not meaningful with Reality")
	}
	return nil
}

// parseSurgeReality 解析 reality-opts 中的 public-key 与可选 short-id。
func parseSurgeReality(raw any) (string, string, bool, error) {
	opts, ok := raw.(map[string]any)
	if !ok {
		return "", "", false, errors.New("reality-opts must be an object")
	}
	if err := surgeOnlyKeys(opts, "public-key short-id"); err != nil {
		return "", "", false, err
	}
	pubkey, ok := opts["public-key"].(string)
	if !ok || pubkey == "" {
		return "", "", false, errors.New("Reality public-key must be string")
	}
	rawSid, hasSid := opts["short-id"]
	if !hasSid {
		return pubkey, "", false, nil
	}
	sid, ok := rawSid.(string)
	if !ok {
		return "", "", false, errors.New("Reality short-id must be string")
	}
	return pubkey, sid, true, nil
}
