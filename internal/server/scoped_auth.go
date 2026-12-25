package server

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/script-hub-org/script-hub/internal/manager"
)

// authorizeScopedToken 校验受限 Bearer 令牌并仅放行其绑定资源的最小请求集。
func (s *Server) authorizeScopedToken(w http.ResponseWriter, r *http.Request, token string) bool {
	if s.apiTokens == nil {
		return false
	}
	now := time.Now()
	rec, err := s.apiTokens.lookup(token, now)
	if errors.Is(err, errScopedNotFound) {
		return false
	}
	if err != nil {
		writeScopedUnavailable(w)
		return true
	}
	if !s.scopedBindingValid(rec) {
		return false
	}
	if !scopedPathAllowed(r, rec) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return true
	}
	if err := s.apiTokens.touch(rec.Digest, now); err != nil {
		writeScopedUnavailable(w)
		return true
	}
	r = r.WithContext(manager.WithScopedAutomation(r.Context()))
	s.dispatchScoped(w, r, rec.Role)
	return true
}

// scopedRoleKey 仅为唯一主管理员角色返回当前管理密钥，旧子站记录不再有效。
func (s *Server) scopedRoleKey(role string) string {
	if role != sessionRoleMain {
		return ""
	}
	return s.cfg.ManagerBackendKey
}

// scopedBindingValid 校验令牌绑定主管理员角色且与当前主密钥代际仍然匹配。
func (s *Server) scopedBindingValid(rec scopedTokenRecord) bool {
	key := s.scopedRoleKey(rec.Role)
	if key == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(rec.KeyDigest), []byte(scopedKeyDigest(key))) == 1
}

// scopedPathAllowed 仅允许精确资源路径的 GET 以及写令牌的条件 PUT。
func scopedPathAllowed(r *http.Request, rec scopedTokenRecord) bool {
	if r.URL.RawPath != "" || r.URL.Opaque != "" || r.URL.RawQuery != "" {
		return false
	}
	if r.URL.Path != "/api/v1/"+rec.Kind+"/"+rec.ResourceID {
		return false
	}
	if r.Method == http.MethodGet {
		return true
	}
	return r.Method == http.MethodPut && rec.Permission == "write"
}

// dispatchScoped 将已限权的主管理员受限令牌请求交给唯一 Studio 处理器。
func (s *Server) dispatchScoped(w http.ResponseWriter, r *http.Request, role string) {
	if role != sessionRoleMain || s.management == nil {
		http.NotFound(w, r)
		return
	}
	s.management.Studio(w, r)
}
