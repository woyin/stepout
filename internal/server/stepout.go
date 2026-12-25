package server

import (
	"github.com/script-hub-org/script-hub/internal/manager"
	"github.com/script-hub-org/script-hub/internal/studio"
	"net"
	"net/http"
	"strings"
)

// configureStore 为统一架构建立唯一管理器、业务数据根与调度器，旧密钥只作兼容别名。
func (s *Server) configureStore(cfg manager.Config) error {
	if cfg.Concurrency == 1 && cap(s.conversions) == 1 {
		cfg.Gate = s.conversions
	}
	root, err := resolveBusinessRoot(cfg.DataDir)
	if err != nil {
		return err
	}
	state, err := loadBackendState(s.cfg)
	if err != nil {
		return err
	}
	cfg.DataDir = root
	s.management, err = manager.New(cfg)
	if err != nil {
		return err
	}
	s.setBackendState(state)
	return nil
}

// ServeHTTP 在旧站解析原始 URI 前按域名分发，不重写转换请求。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := requestHost(r.Host)
	if r.URL.Path == "/healthz" {
		s.router.ServeHTTP(w, r)
		return
	}
	switch s.classifyHost(host) {
	case hostStudio:
		if s.studioRoute(w, r) {
			return
		}
		if r.URL.Path == "/" {
			redirectStudioRoot(w, r)
			return
		}
		s.router.ServeHTTP(w, r)
	case hostLegacy:
		s.serveLegacyHost(w, r)
	case hostHub:
		s.serveHubHost(w, r)
	default:
		http.NotFound(w, r)
	}
}

// requestHost 规范化请求主机名并去掉端口。
func requestHost(raw string) string {
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		host = raw
	}
	return strings.ToLower(host)
}

// studioRoute 仅从授权头选取资源凭据，不将密钥写入浏览器地址栏。
func (s *Server) studioRoute(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.URL.Path == "/studio":
		redirectStudioRoot(w, r)
	case strings.HasPrefix(r.URL.Path, "/studio/"):
		studio.ServeHTTP(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/v1/"):
		s.privateAPI(w, r)
	default:
		return false
	}
	return true
}

// rejectSpaceHeader 拒绝统一架构下已废弃的空间选择头，避免任何命名空间歧义或越权。
func rejectSpaceHeader(w http.ResponseWriter, r *http.Request) bool {
	if len(r.Header.Values(healthSpaceHeader)) == 0 {
		return false
	}
	http.Error(w, "space header not supported", http.StatusBadRequest)
	return true
}

// privateAPI 拒绝来自其他域的管理请求，先分发认证接口再校验凭证。
func (s *Server) privateAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if rejectSpaceHeader(w, r) {
		return
	}
	if s.handleAuthRoute(w, r) {
		return
	}
	if s.handlePasskeyPublic(w, r) {
		return
	}
	if s.handleHealthReport(w, r) {
		return
	}
	if s.rejectAmbiguousHealthAdmin(w, r) {
		return
	}
	if s.authenticatePrivate(w, r) {
		return
	}
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

// handleAdminPrivate 处理唯一主管理域的后台路由、Backend 凭据与自动化令牌接口。
func (s *Server) handleAdminPrivate(w http.ResponseWriter, r *http.Request) bool {
	if isPasskeyPath(r.URL.Path) {
		s.handlePasskeyAdmin(w, r)
		return true
	}
	if s.handleBackendRoute(w, r) {
		return true
	}
	if s.handleScopedAdmin(w, r, sessionRoleMain) {
		return true
	}
	if s.management != nil {
		s.management.Studio(w, r)
		return true
	}
	return false
}
