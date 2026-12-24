package server

import (
	"crypto/subtle"
	"errors"
	"github.com/script-hub-org/script-hub/internal/manager"
	"github.com/script-hub-org/script-hub/internal/studio"
	"net"
	"net/http"
	"path/filepath"
	"strings"
)

// configureStores 让旧站各自保留密钥和资源，冷转换共用同一个额度。
func (s *Server) configureStores(cfg manager.Config) error {
	if cfg.Concurrency == 1 && cap(s.conversions) == 1 {
		cfg.Gate = s.conversions
	}
	root := cfg.DataDir
	cfg.DataDir = filepath.Join(root, "main")
	var err error
	s.management, err = manager.New(cfg)
	if err != nil {
		return err
	}
	key, host, err := loadSpaceSettings(s.cfg)
	if err != nil {
		return err
	}
	s.setSpaceState(key, host, nil)
	if key == "" {
		return nil
	}
	if cfg.BackendKey == key || host == "" || s.cfg.StudioHost == host {
		return errors.New("Sub-Store requires a distinct key and host")
	}
	cfg.BackendKey = key
	cfg.DataDir = filepath.Join(root, "substore")
	secondary, err := manager.New(cfg)
	if err != nil {
		return err
	}
	s.setSpaceState(key, host, secondary)
	return nil
}

// ServeHTTP 在旧站解析原始 URI 前按域名分发，不重写转换请求。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := requestHost(r.Host)
	if r.URL.Path == "/healthz" {
		s.router.ServeHTTP(w, r)
		return
	}
	_, subHost, secondary := s.spaceSnapshot()
	if secondary != nil && host == subHost {
		secondary.ServeHTTP(w, r)
		return
	}
	if s.allowStudio(host) && s.studioRoute(w, r) {
		return
	}
	if s.rejectHub(host) {
		http.NotFound(w, r)
		return
	}
	s.router.ServeHTTP(w, r)
}

// requestHost 规范化请求主机名并去掉端口。
func requestHost(raw string) string {
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		host = raw
	}
	return strings.ToLower(host)
}

// allowStudio 判断当前主机是否允许访问工作台入口。
func (s *Server) allowStudio(host string) bool {
	return s.cfg.StudioHost == "" || host == s.cfg.StudioHost
}

// rejectHub 判断主机名是否被允许访问主站路由。
func (s *Server) rejectHub(host string) bool {
	return s.cfg.HubHost != "" && host != s.cfg.HubHost && host != s.cfg.StudioHost
}

// studioRoute 仅从授权头选取资源命名空间，不将密钥写入浏览器地址栏。
func (s *Server) studioRoute(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.URL.Path == "/studio":
		http.Redirect(w, r, "/studio/", http.StatusTemporaryRedirect)
	case strings.HasPrefix(r.URL.Path, "/studio/"):
		studio.ServeHTTP(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/v1/"):
		s.privateAPI(w, r)
	default:
		return false
	}
	return true
}

// privateAPI 拒绝来自其他域的管理请求，旧接口继续单独校验密钥。
func (s *Server) privateAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if ok && token != "" {
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.ManagerBackendKey)) == 1 {
			if s.handleMainPrivate(w, r) {
				return
			}
		}
		key, _, secondary := s.spaceSnapshot()
		if secondary != nil && key != "" && subtle.ConstantTimeCompare([]byte(token), []byte(key)) == 1 {
			secondary.Studio(w, r)
			return
		}
	}
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

// handleMainPrivate 处理主管理员的子站命名空间路由与空间配置接口。
func (s *Server) handleMainPrivate(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Stepout-Space") == "substore" {
		_, _, secondary := s.spaceSnapshot()
		if secondary == nil {
			http.NotFound(w, r)
			return true
		}
		secondary.Studio(w, r)
		return true
	}
	if s.handleSpaces(w, r) {
		return true
	}
	if s.management != nil {
		s.management.Studio(w, r)
		return true
	}
	return false
}
