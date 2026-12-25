// Package studio 提供 Stepout 管理工作台的嵌入式静态资源服务。
package studio

import (
	_ "embed"
	"net/http"
	"strconv"
)

// 这四个变量由 go:embed 在编译期写入，运行时不读取磁盘，也不依赖外网资源。
//
//go:embed index.html
var indexHTML []byte

//go:embed studio.css
var studioCSS []byte

//go:embed studio.js
var studioJS []byte

//go:embed qr.js
var qrJS []byte

//go:embed favicon.svg
var faviconSVG []byte

//go:embed icons.svg
var iconsSVG []byte

// staticAsset 描述一个工作台静态资源的响应内容与媒体类型。
type staticAsset struct {
	body        []byte
	contentType string
}

// ServeHTTP 响应 /studio/ 首页及 /studio/* 自有静态资源。
// 仅允许 GET 与 HEAD，所有响应均附带严格的同源安全头。
func ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if !isReadMethod(r.Method) {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "不支持的请求方法", http.StatusMethodNotAllowed)
		return
	}
	asset, ok := assetFor(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeAsset(w, r, asset)
}

// isReadMethod 判断请求方法是否为只读的 GET 或 HEAD。
func isReadMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

// assetFor 按精确路径白名单选择静态资源，未知路径与路径穿越一律拒绝。
func assetFor(path string) (staticAsset, bool) {
	switch path {
	case "/studio", "/studio/":
		return staticAsset{body: indexHTML, contentType: "text/html; charset=utf-8"}, true
	case "/studio/studio.css":
		return staticAsset{body: studioCSS, contentType: "text/css; charset=utf-8"}, true
	case "/studio/studio.js":
		return staticAsset{body: studioJS, contentType: "text/javascript; charset=utf-8"}, true
	case "/studio/qr.js":
		return staticAsset{body: qrJS, contentType: "text/javascript; charset=utf-8"}, true
	case "/studio/favicon.svg":
		return staticAsset{body: faviconSVG, contentType: "image/svg+xml; charset=utf-8"}, true
	case "/studio/icons.svg":
		return staticAsset{body: iconsSVG, contentType: "image/svg+xml; charset=utf-8"}, true
	default:
		return staticAsset{}, false
	}
}

// setSecurityHeaders 写入禁止内联脚本、禁止嵌套与禁止缓存的响应头。
func setSecurityHeaders(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Cache-Control", "no-store")
}

// writeAsset 写出静态资源正文，HEAD 请求只返回等价的响应头。
func writeAsset(w http.ResponseWriter, r *http.Request, asset staticAsset) {
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(asset.body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(asset.body)
}
