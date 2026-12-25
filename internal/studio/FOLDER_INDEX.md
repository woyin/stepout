# internal/studio 文件夹索引

工作台前端静态资源，通过 `go:embed` 编译进二进制，运行时不读磁盘、不依赖外网，严格 CSP（禁止内联脚本/样式与 eval）。

- `studio.go`：`ServeHTTP` 提供静态资源，仅 GET/HEAD、拒绝未知路径与穿越路径，组装严格 CSP 与缓存响应头；`/studio` 与 `/` 的 307 跳转由 `internal/server` 负责。
- `index.html` / `studio.css` / `studio.js`：单一管理工作台视图（登录、订阅、组合、文件、规则转换与配置检查、分享与令牌、最近访问、我的与系统），不提供空间切换也不发送 `X-Stepout-Space`；Backend 独立 API 域/凭据与公开分享源通过 `GET/PUT /api/v1/backend` 读写，分享链接优先使用通过校验且与管理域同源的 `publicOrigin`，否则回退 `location.origin`。
- 第40–42批紧凑卡片：订阅/组合/文件统一 `article.resource-card.compact-card`（左标 + 粗体名 + 单行来源副标题 + 右侧更多操作/编辑/展开快捷操作三图标）；第一层（更多操作，文档流内展开）按类型收纳既有能力，第二层（展开快捷操作或触控横滑 `|dx|>40px` 且 `|dy|<30px`）为蓝「克隆副本」/绿「导出配置 JSON」/红「删除」；订阅/组合卡片主体 `role="button" tabindex="0"`，Enter/空格打开 `clientDialog`，文件卡片主体不可点击；按钮维护 `aria-expanded`，无弹窗时 Esc 收起全部卡片层、切换视图收起，操作层不使用绝对定位浮层，三档零水平溢出。
- 客户端弹窗四开关（每次打开重置为仅「在网页中预览」开启）：`clientOptUnsupported`→`includeUnsupportedProxy=true`（Surfboard/Quantumult X/Surge Mac 省略可安全提示字段后输出节点，Clash 系/JSON 原样保留，其他目标仍 422 `unsupported_proxy_not_includable`，语义/安全字段永不省略）、`clientOptPretty`→`prettyYaml=true`（Clash/Mihomo/Stash/Egern 改 2 空格块缩进）、`clientOptNoFlow`→`noFlow=true`（省略 `Subscription-Userinfo`，`/api/v1/sub/flow` 带真值返回 400 `NO_FLOW_INFO`）、`clientOptWebPreview` 仅前端（关闭时「查看」走管理 GET 下载、不发 `check=1`/个人链接）；前三项按固定顺序追加、默认省略、不写浏览器存储。
- 卡片第二层蓝/绿按钮分别调用 `POST /api/v1/clone`（`{type:'sub'|'col'|'file',resource,name}`，成功刷新列表并 toast）与 `GET /api/v1/config-export?type=&resource=`（blob 下载清理后的 `<名称>.json`）；下载内容含敏感配置，界面与文档须提醒按敏感数据保管；文件卡片无客户端列表/个人链接。
- `qr.js` / `QR-NOTICE.md`：离线二维码生成（MIT 来源，`window.StepoutQR` 接口），通过 `go:embed` 以精确路由 `/studio/qr.js` 提供；导出弹窗与令牌页结果仅在用户显式操作时本地绘制，关闭/退出/超时清除，不访问外网或浏览器存储。
- `studio_test.go` / `studio32_test.go`：静态资产、CSP、路径拒绝、工作台契约、第 32 批统一导出弹窗与入口 URL 契约回归（含 goja 纯函数测试、无内联/远程依赖扫描）。
- `studio35_test.go`：第 35 批客户端列表 16 行固定顺序、卡片精简与统一交互、个人长期链接 API 契约、按需检查、无批量请求、分享打开不重发/替换确认、个人链接撤销确认、Safari 剪贴板兜底与异步隔离的静态及 goja 交互回归。
- `compact_ui_test.go`：第40批紧凑卡片 DOM/脚本/CSS 契约（三图标、两层操作、克隆/配置导出接线、四开关默认与参数顺序、主题色、无 innerHTML/localStorage）与 goja 参数顺序实跑。
- `icons.svg` / `ICONS-NOTICE.md` / `icons_test.go`：同源 SVG 雪碧图（卡片/弹窗/导航图标 `<use href="/studio/icons.svg#...">`）、来源与许可说明、路由响应头/结构/自包含回归。
- 第35批工作台操作要点：卡片快捷按钮为「复制通用链接 / 编辑 / 刷新 / 更多」（组合无刷新），卡片主体点击/Enter/空格打开 `clientDialog` 16 行客户端列表，行内「查看 / 复制 / 二维码」按需单次请求；「专属分享授权」打开不发 POST，既有分享须确认「确认替换」，组合隐藏旧分享区块；个人链接复制/二维码/撤销按需且默认掩码、30 秒/关闭/切换/退出清除；高级导出位于折叠的「高级导出（模板 / 完整配置 / 下载）」内；严格 CSP、无浏览器存储、无外网请求。
