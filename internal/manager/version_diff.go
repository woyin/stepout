package manager

import (
	"net/http"
	"reflect"
	"strings"
)

// VersionDiff 是版本差异预览的固定响应，只含中文字段名与行数统计，不含任何配置值。
type VersionDiff struct {
	ChangedFields []string `json:"changedFields"`
	AddedLines    int      `json:"addedLines"`
	RemovedLines  int      `json:"removedLines"`
}

// versionFieldCheck 描述固定字段白名单中的一项及其相等性判断。
type versionFieldCheck struct {
	label string
	equal func(oldRec, newRec Record) bool
}

// versionFieldChecks 是允许出现在差异响应中的固定字段白名单，永不回显用户可控键名或取值。
var versionFieldChecks = []versionFieldCheck{
	{"名称", func(o, n Record) bool { return o.Spec.Name == n.Spec.Name }},
	{"来源", func(o, n Record) bool { return o.Spec.Source == n.Spec.Source }},
	{"正文", func(o, n Record) bool { return o.Spec.Content == n.Spec.Content }},
	{"订阅地址", func(o, n Record) bool { return reflect.DeepEqual(o.Spec.URLs, n.Spec.URLs) }},
	{"请求头", func(o, n Record) bool { return reflect.DeepEqual(o.Spec.Headers, n.Spec.Headers) }},
	{"脚本", func(o, n Record) bool { return o.Spec.Script == n.Spec.Script }},
	{"模板", func(o, n Record) bool { return o.Spec.Template == n.Spec.Template }},
	{"模板文件", func(o, n Record) bool { return o.Spec.TemplateFileID == n.Spec.TemplateFileID }},
	{"刷新策略", func(o, n Record) bool { return reflect.DeepEqual(o.Spec.Refresh, n.Spec.Refresh) }},
	{"节点处理", func(o, n Record) bool { return reflect.DeepEqual(o.Spec.Processing, n.Spec.Processing) }},
	{"兼容字段", func(o, n Record) bool { return reflect.DeepEqual(o.SubStore, n.SubStore) }},
}

// diffRecordFields 按固定白名单顺序返回发生变化的字段中文名。
func diffRecordFields(oldRec, newRec Record) []string {
	fields := make([]string, 0, len(versionFieldChecks))
	for _, check := range versionFieldChecks {
		if !check.equal(oldRec, newRec) {
			fields = append(fields, check.label)
		}
	}
	return fields
}

// nextLine 从 pos 起读取下一行文本与新位置，末尾换行不额外产生空行。
func nextLine(s string, pos int) (string, int, bool) {
	if pos >= len(s) {
		return "", pos, false
	}
	if idx := strings.IndexByte(s[pos:], '\n'); idx >= 0 {
		return s[pos : pos+idx], pos + idx + 1, true
	}
	return s[pos:], len(s), true
}

// lastLineBreak 从 limit-1 向前查找换行符，返回其索引或 -1。
func lastLineBreak(s string, limit int) int {
	for i := limit - 1; i >= 0; i-- {
		if s[i] == '\n' {
			return i
		}
	}
	return -1
}

// prevLine 从 end 前读取上一行文本与新结束位置，忽略行尾单个换行终止符。
func prevLine(s string, end int) (string, int, bool) {
	if end <= 0 {
		return "", 0, false
	}
	stop := end
	if s[stop-1] == '\n' {
		stop--
		if stop == 0 {
			return "", 0, true
		}
	}
	start := lastLineBreak(s, stop) + 1
	return s[start:stop], start, true
}

// lineCount 返回按换行拆分后的行数，忽略末尾单个换行产生的空行。
func lineCount(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n") + 1
	if strings.HasSuffix(s, "\n") {
		n--
	}
	return n
}

// commonLinePrefix 从头逐行比较并返回两文本首个不同行的字节位置。
func commonLinePrefix(oldText, newText string) (int, int) {
	oldPos, newPos := 0, 0
	for {
		oldLine, oldNext, oldOK := nextLine(oldText, oldPos)
		newLine, newNext, newOK := nextLine(newText, newPos)
		if !oldOK || !newOK || oldLine != newLine {
			return oldPos, newPos
		}
		oldPos, newPos = oldNext, newNext
	}
}

// trimCommonSuffix 从尾部逐行比较并返回共同后缀之前的结束位置。
func trimCommonSuffix(oldRemain, newRemain string) (int, int) {
	oldEnd, newEnd := len(oldRemain), len(newRemain)
	for {
		oldLine, oldPrev, oldOK := prevLine(oldRemain, oldEnd)
		newLine, newPrev, newOK := prevLine(newRemain, newEnd)
		if !oldOK || !newOK || oldLine != newLine {
			return oldEnd, newEnd
		}
		oldEnd, newEnd = oldPrev, newPrev
	}
}

// diffLineStats 用线性前缀/后缀裁剪统计正文行变化，时间与内存均为线性。
func diffLineStats(oldText, newText string) (added, removed int) {
	oldPos, newPos := commonLinePrefix(oldText, newText)
	oldRemain, newRemain := oldText[oldPos:], newText[newPos:]
	oldEnd, newEnd := trimCommonSuffix(oldRemain, newRemain)
	return lineCount(newRemain[:newEnd]), lineCount(oldRemain[:oldEnd])
}

// DiffVersion 在 Store 读锁内比较历史版本与当前配置，仅返回字段差异与行数统计。
func (s *Store) DiffVersion(kind, id, version string) (VersionDiff, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	current, err := s.get(id)
	if err != nil {
		return VersionDiff{}, "", err
	}
	if current.Kind != kind {
		return VersionDiff{}, "", ErrNotFound
	}
	entry, err := s.readVersionEntryLocked(id, version)
	if err != nil {
		return VersionDiff{}, "", err
	}
	if entry.Kind != kind {
		return VersionDiff{}, "", ErrInvalid
	}
	added, removed := diffLineStats(entry.Record.Spec.Content, current.Spec.Content)
	return VersionDiff{
		ChangedFields: diffRecordFields(entry.Record, current),
		AddedLines:    added,
		RemovedLines:  removed,
	}, revision(current), nil
}

// diffVersion 返回历史版本相对当前配置的脱敏差异预览与当前资源 ETag。
func (h *Handler) diffVersion(w http.ResponseWriter, r *http.Request, kind, id, version string) {
	if r.Method != http.MethodGet {
		h.method(w)
		return
	}
	diff, etag, err := h.store.DiffVersion(kind, id, version)
	if err != nil {
		h.storeError(w, err)
		return
	}
	w.Header().Set("ETag", `"`+etag+`"`)
	h.json(w, http.StatusOK, diff)
}
