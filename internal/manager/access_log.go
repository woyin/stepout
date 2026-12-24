package manager

import (
	"net/http"
	"sync"
	"time"
)

// accessLogLimit 限制当前空间内存访问日志的环形容量。
const accessLogLimit = 100

// accessLogEntry 描述单条脱敏的命名下载访问记录。
type accessLogEntry struct {
	Time    string `json:"time"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Allowed bool   `json:"allowed"`
}

// accessLog 是仅驻留内存的并发安全环形访问日志。
type accessLog struct {
	mu   sync.Mutex
	rows []accessLogEntry
}

// validAccessKind 判断命名下载资源类别是否在白名单内。
func validAccessKind(kind string) bool {
	return kind == "sub" || kind == "col" || kind == "file"
}

// record 追加脱敏记录，拒绝时不保存用户输入并维持环形上限。
func (l *accessLog) record(allowed bool, kind, name string) {
	if !allowed {
		kind, name = "", ""
	} else if !validAccessKind(kind) || name == "" || len(name) > 256 {
		return
	}
	row := accessLogEntry{Time: time.Now().UTC().Format(time.RFC3339), Kind: kind, Name: name, Allowed: allowed}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.rows) >= accessLogLimit {
		copy(l.rows, l.rows[1:])
		l.rows[accessLogLimit-1] = row
		return
	}
	l.rows = append(l.rows, row)
}

// list 返回按新到旧排序的访问日志快照。
func (l *accessLog) list() []accessLogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]accessLogEntry, len(l.rows))
	for i := range l.rows {
		out[i] = l.rows[len(l.rows)-1-i]
	}
	return out
}

// accessLogAPI 仅允许 GET 返回当前空间访问日志裸数组。
func (h *Handler) accessLogAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) != 1 || r.Method != http.MethodGet {
		h.subStoreMethod(w)
		return
	}
	h.json(w, http.StatusOK, h.accessLog.list())
}
