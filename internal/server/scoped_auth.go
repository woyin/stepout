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

// scopedRoleKey 返回角色当前有效的管理密钥，子站未启用时返回空串。
func (s *Server) scopedRoleKey(role string) string {
	if role == sessionRoleMain {
		return s.cfg.ManagerBackendKey
	}
	if role != sessionRoleSubstore {
		return ""
	}
	key, _, secondary := s.spaceSnapshot()
	if secondary == nil {
		return ""
	}
	return key
}

// scopedBindingValid 校验令牌绑定的命名空间与管理密钥代际仍然匹配。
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

// dispatchScoped 将已限权的受限令牌请求交给对应空间的现有 Studio 处理器。
func (s *Server) dispatchScoped(w http.ResponseWriter, r *http.Request, role string) {
	if role == sessionRoleMain {
		if s.management == nil {
			http.NotFound(w, r)
			return
		}
		s.management.Studio(w, r)
		return
	}
	_, _, secondary := s.spaceSnapshot()
	if secondary == nil {
		http.NotFound(w, r)
		return
	}
	secondary.Studio(w, r)
}
