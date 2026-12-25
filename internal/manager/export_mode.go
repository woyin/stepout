package manager

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"
)

// 导出格式常量：空值保留旧导出语义，nodes 为纯节点内容，profile 为完整配置。
const (
	exportFormatLegacy  = ""
	exportFormatNodes   = "nodes"
	exportFormatProfile = "profile"
)

// exportModeError 是固定分类的安全导出模式错误，不含凭据与原始渲染细节。
type exportModeError struct {
	code    string
	message string
}

// Error 返回安全中文提示，避免把内部渲染错误直接暴露给调用方。
func (e *exportModeError) Error() string { return e.message }

// exportContextKey 定义导出管理上下文标记的私有类型。
type exportContextKey int

// managementExportContextKey 标记当前请求来自私有工作台管理导出入口。
const managementExportContextKey exportContextKey = iota

// withManagementExport 标记请求来自私有管理入口，允许执行不核销兼容检查。
func withManagementExport(ctx context.Context) context.Context {
	return context.WithValue(ctx, managementExportContextKey, true)
}

// managementExportAllowed 判断请求是否允许执行管理侧兼容检查，旧 Backend 密钥别名一律拒绝。
func managementExportAllowed(ctx context.Context) bool {
	allowed, _ := ctx.Value(managementExportContextKey).(bool)
	return allowed && !legacyBackendAliasRequest(ctx)
}

// exportTargetAllowed 列出新契约允许的全部规范导出目标，含第35批六种纯节点目标。
var exportTargetAllowed = map[string]bool{
	"clash": true, "mihomo": true, "stash": true, "surge": true, "loon": true,
	"shadowrocket": true, "egern": true, "uri": true, "base64": true,
	"surfboard": true, "quantumultx": true, "singbox": true,
	"json": true, "surgemac": true, "v2ray": true,
}

// exportNodeOnlyTargets 列出仅支持纯节点输出的第35批目标，这类目标不接受模板与完整配置。
var exportNodeOnlyTargets = map[string]bool{
	"surfboard": true, "quantumultx": true, "singbox": true,
	"json": true, "surgemac": true, "v2ray": true,
}

// exportNodeOnlyTarget 判断目标是否只支持纯节点输出。
func exportNodeOnlyTarget(target string) bool {
	return exportNodeOnlyTargets[strings.ToLower(strings.TrimSpace(target))]
}

// legacyExportTargetAliases 保留旧兼容下载入口的别名语义。
// v2ray 已成为规范目标且输出与 shadowrocket 字节一致，旧 ?target=v2ray 链接继续按相同内容解析，
// 因此不再需要映射到 shadowrocket，检查与缓存均可报告规范 v2ray。
var legacyExportTargetAliases = map[string]string{
	"clashmeta": "clash",
}

// exportCheckCodes 列出渲染检查允许对外暴露的固定安全分类。
var exportCheckCodes = map[string]bool{
	"template_too_large": true, "template_not_supported": true, "template_required": true,
	"template_invalid": true, "node_count_invalid": true, "duplicate_node_name": true,
	"format_unsupported": true, "target_not_resolved": true, "target_unsupported": true,
	"profile_unsupported": true, "field_or_protocol_unsupported": true, "render_invalid": true,
	"unsupported_proxy_not_includable": true,
}

// inferExportTargetFromUA 按兼容优先级从 User-Agent 推断客户端目标，未识别返回空串。
// 旧客户端顺序保持在前，第35批新增客户端仅在旧规则全部未命中时参与推断。
func inferExportTargetFromUA(ua string) string {
	lower := strings.ToLower(ua)
	for _, name := range []string{"surge", "mihomo", "shadowrocket", "egern", "loon", "stash", "clash"} {
		if strings.Contains(lower, name) {
			return name
		}
	}
	return inferExtraTargetFromUA(lower)
}

// extraUAMatches 按固定顺序列出新增客户端 UA 关键词与规范目标。
var extraUAMatches = []struct {
	needle string
	target string
}{
	{"surfboard", "surfboard"},
	{"quantumult", "quantumultx"},
	{"sing-box", "singbox"},
	{"singbox", "singbox"},
	{"v2ray", "v2ray"},
}

// inferExtraTargetFromUA 在旧 UA 规则未命中后匹配新增客户端关键词。
func inferExtraTargetFromUA(lower string) string {
	for _, match := range extraUAMatches {
		if strings.Contains(lower, match.needle) {
			return match.target
		}
	}
	return ""
}

// normalizeExportFormat 校验格式参数；兼容入口可归一化大小写，原生入口保持严格小写。
func normalizeExportFormat(raw string, compat bool) (string, *exportModeError) {
	if raw == "" {
		return exportFormatLegacy, nil
	}
	value := raw
	if compat {
		value = strings.ToLower(strings.TrimSpace(value))
	}
	if value == exportFormatNodes || value == exportFormatProfile {
		return value, nil
	}
	return "", &exportModeError{code: "format_unsupported", message: "不支持的导出格式，仅支持 nodes 或 profile"}
}

// resolveExportTarget 解析目标、旧别名与显式 auto；缺省是否按 UA 推断由调用方决定。
func resolveExportTarget(raw, ua string, compat, inferOnEmpty bool) (string, *exportModeError) {
	value := raw
	if compat {
		value = strings.ToLower(strings.TrimSpace(value))
		if mapped, ok := legacyExportTargetAliases[value]; ok {
			value = mapped
		}
	}
	if value == "" {
		if inferOnEmpty {
			if inferred := inferExportTargetFromUA(ua); inferred != "" {
				return inferred, nil
			}
		}
		return "clash", nil
	}
	if value == "auto" {
		if inferred := inferExportTargetFromUA(ua); inferred != "" {
			return inferred, nil
		}
		return "clash", nil
	}
	if !exportTargetAllowed[value] {
		return "", &exportModeError{code: "target_unsupported", message: "不支持的导出目标"}
	}
	return value, nil
}

// validateExportModeStatic 校验解析后目标与格式的静态兼容矩阵。
func validateExportModeStatic(kind, rawTarget, target, format string) *exportModeError {
	if rawTarget == "auto" && format != exportFormatNodes {
		return &exportModeError{code: "auto_requires_nodes", message: "自动识别客户端仅支持节点格式（nodes）"}
	}
	if format != exportFormatProfile {
		return nil
	}
	switch target {
	case "surge":
		return nil
	case "clash", "mihomo", "stash":
		if kind == "collections" {
			return &exportModeError{code: "profile_unsupported", message: "组合订阅仅支持 Surge 完整配置（profile）输出"}
		}
		return nil
	default:
		return &exportModeError{code: "profile_unsupported", message: "该目标不支持完整配置（profile）输出"}
	}
}

// resolveExportMode 统一解析导出请求的目标与格式，并执行静态支持矩阵校验。
func resolveExportMode(kind, rawTarget, rawFormat, ua string, compat, inferOnEmpty bool) (string, string, *exportModeError) {
	format, err := normalizeExportFormat(rawFormat, compat)
	if err != nil {
		return "", "", err
	}
	if kind == "files" {
		if strings.TrimSpace(rawFormat) != "" {
			return "", "", &exportModeError{code: "format_unsupported", message: "文件资源不支持导出格式切换"}
		}
		return "text", exportFormatLegacy, nil
	}
	rawNorm := rawTarget
	if compat {
		rawNorm = strings.ToLower(strings.TrimSpace(rawNorm))
	}
	target, targetErr := resolveExportTarget(rawNorm, ua, compat, inferOnEmpty)
	if targetErr != nil {
		return "", "", targetErr
	}
	if modeErr := validateExportModeStatic(kind, rawNorm, target, format); modeErr != nil {
		return "", "", modeErr
	}
	if format == exportFormatLegacy && rawNorm != "auto" && exportNodeOnlyTarget(target) {
		format = exportFormatNodes
	}
	return target, format, nil
}

// parseCheckQuery 严格解析 check=1 参数，其余取值视为无效请求。
func parseCheckQuery(r *http.Request) (bool, *exportModeError) {
	values, exists := r.URL.Query()["check"]
	if !exists {
		return false, nil
	}
	if len(values) == 1 && values[0] == "1" {
		return true, nil
	}
	return false, &exportModeError{code: "check_invalid", message: "兼容检查参数无效"}
}

// exportModeStatus 按错误分类返回非检查导出的 HTTP 状态码。
func exportModeStatus(code string) int {
	switch code {
	case "target_unsupported", "format_unsupported", "check_invalid":
		return http.StatusBadRequest
	default:
		return http.StatusUnprocessableEntity
	}
}

// exportCheckMessages 将固定安全分类映射为不含凭据的中文提示。
var exportCheckMessages = map[string]string{
	"target_unsupported":               "不支持的导出目标",
	"format_unsupported":               "不支持的导出格式，仅支持 nodes 或 profile",
	"auto_requires_nodes":              "自动识别客户端仅支持节点格式（nodes）",
	"profile_unsupported":              "该目标不支持完整配置（profile）输出",
	"template_required":                "完整配置输出需要先配置完整模板",
	"template_not_supported":           "节点格式不支持套用模板",
	"template_too_large":               "模板超出大小限制",
	"template_invalid":                 "模板内容无效",
	"template_missing":                 "模板文件引用缺失或无效",
	"duplicate_node_name":              "存在重名节点，无法导出",
	"node_count_invalid":               "节点数量无效或超出限制",
	"field_or_protocol_unsupported":    "存在无法导出的协议或字段",
	"unsupported_proxy_not_includable": "该目标无法保留不支持的协议或字段，未生成任何输出",
	"resource_unavailable":             "资源内容暂时无法读取",
}

// exportCheckMessage 查询安全分类对应的中文提示，未知分类回落通用文案。
func exportCheckMessage(code string) string {
	if message, ok := exportCheckMessages[code]; ok {
		return message
	}
	return "当前导出配置不兼容"
}

// exportFormatArgument 读取可变参数中的导出格式，省略时保持旧语义。
func exportFormatArgument(formats []string) string {
	if len(formats) == 0 {
		return exportFormatLegacy
	}
	return formats[0]
}

// classifyExportCheckError 从渲染检查错误中提取固定安全分类，丢弃原始错误文本。
func classifyExportCheckError(err error) string {
	const prefix = "render check failed: "
	message := err.Error()
	if strings.HasPrefix(message, prefix) {
		code := strings.TrimSpace(strings.TrimPrefix(message, prefix))
		if exportCheckCodes[code] {
			return code
		}
	}
	return "render_invalid"
}

// outputKeyMode 在旧输出键基础上追加格式后缀，保证不同 target/format 缓存隔离。
func outputKeyMode(r Record, target, format string, options ...exportOptions) string {
	base := "managed:v3:" + digest(r.ID+"\x00"+revision(r)+"\x00"+target)
	if format != exportFormatLegacy {
		base += ":mode=" + format
	}
	return base + exportOptionsArgument(options).keySuffix()
}

// exportOptionsArgument 读取可变参数中的导出选项，省略时保持旧默认键。
func exportOptionsArgument(options []exportOptions) exportOptions {
	if len(options) == 0 {
		return exportOptions{}
	}
	return options[0]
}

// downloadRequestedTarget 按路径目标优先于 platform 与 query target 的旧优先级取值。
func downloadRequestedTarget(r *http.Request, p []string) string {
	target := r.URL.Query().Get("platform")
	if target == "" {
		target = r.URL.Query().Get("target")
	}
	if len(p) == 2 {
		target = p[1]
	}
	return target
}

// exportKindName 将分享授权类型映射为资源类别名称。
func exportKindName(kind string) string {
	switch kind {
	case "sub":
		return "subscriptions"
	case "col":
		return "collections"
	case "file":
		return "files"
	}
	return ""
}

// validateShareModeRequest 在核销前拒绝分享中的 check、非法目标与静态非法 format 参数。
func (h *Handler) validateShareModeRequest(w http.ResponseWriter, r *http.Request, kind string, p []string) bool {
	q := r.URL.Query()
	if _, exists := q["check"]; exists {
		h.subStoreFailure(w, errSubStoreUnsupported)
		return false
	}
	rawTarget := downloadRequestedTarget(r, p)
	rawFormat := q.Get("format")
	mapped := exportKindName(kind)
	if mapped == "" {
		mapped = "subscriptions"
	}
	if _, _, modeErr := resolveExportMode(mapped, rawTarget, rawFormat, r.UserAgent(), true, true); modeErr != nil {
		h.subStoreFailure(w, errSubStoreUnsupported)
		return false
	}
	return true
}

// exportFileExtensions 与前端扩展名表保持一致，为规范目标提供安全下载扩展名。
var exportFileExtensions = map[string]string{
	"clash": "yaml", "mihomo": "yaml", "stash": "yaml", "egern": "yaml",
	"surfboard": "conf", "surge": "conf", "surgemac": "conf", "loon": "conf",
	"shadowrocket": "conf", "quantumultx": "conf",
	"singbox": "json", "json": "json",
	"auto": "txt", "uri": "txt", "base64": "txt", "v2ray": "txt",
}

// exportFileExtension 返回目标对应的下载扩展名，未知目标回落 txt。
func exportFileExtension(target string) string {
	if ext, ok := exportFileExtensions[strings.ToLower(strings.TrimSpace(target))]; ok {
		return ext
	}
	return "txt"
}

// exportDownloadFilename 由资源名、目标与格式生成安全下载文件名，扩展名按规范目标映射。
func exportDownloadFilename(name, target, resolvedTarget, format string) string {
	cleaned := sanitizeDownloadName(name)
	resolved := target
	if resolved == "auto" {
		resolved = resolvedTarget
	}
	if !validDownloadTargetToken(resolved) {
		resolved = "auto"
	}
	suffix := "-nodes"
	if format == exportFormatProfile {
		suffix = "-profile"
	}
	return cleaned + "-" + resolved + suffix + "." + exportFileExtension(resolved)
}

// sanitizeDownloadName 去除控制字符、替换路径分隔符并限制下载文件名主体长度。
func sanitizeDownloadName(name string) string {
	var builder strings.Builder
	lastSpace := false
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			continue
		}
		r = normalizeNameRune(r)
		if r == ' ' && lastSpace {
			continue
		}
		lastSpace = r == ' '
		builder.WriteRune(r)
	}
	cleaned := strings.Trim(builder.String(), ". ")
	if utf8.RuneCountInString(cleaned) > 64 {
		cleaned = string([]rune(cleaned)[:64])
	}
	if cleaned == "" {
		return "stepout-export"
	}
	return cleaned
}

// normalizeNameRune 将路径分隔符替换为下划线，其余已过滤控制字符的字符原样保留。
func normalizeNameRune(r rune) rune {
	if strings.ContainsRune(`\/:*?"<>|`, r) {
		return '_'
	}
	return r
}

// validDownloadTargetToken 判断目标是否为可安全用于文件名的规范小写标识（允许数字，如 v2ray）。
func validDownloadTargetToken(target string) bool {
	if target == "" || len(target) > 32 {
		return false
	}
	for _, r := range target {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// validateSignedExportMode 在签发令牌前拒绝不支持的静态 target/format 组合。
func validateSignedExportMode(kind, target, format string) *exportModeError {
	mapped := exportKindName(kind)
	if target == "auto" && format != exportFormatNodes {
		return &exportModeError{code: "auto_requires_nodes", message: "自动识别客户端仅支持节点格式（nodes）"}
	}
	if format == "" || format == exportFormatNodes {
		return nil
	}
	if format != exportFormatProfile {
		return &exportModeError{code: "format_unsupported", message: "不支持的导出格式，仅支持 nodes 或 profile"}
	}
	if mapped == "collections" {
		if target == "surge" {
			return nil
		}
		return &exportModeError{code: "profile_unsupported", message: "组合订阅仅支持 Surge 完整配置（profile）输出"}
	}
	switch target {
	case "", "surge", "clash", "mihomo", "stash":
		return nil
	default:
		return &exportModeError{code: "profile_unsupported", message: "该目标不支持完整配置（profile）输出"}
	}
}
