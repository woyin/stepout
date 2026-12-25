package manager

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/script-hub-org/script-hub/internal/groups"
)

// configExportFormat 标识可重建的单资源配置导出文档格式。
const configExportFormat = "stepout-config"

// configExportVersion 是配置导出文档的当前版本号。
const configExportVersion = 1

// configExportNameLimit 限制导出附件名中的资源名称字节数。
const configExportNameLimit = 120

// resourceCloneRequest 描述克隆接口的严格 JSON 请求体。
type resourceCloneRequest struct {
	Type     string `json:"type"`
	Resource string `json:"resource"`
	Name     string `json:"name"`
}

// resourceCloneResponse 是克隆成功返回的最小裸 JSON 响应，不回显资源正文。
type resourceCloneResponse struct {
	Type string `json:"type"`
	Name string `json:"name"`
	ID   string `json:"id,omitempty"`
}

// configExportDocument 是单资源配置 JSON 文档，仅包含可重建的业务配置。
type configExportDocument struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Type     string          `json:"type"`
	Resource json.RawMessage `json:"resource"`
}

// resourceCloneTypeValid 判断克隆或导出类型是否在支持的白名单内。
func resourceCloneTypeValid(kind string) bool {
	return kind == "sub" || kind == "col" || kind == "file"
}

// resourceCloneKind 把对外类型映射到内部资源类别。
func resourceCloneKind(kind string) string {
	switch kind {
	case "sub":
		return "subscriptions"
	case "file":
		return "files"
	}
	return ""
}

// resourceCloneStudio 处理仅主管理员同源调用的资源克隆接口。
func (h *Handler) resourceCloneStudio(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.RawPath != "" || r.URL.Opaque != "" || r.URL.RawQuery != "" {
		h.error(w, http.StatusBadRequest, "clone request must not carry encoded path or query")
		return
	}
	if scopedAutomation(r.Context()) {
		h.error(w, http.StatusForbidden, "resource clone requires primary admin")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.method(w)
		return
	}
	var req resourceCloneRequest
	if !h.decode(w, r, &req) {
		return
	}
	if !resourceCloneTypeValid(req.Type) || req.Resource == "" {
		h.error(w, http.StatusBadRequest, "invalid clone request")
		return
	}
	cloneResp, err := h.cloneResource(req)
	if err != nil {
		h.resourceCloneError(w, err)
		return
	}
	h.json(w, http.StatusCreated, cloneResp)
}

// cloneResource 按类型执行订阅、文件或组合的克隆并返回最小响应。
func (h *Handler) cloneResource(req resourceCloneRequest) (resourceCloneResponse, error) {
	out := resourceCloneResponse{Type: req.Type, Name: req.Name}
	if req.Type == "col" {
		if err := h.cloneCollection(req.Resource, req.Name); err != nil {
			return out, err
		}
		return out, nil
	}
	record, err := h.store.CloneResource(resourceCloneKind(req.Type), req.Resource, req.Name)
	if err != nil {
		return out, err
	}
	out.Name = record.Spec.Name
	out.ID = record.ID
	return out, nil
}

// cloneCollection 以现有组合为模板创建同名以外的新组合，不继承稳定身份。
func (h *Handler) cloneCollection(source, newName string) error {
	if h.groups == nil {
		return errors.New("collection storage unavailable")
	}
	src, ok := h.groups.Get(source)
	if !ok {
		return ErrNotFound
	}
	src.Name = newName
	if err := h.groups.Create(src); err != nil {
		if errors.Is(err, groups.ErrGroupExists) || errors.Is(err, groups.ErrGroupLimit) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

// resourceCloneError 把克隆错误映射为不泄露内部细节的状态码。
func (h *Handler) resourceCloneError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		h.error(w, http.StatusNotFound, "resource not found")
	case errors.Is(err, ErrConflict), errors.Is(err, groups.ErrGroupExists):
		h.error(w, http.StatusConflict, "resource name already exists")
	case errors.Is(err, errConfigExportTemplate):
		h.error(w, http.StatusUnprocessableEntity, "config export template reference unavailable")
	case errors.Is(err, ErrInvalid):
		h.error(w, http.StatusBadRequest, "invalid resource clone request")
	case errors.Is(err, ErrLimit), errors.Is(err, groups.ErrGroupLimit):
		h.error(w, http.StatusInsufficientStorage, "management data limit exceeded")
	default:
		h.error(w, http.StatusInternalServerError, "resource operation failed")
	}
}

// CloneResource 在同一存储中原子克隆订阅或文件，生成新 ID 且拒绝同名覆盖。
func (s *Store) CloneResource(kind, sourceID, newName string) (Record, error) {
	if kind != "subscriptions" && kind != "files" {
		return Record{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, err := s.cloneSpecLocked(kind, sourceID, newName)
	if err != nil {
		return Record{}, err
	}
	id, err := s.uniqueResourceIDLocked()
	if err != nil {
		return Record{}, err
	}
	record := Record{ID: id, Kind: kind, Spec: spec, UpdatedAt: time.Now().UTC()}
	if err := s.saveRecordLocked(&record); err != nil {
		return Record{}, err
	}
	return record, nil
}

// cloneSpecLocked 在持锁状态下读取源资源、校验克隆名称并检查重名占用。
func (s *Store) cloneSpecLocked(kind, sourceID, newName string) (Spec, error) {
	src, err := s.get(sourceID)
	if err != nil {
		return Spec{}, err
	}
	if src.Kind != kind {
		return Spec{}, ErrNotFound
	}
	spec := src.Spec
	spec.Name = newName
	if err := validateCloneSpec(kind, spec); err != nil {
		return Spec{}, err
	}
	if s.cloneNameTakenLocked(kind, newName) {
		return Spec{}, ErrConflict
	}
	return spec, nil
}

// validateCloneSpec 校验克隆目标名称与资源规格是否合法。
func validateCloneSpec(kind string, spec Spec) error {
	if kind == "subscriptions" && strings.Contains(spec.Name, "/") {
		return fmt.Errorf("%w: subscription name cannot contain slash", ErrInvalid)
	}
	return ValidateSpec(kind, spec)
}

// cloneNameTakenLocked 判断同类资源中是否已存在同名或同 ID 别名占用。
func (s *Store) cloneNameTakenLocked(kind, name string) bool {
	for id, meta := range s.index {
		if meta.Summary.Kind == kind && (meta.Summary.Name == name || id == name) {
			return true
		}
	}
	return false
}

// uniqueResourceIDLocked 生成当前存储未占用的 32 位十六进制资源 ID。
func (s *Store) uniqueResourceIDLocked() (string, error) {
	for attempt := 0; attempt < 8; attempt++ {
		token, err := randomToken()
		if err != nil {
			return "", err
		}
		id := token[:32]
		if _, exists := s.index[id]; !exists {
			return id, nil
		}
	}
	return "", errors.New("cannot allocate resource id")
}

// resourceConfigExportStudio 处理仅主管理员同源调用的单资源配置 JSON 下载。
func (h *Handler) resourceConfigExportStudio(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.RawPath != "" || r.URL.Opaque != "" {
		h.error(w, http.StatusBadRequest, "invalid config export path")
		return
	}
	if scopedAutomation(r.Context()) {
		h.error(w, http.StatusForbidden, "config export requires primary admin")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		h.method(w)
		return
	}
	kind, resource, ok := parseConfigExportQuery(w, r, h)
	if !ok {
		return
	}
	doc, name, err := h.buildConfigExport(kind, resource)
	if err != nil {
		h.resourceCloneError(w, err)
		return
	}
	payload, err := json.Marshal(doc)
	if err != nil {
		h.error(w, http.StatusInternalServerError, "config export failed")
		return
	}
	h.writeConfigExport(w, kind, name, payload)
}

// parseConfigExportQuery 严格校验导出查询仅含单值 type 与 resource。
func parseConfigExportQuery(w http.ResponseWriter, r *http.Request, h *Handler) (string, string, bool) {
	query := r.URL.Query()
	if len(query) != 2 {
		h.error(w, http.StatusBadRequest, "config export requires type and resource")
		return "", "", false
	}
	kindList, okType := query["type"]
	resourceList, okResource := query["resource"]
	if !okType || !okResource || len(kindList) != 1 || len(resourceList) != 1 {
		h.error(w, http.StatusBadRequest, "invalid config export query")
		return "", "", false
	}
	if !resourceCloneTypeValid(kindList[0]) || resourceList[0] == "" {
		h.error(w, http.StatusBadRequest, "invalid config export query")
		return "", "", false
	}
	return kindList[0], resourceList[0], true
}

// errConfigExportTemplate 表示导出时无法安全展开订阅引用的本地模板文件。
var errConfigExportTemplate = errors.New("config export template reference unavailable")

// configExportInlineTemplateLimit 是内联模板允许的最大字节数，与规格校验保持一致。
const configExportInlineTemplateLimit = 1 << 20

// buildConfigExport 读取资源并生成仅含业务配置的导出文档与资源名称。
func (h *Handler) buildConfigExport(kind, resource string) (configExportDocument, string, error) {
	doc := configExportDocument{Format: configExportFormat, Version: configExportVersion, Type: kind}
	if kind == "col" {
		if h.groups == nil {
			return doc, "", errors.New("collection storage unavailable")
		}
		g, ok := h.groups.Get(resource)
		if !ok {
			return doc, "", ErrNotFound
		}
		raw, err := json.Marshal(g)
		if err != nil {
			return doc, "", errors.New("config export failed")
		}
		doc.Resource = raw
		return doc, g.Name, nil
	}
	record, err := h.store.Get(resourceCloneKind(kind), resource)
	if err != nil {
		return doc, "", err
	}
	spec, err := h.configExportSpec(kind, record.Spec)
	if err != nil {
		return doc, "", err
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return doc, "", errors.New("config export failed")
	}
	doc.Resource = raw
	return doc, spec.Name, nil
}

// configExportSpec 把订阅引用的本地模板展开为内联模板并移除内部文件 ID，纯内联模板保持不变。
func (h *Handler) configExportSpec(kind string, spec Spec) (Spec, error) {
	if kind != "sub" || spec.TemplateFileID == "" {
		return spec, nil
	}
	if spec.Template != "" {
		return Spec{}, errConfigExportTemplate
	}
	content, err := h.configExportTemplateContent(spec.TemplateFileID)
	if err != nil {
		return Spec{}, err
	}
	spec.Template = content
	spec.TemplateFileID = ""
	return spec, nil
}

// configExportTemplateContent 读取同存储本地模板文件正文并校验可安全内联的边界条件。
func (h *Handler) configExportTemplateContent(fileID string) (string, error) {
	if h.store == nil {
		return "", errConfigExportTemplate
	}
	ref, err := h.store.Get("files", fileID)
	if err != nil || ref.Kind != "files" || ref.Spec.Source != "local" || ref.Spec.TemplateFileID != "" {
		return "", errConfigExportTemplate
	}
	if len(ref.Spec.Content) > configExportInlineTemplateLimit {
		return "", ErrLimit
	}
	return ref.Spec.Content, nil
}

// writeConfigExport 以安全附件名写出配置 JSON，禁止缓存与内容嗅探。
func (h *Handler) writeConfigExport(w http.ResponseWriter, kind, name string, payload []byte) {
	fileName := configExportFilename(kind, name)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", buildAttachmentDisposition(fileName))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

// configExportFilename 生成官方风格的配置附件名并清理危险字符。
func configExportFilename(kind, name string) string {
	label := kind
	if kind == "col" {
		label = "collection"
	}
	return "sub-store_" + label + "_" + sanitizeExportName(name) + ".json"
}

// sanitizeExportName 移除控制字符与路径分隔符并限制 UTF-8 字节长度。
func sanitizeExportName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\\:*?"<>|`, r) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		out = "resource"
	}
	return truncateExportName(out, configExportNameLimit)
}

// truncateExportName 按 UTF-8 边界截断导出名称。
func truncateExportName(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}
	return name[:cut]
}

// asciiExportName 生成仅含可见 ASCII 的附件名回退值。
func asciiExportName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		out = "resource"
	}
	return out
}

// buildAttachmentDisposition 组合 ASCII 回退名与 UTF-8 百分号编码附件名。
func buildAttachmentDisposition(fileName string) string {
	fallback := asciiExportName(fileName)
	return "attachment; filename=\"" + fallback + "\"; filename*=UTF-8''" + url.PathEscape(fileName)
}
