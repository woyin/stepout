package server

import (
	"net/http"
	"strings"
)

// hostKind 表示请求主机在统一架构中的角色。
type hostKind int

const (
	hostUnknown hostKind = iota
	hostStudio
	hostLegacy
	hostHub
)

// normalizeHost 规范化配置主机名为小写并去掉端口，便于精确比较。
func normalizeHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	return requestHost(trimmed)
}

// legacyEndpointActive 判断旧 Backend 域名是否独立启用且不与管理域或 Hub 域冲突。
func (s *Server) legacyEndpointActive() (string, string) {
	key, rawHost := s.backendEndpoint()
	host := normalizeHost(rawHost)
	studio := normalizeHost(s.cfg.StudioHost)
	hub := normalizeHost(s.cfg.HubHost)
	if host == "" || host == studio || (hub != "" && host == hub) {
		return key, ""
	}
	return key, host
}

// classifyHost 依据配置主机别名精确判定请求角色，未配置管理域时仅保留开发回退。
func (s *Server) classifyHost(host string) hostKind {
	studio := normalizeHost(s.cfg.StudioHost)
	hub := normalizeHost(s.cfg.HubHost)
	_, legacy := s.legacyEndpointActive()
	if studio == "" {
		return classifyOpenHost(host, hub, legacy)
	}
	return classifyStrictHost(host, studio, hub, legacy)
}

// classifyOpenHost 在未配置管理域时优先保留 Hub 与旧域别名，其余主机回退工作台。
func classifyOpenHost(host, hub, legacy string) hostKind {
	if legacy != "" && host == legacy && host != hub {
		return hostLegacy
	}
	if hub != "" && host == hub {
		return hostHub
	}
	return hostStudio
}

// classifyStrictHost 在配置管理域后仅允许管理域、Hub 域与旧域别名，其余一律拒绝。
func classifyStrictHost(host, studio, hub, legacy string) hostKind {
	if host == studio {
		return hostStudio
	}
	if hub != "" && host == hub {
		return hostHub
	}
	if legacy != "" && host == legacy {
		return hostLegacy
	}
	return hostUnknown
}

// redirectStudioRoot 仅对 GET 与 HEAD 发出固定相对地址的 307 跳转。
func redirectStudioRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	http.Redirect(w, r, "/studio/", http.StatusTemporaryRedirect)
}

// serveLegacyHost 仅在旧 Backend 域名开放公开分享与旧密钥兼容业务入口。
func (s *Server) serveLegacyHost(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/share/") {
		if s.management == nil {
			http.NotFound(w, r)
			return
		}
		s.management.ServeHTTP(w, r)
		return
	}
	key, _ := s.legacyEndpointActive()
	if s.management != nil && key != "" && s.management.ServeLegacyBackend(w, r, key) {
		return
	}
	http.NotFound(w, r)
}

// serveHubHost 仅在转换域开放公开转换页、转换 API 与能力端点，拒绝管理与分享入口。
func (s *Server) serveHubHost(w http.ResponseWriter, r *http.Request) {
	if s.hubBlockedPath(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	s.router.ServeHTTP(w, r)
}

// hubBlockedPath 判断路径是否属于 Hub 域禁止访问的管理、分享、工作台或命名空间入口。
func (s *Server) hubBlockedPath(path string) bool {
	for _, prefix := range []string{"/manage", "/share", "/studio", "/api/v1"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	key, _ := s.backendEndpoint()
	for _, secret := range []string{s.cfg.ManagerBackendKey, key} {
		if secret != "" && (path == "/"+secret || strings.HasPrefix(path, "/"+secret+"/")) {
			return true
		}
	}
	return false
}
