package server

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// managementAuthFileNames 列出管理数据根下属于认证状态、不算业务数据的文件。
var managementAuthFileNames = map[string]bool{
	"stepout-sessions.json":   true,
	"stepout-api-tokens.json": true,
	"stepout-passkeys.json":   true,
	"stepout-spaces.json":     true,
}

// 业务数据文件采用有界流式读取，上限对齐各存储合法容量，递归目录扫描限制深度与条目数。
const (
	layoutMaxGrantsBytes  = 64 << 20
	layoutMaxExtrasBytes  = 8 << 20
	layoutMaxDevicesBytes = 2 << 20
	layoutMaxNotifyBytes  = 64 << 10
	layoutMaxAuditBytes   = 256 << 10
	layoutDirMaxDepth     = 4
	layoutDirMaxEntries   = 4096
)

// resolveBusinessRoot 选定唯一管理业务数据根，兼容双空间旧部署与仅主目录有数据的旧部署。
func resolveBusinessRoot(root string) (string, error) {
	sub := filepath.Join(root, "substore")
	mainDir := filepath.Join(root, "main")
	hasSub := hasBusinessData(sub)
	hasMain := hasBusinessData(mainDir)
	hasRoot := hasBusinessData(root)
	if countBusinessRoots(hasSub, hasMain, hasRoot) > 1 {
		return "", errors.New("multiple management roots contain business data; refusing to overwrite")
	}
	if hasSub {
		return sub, nil
	}
	if hasMain {
		return mainDir, nil
	}
	if hasRoot {
		return root, nil
	}
	return sub, nil
}

// countBusinessRoots 统计布尔标记中为真的数量，用于判断业务数据是否分散在多个根。
func countBusinessRoots(flags ...bool) int {
	count := 0
	for _, flag := range flags {
		if flag {
			count++
		}
	}
	return count
}

// hasBusinessData 判断目录是否保存资源文档、授权、版本、审计或其他业务数据。
func hasBusinessData(dir string) bool {
	if !isDirectory(dir) {
		return false
	}
	if hasResourceDocs(dir) || hasBusinessRecords(dir) {
		return true
	}
	return hasBusinessDirs(dir)
}

// isDirectory 判断路径是否存在且为真实目录，不跟随符号链接。
func isDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir()
}

// hasResourceDocs 判断目录或当前活动代际是否包含资源文档 JSON。
func hasResourceDocs(dir string) bool {
	if jsonDocsPresent(dir) {
		return true
	}
	active := activeGenerationDir(dir)
	return active != "" && jsonDocsPresent(active)
}

// activeGenerationDir 读取 .active 标记并返回存在的活动代际目录，拒绝软链与异常标记。
func activeGenerationDir(dir string) string {
	marker := filepath.Join(dir, ".active")
	info, err := os.Lstat(marker)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > 256 {
		return ""
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(raw))
	if name == "" || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return ""
	}
	path := filepath.Join(dir, name)
	if !isDirectory(path) {
		return ""
	}
	return path
}

// jsonDocsPresent 检查目录内是否存在非隐藏且非认证状态的普通资源文档文件。
func jsonDocsPresent(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !layoutRegularEntry(entry) {
			continue
		}
		if strings.HasSuffix(name, ".json") && !managementAuthFileNames[name] {
			return true
		}
	}
	return false
}

// layoutRegularEntry 判断目录项是否为普通文件且不是符号链接。
func layoutRegularEntry(entry fs.DirEntry) bool {
	return entry.Type()&os.ModeSymlink == 0 && entry.Type().IsRegular()
}

// hasBusinessRecords 检查授权、审计、通知、设备与扩展记录是否包含真实业务内容。
func hasBusinessRecords(dir string) bool {
	if layoutJSONArrayPresent(dir, []string{"permissions", "grants.json"}, "grants", layoutMaxGrantsBytes) {
		return true
	}
	if layoutJSONArrayPresent(dir, []string{"audit", "operations.json"}, "items", layoutMaxAuditBytes) {
		return true
	}
	if layoutJSONArrayPresent(dir, []string{"device-health", "devices.json"}, "devices", layoutMaxDevicesBytes) {
		return true
	}
	if notifyPresent(dir) {
		return true
	}
	return extrasPresent(dir)
}

// layoutSafeRegularPath 逐段检查相对路径，拒绝软链并返回普通文件路径；非 NotExist 错误保守返回真。
func layoutSafeRegularPath(base string, parts ...string) (string, bool, bool) {
	info, err := os.Lstat(base)
	if err != nil {
		return "", false, !errors.Is(err, fs.ErrNotExist)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", false, false
	}
	cur := base
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			return "", false, !errors.Is(err, fs.ErrNotExist)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", false, false
		}
		if i < len(parts)-1 {
			if !st.IsDir() {
				return "", false, false
			}
			continue
		}
		if st.Mode().IsRegular() {
			return cur, true, false
		}
		return "", false, false
	}
	return "", false, false
}

// layoutOpenJSON 打开相对路径上的普通 JSON 文件，返回文件与需保守判定的错误标记。
func layoutOpenJSON(base string, parts []string) (*os.File, os.FileInfo, bool) {
	path, exists, conservative := layoutSafeRegularPath(base, parts...)
	if conservative || !exists {
		return nil, nil, conservative
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, !errors.Is(err, fs.ErrNotExist)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, true
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, false
	}
	return f, info, false
}

// layoutOpenBoundedJSON 打开不超过上限的 JSON 文件；空文件返回无数据，超限或异常保守返回真。
func layoutOpenBoundedJSON(base string, parts []string, maxBytes int64) (*os.File, bool) {
	f, info, conservative := layoutOpenJSON(base, parts)
	if conservative || f == nil {
		return nil, conservative
	}
	if info.Size() == 0 {
		_ = f.Close()
		return nil, false
	}
	if info.Size() > maxBytes {
		_ = f.Close()
		return nil, true
	}
	return f, false
}

// layoutJSONArrayPresent 流式判断顶层数组中指定字段是否非空，畸形或读取异常保守返回真。
func layoutJSONArrayPresent(base string, parts []string, field string, maxBytes int64) bool {
	f, conservative := layoutOpenBoundedJSON(base, parts, maxBytes)
	if conservative {
		return true
	}
	if f == nil {
		return false
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, maxBytes+1))
	tok, err := dec.Token()
	if err != nil {
		return true
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return true
	}
	for dec.More() {
		if result, done := layoutArrayFieldStep(dec, field); done {
			return result
		}
	}
	return layoutJSONTailInvalid(dec)
}

// layoutArrayFieldStep 处理顶层对象的一个字段，返回结果与是否已找到目标字段。
func layoutArrayFieldStep(dec *json.Decoder, field string) (bool, bool) {
	keyTok, err := dec.Token()
	if err != nil {
		return true, true
	}
	key, ok := keyTok.(string)
	if !ok {
		return true, true
	}
	if key == field {
		nonEmpty, valid := layoutArrayNonEmpty(dec)
		if !valid || nonEmpty {
			return true, true
		}
		return false, false
	}
	if err := layoutSkipValue(dec); err != nil {
		return true, true
	}
	return false, false
}

// layoutArrayNonEmpty 判断当前数组值是否至少包含一个元素，同时确认数组起始语法合法。
func layoutArrayNonEmpty(dec *json.Decoder) (bool, bool) {
	tok, err := dec.Token()
	if err != nil {
		return false, false
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return false, false
	}
	tok, err = dec.Token()
	if err != nil {
		return false, false
	}
	if closing, ok := tok.(json.Delim); ok && closing == ']' {
		return false, true
	}
	return true, true
}

// layoutSkipValue 流式跳过一个任意 JSON 值，避免将大字段整体载入内存。
func layoutSkipValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || (delim != '{' && delim != '[') {
		return nil
	}
	depth := 1
	for depth > 0 {
		tok, err = dec.Token()
		if err != nil {
			return err
		}
		next, ok := tok.(json.Delim)
		if !ok {
			continue
		}
		if next == '{' || next == '[' {
			depth++
			continue
		}
		depth--
	}
	return nil
}

// layoutJSONTailInvalid 验证顶层对象闭合后没有多余内容或损坏尾部。
func layoutJSONTailInvalid(dec *json.Decoder) bool {
	if _, err := dec.Token(); err != nil {
		return true
	}
	_, err := dec.Token()
	return err != io.EOF
}

// notifyPresent 判断通知设置文件是否包含至少一个有效配置项。
func notifyPresent(dir string) bool {
	f, conservative := layoutOpenBoundedJSON(dir, []string{"notify", "settings.json"}, layoutMaxNotifyBytes)
	if conservative {
		return true
	}
	if f == nil {
		return false
	}
	defer f.Close()
	var doc struct {
		Enabled          bool   `json:"enabled"`
		WebhookURL       string `json:"webhookUrl"`
		TelegramBotToken string `json:"telegramBotToken"`
		TelegramChatID   string `json:"telegramChatId"`
	}
	dec := json.NewDecoder(io.LimitReader(f, layoutMaxNotifyBytes+1))
	if err := dec.Decode(&doc); err != nil {
		return true
	}
	if _, err := dec.Token(); err != io.EOF {
		return true
	}
	return doc.Enabled || doc.WebhookURL != "" || doc.TelegramBotToken != "" || doc.TelegramChatID != ""
}

// extrasPresent 流式判断扩展数据是否包含产物、设置或归档内容。
func extrasPresent(dir string) bool {
	f, conservative := layoutOpenBoundedJSON(dir, []string{"extras", "subextras.json"}, layoutMaxExtrasBytes)
	if conservative {
		return true
	}
	if f == nil {
		return false
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, layoutMaxExtrasBytes+1))
	tok, err := dec.Token()
	if err != nil {
		return true
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return true
	}
	for dec.More() {
		found, invalid := layoutExtrasField(dec)
		if invalid || found {
			return true
		}
	}
	return layoutJSONTailInvalid(dec)
}

// layoutExtrasField 解析扩展数据的一个顶层字段，返回是否发现内容以及是否需保守判真。
func layoutExtrasField(dec *json.Decoder) (bool, bool) {
	keyTok, err := dec.Token()
	if err != nil {
		return false, true
	}
	key, ok := keyTok.(string)
	if !ok {
		return false, true
	}
	switch key {
	case "artifacts", "archives":
		nonEmpty, valid := layoutArrayNonEmpty(dec)
		if !valid {
			return false, true
		}
		return nonEmpty, false
	case "settings":
		nonEmpty, valid := layoutSettingsNonEmpty(dec)
		if !valid {
			return false, true
		}
		return nonEmpty, false
	default:
		if err := layoutSkipValue(dec); err != nil {
			return false, true
		}
		return false, false
	}
}

// layoutSettingsNonEmpty 判断 settings 对象是否含至少一个非空 JSON 值。
func layoutSettingsNonEmpty(dec *json.Decoder) (bool, bool) {
	tok, err := dec.Token()
	if err != nil {
		return false, false
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return false, false
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return false, false
		}
		if _, ok := key.(string); !ok {
			return false, false
		}
		nonEmpty, valid := layoutValueNonEmpty(dec)
		if !valid {
			return false, false
		}
		if nonEmpty {
			return true, true
		}
	}
	if _, err := dec.Token(); err != nil {
		return false, false
	}
	return false, true
}

// layoutValueNonEmpty 按旧空值语义判断单个 JSON 值是否非空，畸形值返回无效标记。
func layoutValueNonEmpty(dec *json.Decoder) (bool, bool) {
	tok, err := dec.Token()
	if err != nil {
		return false, false
	}
	if text, ok := tok.(string); ok {
		return text != "", true
	}
	if tok == nil {
		return false, true
	}
	if _, ok := tok.(json.Delim); ok {
		next, err := dec.Token()
		if err != nil {
			return false, false
		}
		if closing, ok := next.(json.Delim); ok && (closing == ']' || closing == '}') {
			return false, true
		}
		return true, true
	}
	return true, true
}

// hasBusinessDirs 检查集合、版本历史与备份目录是否含有业务文件，支持嵌套版本目录。
func hasBusinessDirs(dir string) bool {
	for _, name := range []string{"collections", "versions", "backups"} {
		if dirTreeHasFile(filepath.Join(dir, name), layoutDirMaxDepth) {
			return true
		}
	}
	return false
}

// dirTreeHasFile 在有界深度内递归判断目录是否含非隐藏普通文件，跳过软链并保守处理读取错误。
func dirTreeHasFile(path string, depth int) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	if len(entries) > layoutDirMaxEntries {
		return true
	}
	for _, entry := range entries {
		if dirEntryHasBusinessFile(filepath.Join(path, entry.Name()), entry, depth) {
			return true
		}
	}
	return false
}

// dirEntryHasBusinessFile 判断单个目录项是否包含业务文件或需继续递归的子目录。
func dirEntryHasBusinessFile(path string, entry fs.DirEntry, depth int) bool {
	if strings.HasPrefix(entry.Name(), ".") || entry.Type()&os.ModeSymlink != 0 {
		return false
	}
	if entry.IsDir() {
		if depth <= 0 {
			return true
		}
		return dirTreeHasFile(path, depth-1)
	}
	return entry.Type().IsRegular()
}
