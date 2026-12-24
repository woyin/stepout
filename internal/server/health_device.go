package server

import (
	"net/http"
	"strings"

	"github.com/script-hub-org/script-hub/internal/manager"
)

// 设备健康反馈路由的精确路径与空间选择头常量。
const (
	healthDevicesPath = "/api/v1/health-devices"
	healthReportPath  = "/api/v1/health-report"
	healthSpaceHeader = "X-Stepout-Space"
)

// isHealthDeviceAdminPath 判断路径是否属于设备健康管理端点或其子路径。
func isHealthDeviceAdminPath(path string) bool {
	if path == healthDevicesPath {
		return true
	}
	return strings.HasPrefix(path, healthDevicesPath+"/")
}

// isHealthDevicePath 判断路径是否为设备健康相关端点。
func isHealthDevicePath(path string) bool {
	return isHealthDeviceAdminPath(path) || path == healthReportPath
}

// healthRequestAmbiguous 拒绝带原始路径、查询串或重复鉴权与空间头的歧义请求。
func healthRequestAmbiguous(r *http.Request) bool {
	if r.URL.RawPath != "" || r.URL.Opaque != "" || r.URL.RawQuery != "" {
		return true
	}
	if len(r.Header.Values("Authorization")) > 1 {
		return true
	}
	return len(r.Header.Values(healthSpaceHeader)) > 1
}

// healthSpaceValue 返回经过校验的空间选择值，未知取值返回 false。
func healthSpaceValue(r *http.Request) (string, bool) {
	space := r.Header.Get(healthSpaceHeader)
	if space == "" || space == "substore" {
		return space, true
	}
	return "", false
}

// writeHealthBadRequest 返回歧义或非法空间请求的 400 响应。
func writeHealthBadRequest(w http.ResponseWriter) {
	http.Error(w, "ambiguous request", http.StatusBadRequest)
}

// rejectAmbiguousHealthAdmin 在鉴权前只拒绝歧义管理请求，不提前分发到设备处理器。
func (s *Server) rejectAmbiguousHealthAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !isHealthDeviceAdminPath(r.URL.Path) {
		return false
	}
	if healthRequestAmbiguous(r) {
		writeHealthBadRequest(w)
		return true
	}
	if _, ok := healthSpaceValue(r); !ok {
		writeHealthBadRequest(w)
		return true
	}
	return false
}

// healthReportHandler 按空间头选择设备上报使用的处理器，空间禁用返回 404。
func (s *Server) healthReportHandler(r *http.Request) (*manager.Handler, int) {
	space, ok := healthSpaceValue(r)
	if !ok {
		return nil, http.StatusBadRequest
	}
	if space == "" {
		if s.management == nil {
			return nil, http.StatusNotFound
		}
		return s.management, 0
	}
	_, _, secondary := s.spaceSnapshot()
	if secondary == nil {
		return nil, http.StatusNotFound
	}
	return secondary, 0
}

// handleHealthReport 处理仅允许设备 Bearer 的独立上报端点，不走管理员鉴权。
func (s *Server) handleHealthReport(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != healthReportPath {
		return false
	}
	if healthRequestAmbiguous(r) {
		writeHealthBadRequest(w)
		return true
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}
	handler, status := s.healthReportHandler(r)
	if status != 0 {
		http.Error(w, http.StatusText(status), status)
		return true
	}
	handler.DeviceHealth(w, r)
	return true
}

// healthAdminIDValid 校验单个设备 ID 路径片段只含安全字符且长度受限。
func healthAdminIDValid(id string) bool {
	if id == "" || len(id) > 128 || strings.ContainsAny(id, "/\\") {
		return false
	}
	for _, c := range id {
		if !healthIDRune(c) {
			return false
		}
	}
	return true
}

// healthIDRune 判断设备 ID 字符是否属于字母数字或下划线连字符。
func healthIDRune(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// healthAdminRouteValid 仅接受集合路径或单 ID 路径，拒绝尾斜杠与多级路径。
func healthAdminRouteValid(path string) bool {
	if path == healthDevicesPath {
		return true
	}
	id, found := strings.CutPrefix(path, healthDevicesPath+"/")
	return found && healthAdminIDValid(id)
}
