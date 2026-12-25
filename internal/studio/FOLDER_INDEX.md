# internal/studio 文件夹索引

工作台前端静态资源，通过 `go:embed` 编译进二进制，运行时不读磁盘、不依赖外网，严格 CSP（禁止内联脚本/样式与 eval）。

- `studio.go`：`ServeHTTP` 提供静态资源，仅 GET/HEAD、拒绝未知路径与穿越路径，组装严格 CSP 与缓存响应头；`/studio` 与 `/` 的 307 跳转由 `internal/server` 负责。
- `index.html` / `studio.css` / `studio.js`：单一管理工作台视图（登录、订阅、组合、文件、规则转换与配置检查、分享与令牌、最近访问、我的与系统），不提供空间切换也不发送 `X-Stepout-Space`；Backend 独立 API 域/凭据与公开分享源通过 `GET/PUT /api/v1/backend` 读写，分享链接优先使用通过校验且与管理域同源的 `publicOrigin`，否则回退 `location.origin`。
- `qr.js` / `QR-NOTICE.md`：离线二维码生成（MIT 来源，`window.StepoutQR` 接口），通过 `go:embed` 以精确路由 `/studio/qr.js` 提供；导出弹窗与令牌页结果仅在用户显式操作时本地绘制，关闭/退出/超时清除，不访问外网或浏览器存储。
- `studio_test.go` / `studio32_test.go`：静态资产、CSP、路径拒绝、工作台契约、第 32 批统一导出弹窗与入口 URL 契约回归（含 goja 纯函数测试、无内联/远程依赖扫描）。
