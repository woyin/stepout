package manager

import (
	"github.com/script-hub-org/script-hub/internal/grants"
	"net/http"
	"strings"
	"time"
)

// grantInput 兼容原版 payload/options 和工作台的扁平签发请求。
type grantInput struct {
	Type       string                              `json:"type"`
	Name       string                              `json:"name"`
	Count      int                                 `json:"count"`
	Token      string                              `json:"token"`
	Exp        int64                               `json:"exp"`
	DeviceName string                              `json:"deviceName"`
	Alias      string                              `json:"alias"`
	Target     string                              `json:"target"`
	Format     string                              `json:"format"`
	Payload    *struct{ Type, Name, Token string } `json:"payload"`
	Options    struct {
		Mode, ExpiresIn, Token string
		Count, UsedCount       int
		Exp                    int64
		ExpiresValue           float64
		ExpiresUnit            string
	} `json:"options"`
}

// grant 转换毫秒时间戳，未知过期选项拒绝签发，防止意外永久授权。
func (in grantInput) grant() (grants.Grant, error) {
	g := grants.Grant{Kind: in.Type, Name: in.Name, Count: in.Count, Token: in.Token, Expires: in.Exp / 1000, DeviceName: in.DeviceName, Alias: in.Alias}
	if in.Payload != nil {
		g.Kind = in.Payload.Type
		g.Name = in.Payload.Name
		g.Token = in.Payload.Token
		if in.Options.Token != "" {
			g.Token = in.Options.Token
		}
		g.Count = in.Options.Count
		g.Used = in.Options.UsedCount
		g.Expires = in.Options.Exp / 1000
	}
	if g.Name == "" || len(g.Name) > 256 || len(g.Token) > 512 {
		return g, ErrInvalid
	}
	if g.Kind != "sub" && g.Kind != "file" && g.Kind != "col" {
		return g, ErrInvalid
	}
	applyOptionsScope(in, &g)
	err := in.expiry(&g)
	return g, err
}

// applyOptionsScope 兼容扁平请求仅提交 options 的次数与到期字段，顶层值优先。
func applyOptionsScope(in grantInput, g *grants.Grant) {
	if g.Count == 0 {
		g.Count = in.Options.Count
	}
	if g.Expires == 0 {
		g.Expires = in.Options.Exp / 1000
	}
}

// expiry 只允许明确支持的授权期限，时间精度向下取整。
func (in grantInput) expiry(g *grants.Grant) error {
	if err := in.checkExpiryMode(g); err != nil {
		return err
	}
	o := in.Options
	if o.ExpiresIn != "" {
		d, err := time.ParseDuration(o.ExpiresIn)
		if err != nil || d < time.Second {
			return ErrInvalid
		}
		g.Expires = time.Now().Add(d).Unix()
		return nil
	}
	if o.ExpiresUnit != "" || o.ExpiresValue != 0 || o.Mode == "duration" {
		return durationGrant(g, o.ExpiresUnit, o.ExpiresValue)
	}
	return nil
}

// checkExpiryMode 校验过期模式及对应必填字段。
func (in grantInput) checkExpiryMode(g *grants.Grant) error {
	switch in.Options.Mode {
	case "datetime":
		if g.Expires <= time.Now().Unix() {
			return ErrInvalid
		}
	case "count":
		if g.Count <= 0 {
			return ErrInvalid
		}
	case "none":
		if noneModeConflicts(in, g) {
			return ErrInvalid
		}
	case "duration", "":
	default:
		return ErrInvalid
	}
	return nil
}

// noneModeConflicts 判断不限模式是否混入过期或限次参数，避免静默忽略错误选项。
func noneModeConflicts(in grantInput, g *grants.Grant) bool {
	return in.Options.ExpiresIn != "" || in.Options.ExpiresUnit != "" ||
		in.Options.ExpiresValue != 0 || in.Options.Count != 0 ||
		in.Options.UsedCount != 0 || g.Count != 0 || g.Expires != 0
}

// durationGrant 把界面显式选择的期限换算成秒，拒绝溢出。
func durationGrant(g *grants.Grant, unit string, value float64) error {
	if unit == "lifetime" && value == 0 {
		return nil
	}
	scale := map[string]int64{"s": 1, "m": 60, "h": 3600, "d": 86400, "w": 604800, "y": 31536000}
	secs := value * float64(scale[unit])
	if secs < 1 || secs > 315360000 {
		return ErrInvalid
	}
	g.Expires = time.Now().Unix() + int64(secs)
	return nil
}

// tokenAPI 列表不返回明文，签发响应仅交付一次。
func (h *Handler) tokenAPI(w http.ResponseWriter, r *http.Request, p []string) {
	if len(p) == 0 {
		h.subStoreMethod(w)
		return
	}
	switch p[0] {
	case "tokens":
		h.tokenCollectionAPI(w, r, p)
	case "token":
		h.tokenSingleAPI(w, r, p)
	default:
		h.subStoreMethod(w)
	}
}

// tokenCollectionAPI 处理令牌列表与按 ID 撤销。
func (h *Handler) tokenCollectionAPI(w http.ResponseWriter, r *http.Request, p []string) {
	switch {
	case len(p) == 1 && r.Method == "GET":
		h.subStoreSuccess(w, 200, h.grants.List())
	case len(p) == 2 && r.Method == "DELETE":
		h.groupResponse(w, h.grants.RevokeByID(p[1]), 200, nil)
	default:
		h.subStoreMethod(w)
	}
}

// tokenSingleAPI 处理令牌签发与按明文令牌撤销。
func (h *Handler) tokenSingleAPI(w http.ResponseWriter, r *http.Request, p []string) {
	switch {
	case len(p) == 1 && r.Method == "POST":
		h.sign(w, r)
	case len(p) == 2 && r.Method == "DELETE":
		h.groupResponse(w, h.grants.Revoke(p[1]), 200, nil)
	default:
		h.subStoreMethod(w)
	}
}

// sign 校验授权范围后才持久化摘要。
func (h *Handler) sign(w http.ResponseWriter, r *http.Request) {
	var in grantInput
	if !h.subStoreDecode(w, r, &in) {
		return
	}
	g, err := in.grant()
	if err != nil {
		h.subStoreFailure(w, err)
		return
	}
	if err := h.validateGrantOptions(in, g); err != nil {
		h.subStoreFailure(w, err)
		return
	}
	issued, err := h.grants.Issue(g)
	if err != nil {
		h.groupResponse(w, err, 200, nil)
		return
	}
	data := map[string]string{"token": issued.Token, "id": issued.ID, "path": grantPath(issued, in.Target, in.Format)}
	if issued.Alias != "" {
		data["shortPath"] = "/share/s/" + issued.Alias + "/" + issued.Token
	}
	h.groupResponse(w, nil, 200, data)
}

// shareNamedParams 解析命名分享的类别、转义名称与可选路径目标。
func shareNamedParams(r *http.Request, raw []string) (string, []string, bool) {
	if len(raw) < 2 {
		return "", nil, false
	}
	kind := raw[1]
	if kind != "sub" && kind != "col" && kind != "file" {
		return "", nil, false
	}
	p, err := escapedSubStoreParts(r, 2)
	if err != nil || len(p) < 1 || len(p) > 2 || r.Method != "GET" {
		return kind, nil, false
	}
	return kind, p, true
}

// namedShare 仅分发命名分享，保留旧的 ID 分享入口。每次访问均核销，包括缓存命中。
func (h *Handler) namedShare(w http.ResponseWriter, r *http.Request, raw []string) bool {
	kind, p, ok := shareNamedParams(r, raw)
	if !ok {
		if kind == "" {
			return false
		}
		h.accessLog.record(false, "", "")
		http.NotFound(w, r)
		return true
	}
	if !h.validateShareModeRequest(w, r, kind, p) {
		h.accessLog.record(false, "", "")
		return true
	}
	if !h.grants.Consume(kind, p[0], r.URL.Query().Get("token")) {
		h.accessLog.record(false, "", "")
		http.NotFound(w, r)
		return true
	}
	h.accessLog.record(true, kind, p[0])
	h.serveGrant(w, r, kind, p)
	return true
}

// serveGrant 公开分享不得触发管理员强制刷新或覆盖来源。
func (h *Handler) serveGrant(w http.ResponseWriter, r *http.Request, kind string, p []string) {
	q := r.URL.Query()
	if q.Get("check") != "" {
		h.subStoreFailure(w, errSubStoreUnsupported)
		return
	}
	q.Del("noCache")
	q.Del("refresh")
	r = r.Clone(r.Context())
	r.URL.RawQuery = q.Encode()
	switch kind {
	case "sub":
		h.subStoreDownload(w, r, append([]string{"download"}, p...))
	case "col":
		h.collectionDownload(w, r, p)
	case "file":
		if strings.TrimSpace(q.Get("format")) != "" {
			h.subStoreFailure(w, errSubStoreUnsupported)
			return
		}
		rec, err := h.store.subStoreGet("files", p[0])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h.subStoreExport(w, r, rec, "text")
	}
}
