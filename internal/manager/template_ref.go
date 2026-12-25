package manager

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// errTemplateRef 表示订阅引用的模板文件失效或不可用，禁止静默回退默认模板。
var errTemplateRef = errors.New("template file reference is invalid")

type scopedAutomationKey struct{}

// WithScopedAutomation 标记请求来自自动化受限令牌，用于限制模板文件引用变更。
func WithScopedAutomation(ctx context.Context) context.Context {
	return context.WithValue(ctx, scopedAutomationKey{}, true)
}

// scopedAutomation 判断当前请求是否来自自动化受限令牌。
func scopedAutomation(ctx context.Context) bool {
	v, _ := ctx.Value(scopedAutomationKey{}).(bool)
	return v
}

const (
	templateTokenMissing = "missing"
	templateTokenInvalid = "invalid"
)

// templateContentToken 依据文件资源内容生成模板依赖令牌，非本地文件视为失效。
func templateContentToken(r Record) string {
	if r.Kind != "files" || r.Spec.Source != "local" {
		return templateTokenInvalid
	}
	return "c:" + digest(r.Spec.Content)
}

// templateTokenForRecordLocked 依据磁盘引用文件计算订阅模板依赖令牌。
func (s *Store) templateTokenForRecordLocked(r Record) string {
	if r.Kind != "subscriptions" || r.Spec.TemplateFileID == "" {
		return ""
	}
	ref, err := s.getRaw(r.Spec.TemplateFileID)
	if err != nil {
		return templateTokenMissing
	}
	return templateContentToken(ref)
}

// templateTokenForMetaLocked 依据索引元数据计算订阅模板依赖令牌。
func (s *Store) templateTokenForMetaLocked(m resourceMeta) string {
	if m.Summary.Kind != "subscriptions" || m.TemplateFileID == "" {
		return ""
	}
	ref, ok := s.index[m.TemplateFileID]
	if !ok {
		return templateTokenMissing
	}
	if ref.Summary.Kind != "files" || ref.Summary.Source != "local" {
		return templateTokenInvalid
	}
	return "c:" + ref.ContentDigest
}

// validateTemplateRefLocked 校验订阅引用的模板文件存在且为同空间本地文件。
func (s *Store) validateTemplateRefLocked(kind string, spec Spec) error {
	if kind != "subscriptions" || spec.TemplateFileID == "" {
		return nil
	}
	ref, err := s.getRaw(spec.TemplateFileID)
	if err != nil {
		return fmt.Errorf("%w: template file does not exist", ErrInvalid)
	}
	if ref.Kind != "files" {
		return fmt.Errorf("%w: templateFileId must reference a file", ErrInvalid)
	}
	if ref.Spec.Source != "local" {
		return fmt.Errorf("%w: template file must be local", ErrInvalid)
	}
	if ref.Spec.TemplateFileID != "" {
		return fmt.Errorf("%w: template file cannot reference another file", ErrInvalid)
	}
	return nil
}

// templateTargetSupported 判断目标格式是否使用 profile 模板。
func templateTargetSupported(target string) bool {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "", "clash", "mihomo", "stash", "surge":
		return true
	}
	return false
}

// saveRecordLocked 校验模板引用并写入资源，保持调用方分支数量稳定。
func (s *Store) saveRecordLocked(r *Record) error {
	if err := s.validateTemplateRefLocked(r.Kind, r.Spec); err != nil {
		return err
	}
	r.TemplateDigest = s.templateTokenForRecordLocked(*r)
	return s.put(*r)
}

// decodeScopedUpdate 解码原生更新请求并拒绝自动化令牌新增或更换模板文件引用。
func (h *Handler) decodeScopedUpdate(w http.ResponseWriter, r *http.Request, kind, id string, spec *Spec) bool {
	if !h.decode(w, r, spec) {
		return false
	}
	if !scopedAutomation(r.Context()) {
		return true
	}
	old, err := h.store.Get(kind, id)
	if err != nil {
		h.storeError(w, err)
		return false
	}
	if old.Spec.TemplateFileID != spec.TemplateFileID {
		h.error(w, http.StatusForbidden, "automation token cannot add or change template file reference")
		return false
	}
	return true
}

// applySubStoreTemplateFields 应用兼容扁平字段并解析模板文件引用。
func applySubStoreTemplateFields(doc subStoreDocument, spec *Spec) error {
	if err := applySubStoreFlatFields(doc, spec); err != nil {
		return err
	}
	if _, ok := doc["templateFileId"]; ok {
		ref, err := subStoreString(doc, "templateFileId")
		if err != nil {
			return err
		}
		spec.TemplateFileID = ref
	}
	return nil
}

// resolveTemplate 在模板支持的导出目标解析引用文件内容，失效时明确报错。
func (h *Handler) resolveTemplate(r Record, target string) (string, error) {
	if r.Spec.TemplateFileID == "" {
		return r.Spec.Template, nil
	}
	if !templateTargetSupported(target) {
		return "", nil
	}
	if h.store == nil {
		return "", errTemplateRef
	}
	ref, err := h.store.Get("files", r.Spec.TemplateFileID)
	if err != nil || ref.Kind != "files" || ref.Spec.Source != "local" || ref.Spec.TemplateFileID != "" {
		return "", errTemplateRef
	}
	return ref.Spec.Content, nil
}
