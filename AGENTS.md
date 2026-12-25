# AGENTS.md — Stepout 后续 AI Agent 开发规范

本文件约束所有后续 AI Agent 与自动化任务。修改代码前先读本文件；项目级规则优先于全局规则。

## 1. 产品与硬件硬约束

- **纯 Go 单进程**：生产只运行一个 Go 二进制，不引入 Node.js、外部转换服务、额外数据库进程、第二台 Machine 或 swap。
- **部署规格**：Fly.io 单台 shared-cpu-1x / 256 MB（区域 SJC 圣何塞）；`cpus = 1`、`memory_mb = 256`，数据落在单个 `/data` Volume。
- **内存目标**：`GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`（运行时软目标，需用整机内存与压测校准，不得以 Go 堆指标代替整机指标）。
- **并发保护**：冷转换同时只放行 1 个（`MAX_CONCURRENT_CONVERSIONS=1`）；重型预览、导出、刷新与备份共用受控额度；队列只保存小型描述符，生产必须显式设置 `MANAGER_CONCURRENCY=1`、`MANAGER_MAX_QUEUE=4`，超限早拒绝并返回 429/503 + `Retry-After`。代码默认值见 `internal/config/config.go`（当前更宽），不得以默认值放宽生产硬约束。缓存命中、`/healthz` 走独立受限通道；组合任务在同一额度内展开，禁止递归等待自己的名额。
- **容量边界**：限制请求体、解压后字节、节点数、单行长度、YAML 复杂度、输出与临时文件；超限明确报错，不得截断后发布。

## 2. 架构与目录职责

| 目录 | 职责与边界 |
|---|---|
| `internal/server` | HTTP 入口、可信 Host 精确分发（scripthub 仅公开转换、substore 旧域仅分享与旧密钥兼容、stepout 管理域）、单业务存储根解析（`store_layout.go` 原地复用 substore/main/root 并拒绝多根冲突，根层认证文件保留）、`/api/v1/*` 私有 API 鉴权、`GET/PUT /api/v1/backend` 独立 Backend 凭据与公开分享源、持久登录会话与自动化受限令牌、流式响应与刷新限流。旧路径必须在 SPA 回退和路径清理之前处理，保留 RawPath/RawQuery/重复参数/尾斜杠/方法/请求体/UA；`/share/p/*` 由 manager 公开只读路由经管理域与旧域提供、Hub 域拒绝。 |
| `internal/manager` | 单业务存储上的资源存储与原生管理 API、配置版本历史与条件写入、Sub-Store 兼容读写接口（`compat.go`、`compat_model.go`、`compat_process.go`）、旧 Backend 密钥内部安全别名（`backend_alias.go`，仅旧域 API/download）、旧 `/manage/<key>/` 书签同源 307 到 `/studio/`、源更新保护/回退、组合订阅、分享令牌签发、个人长期只读链接（`personal_link.go`、`personal_http.go`、`personal_lifecycle.go`，独立加密存储与资源生命周期失效）、内存最近访问、备份恢复、Gist 动作、调度与指标。两套 API 共用同一资源身份，兼容写入必须让原生 API 可见；配置静态检查见 `config_check*.go`。 |
| `internal/scriptvm` | 内嵌 Goja 执行用户 JavaScript（过滤、节点操作、文件与响应脚本），补齐受控宿主 API；不承诺任意 Node.js 模块兼容。 |
| `internal/profile` | 订阅与完整配置的流式导出（Clash/Mihomo、Surge、Loon、Shadowrocket、Egern、URI 等及第35批 6 个纯节点目标）与响应头处理；纯节点目标无 profile 渲染，明确拒绝而不降级。 |
| `internal/groups` | 组合订阅（collections）持久化、字段校验、`process` 数组校验与子订阅聚合。 |
| `internal/grants` | 限次/限时分享令牌授权记录、摘要校验、原子计数与撤销。 |
| `internal/subextras` | Sub-Store 扩展数据持久化：artifacts、settings、archives；目录 0700、文件 0600、最大 8 MiB、原子写入、并发安全。 |
| `internal/flowinfo` | 解析并聚合 `Subscription-Userinfo` 流量与到期信息。 |
| `internal/gistsync` | GitHub Gist 发布、备份与恢复的受限 HTTP 客户端。 |
| `internal/studio` | 工作台前端静态资源，通过 `go:embed` 编译进二进制，运行时不读磁盘、不依赖外网；第40批起为紧凑卡片（图标+名称+单行副标题+更多/编辑/展开三图标）与文档流两层操作（第一层按类型收纳分享/复制通用链接/刷新/预览/节点/历史/流量/高级导出，第二层克隆副本/导出配置 JSON/删除，支持触控横滑与 Esc 收起）；订阅/组合卡片主体 Enter/空格打开 16 行客户端列表（查看/复制/二维码按需请求，文件卡片主体不可点击）、卡片直接复制通用链接、专属分享授权显式确认替换与个人链接/二维码按需签发；客户端弹窗四开关（含不支持的协议/更易读的 YAML/不查询订阅流量信息/在网页中预览）按固定顺序追加参数，克隆与配置 JSON 按钮接入 `/api/v1/clone`、`/api/v1/config-export`。 |
| `internal/quality` | AST 质量门禁：复杂度、导出项中文注释、新增函数注释率、覆盖率与基线继承校验。 |
| `internal/subscription`、`internal/rewrite`、`internal/rule`、`internal/cache`、`internal/httpclient`、`internal/ssrf` 等 | 节点解析/处理/导出（第35批 `client_*.go` 含 surfboard/quantumultx/singbox/json/surgemac/v2ray 专用渲染与 32 MiB/8 MiB 输出上限）、命名模板与去重（`name_template.go`）、重写与规则转换、缓存、HTTP 与 SSRF 防护等基础能力。 |

## 3. API 契约表

### 3.1 原生管理 API（`/manage/<key>/api/*`）

| 路径 | 方法 | 说明 |
|---|---|---|
| `/manage/<key>/` | GET / HEAD | 合法主密钥校验后固定同源 307 跳转 `/studio/`（不携带密钥/查询串、不读取 Host、空正文）；其他方法 405，无效密钥 404。 |
| `/manage/<key>/api/capabilities` | GET | 返回订阅处理与导出能力说明。 |
| `/manage/<key>/api/subscriptions` | GET / POST | 列出/新建订阅资源（`{spec:...}` DTO）。 |
| `/manage/<key>/api/subscriptions/<id>` | GET / PUT / DELETE | 读取（带 ETag）/条件更新（必须 `If-Match`，缺失 428、过期 409）/删除。 |
| `/manage/<key>/api/{subscriptions|files}/<id>/versions` | GET | 返回裸版本元数据数组与当前资源一致的 ETag；不含正文/URL/请求头/凭据。 |
| `/manage/<key>/api/{subscriptions|files}/<id>/versions/<version>/restore` | POST | 必须带当前 `If-Match` 恢复历史版本并生成新版本；跨资源/未知版本 404。 |
| `/manage/<key>/api/subscriptions/<id>/refresh` | POST | 强制刷新并记录运行状态。 |
| `/manage/<key>/api/subscriptions/<id>/export` | GET | 按目标格式流式导出。 |
| `/manage/<key>/api/subscriptions/<id>/share` | POST / DELETE | 创建/撤销分享链接。 |
| `/manage/<key>/api/files`、`.../files/<id>[/*]` | 同上 | 固定文件资源；文件不接受节点处理；`export` 返回文本，禁止以 HTML/JS 执行。 |
| `/manage/<key>/api/status`、`/metrics`、`/backup-status` | GET | 资源状态、运行指标、备份状态。 |
| `/manage/<key>/api/backups` | GET / POST | 列出/生成一致性快照（最多 5 份、合计/单包上限 64 MiB；仅含 manifest 与订阅/文件资源 JSON，不含组合、令牌、扩展数据、会话或版本历史）。 |
| `/manage/<key>/api/backups/<name>` | GET | 下载 tar.gz 快照（含敏感凭据）。 |
| `/manage/<key>/api/restore` | POST | 上传 `application/gzip` 快照恢复（独立校验、恢复前安全快照后原子替换；保留资源 ID 与分享摘要，刷新 updatedAt/ETag）。 |

旧域名边界：`substore.woyin.me` 仅开放 `/share/*`（含 `/share/p/*` 个人长期只读链接）与 `/<旧 Backend 密钥>/{api,download}/*`（内部安全别名到唯一主存储，保留 RawPath/查询/请求体）；`/manage/*`、`/studio/*`、`/api/v1/*`、`/`、`/api/convert`、`/formats`、`/version` 与主密钥路径返回 404。`scripthub.woyin.me` 仅开放公开转换（`/`、`/api/convert`、`/formats`、`/version`、`/file/_start_/…/_end_/`），拒绝 `/manage`、`/share`、`/studio`、`/api/v1` 与两把密钥前缀；未知 Host 404，`/healthz` 全局可用。旧 Backend 密钥不再拥有主管理权限：不能登录、访问 `/api/v1/*`、Passkey、自动化令牌、Backend 凭据、审计或原生 `/manage`，仅按既有兼容契约访问旧域 API/download（其中 `/api/storage` 与 `/api/utils/backup` 含业务敏感数据）。

### 3.2 工作台 API（`/api/v1/*`）

仅管理域可用，`Authorization: Bearer <主管理密钥>` 或主角色会话 Cookie；单业务存储，不再有主/子站命名空间切换。响应默认 `Cache-Control: no-store`。任何 `/api/v1/*` 请求带 `X-Stepout-Space` 头一律返回 400 `space header not supported`；旧 `/api/v1/spaces` 与 `/api/v1/spaces/substore` 已下线返回 404。

| 路径 | 方法 | 说明 |
|---|---|---|
| `/api/v1/backend` | GET / PUT | 仅主管理员同源（跨源 403、其他方法 405 + `Allow: GET, PUT`、未知字段/多文档/空更新 400）；返回裸 `{host,key,enabled,publicOrigin}`，永不回显主密钥。PUT 支持 `{key}`、`{rotate:true}`（不可与 `key` 同用）、`{host}`、`{publicOrigin}`；校验失败不落盘。`key` 必须 32–128 位 URL-safe 且不等于主密钥；`host` 非空且不得等于管理域或 Hub 域；`publicOrigin` 仅允许空（回退可信工作台同源）或与管理域精确同源，拒绝旧域/Hub/未知域、路径、查询、碎片与用户信息。持久化到管理数据根层 `stepout-spaces.json`（0600、原子替换）并热更新内存，不重建存储或调度器、不切换业务目录。 |
| `/api/v1/*` | * | 映射到唯一管理存储的 `/manage/<key>/api/*`；额外支持 `collections`、`collection`、`tokens`、`token`、`sub/flow/:name`、`download/collection/...`。 |
| `/api/v1/auth/login` | POST | 仅同源主管理密钥（旧 Backend 密钥返回 401）；签发 HttpOnly/SameSite=Strict 会话 Cookie（HTTPS 下 Secure），`remember` 持久化 30 天，否则会话级 Cookie；响应 `{"ok":true,"role":"main"}`。 |
| `/api/v1/auth/logout` | POST | 同源撤销当前服务端会话并清 Cookie，旧 Cookie 重放失效。 |
| `/api/v1/auth/sessions` | GET | 仅主角色；返回 `{sessions, currentSessionId}`，含 `id/role/current/createdAt/expiresAt/device`。旧 `substore` 角色会话与令牌不再有效。 |
| `/api/v1/auth/sessions/<id>` | DELETE | 同源撤销指定登录设备会话；跨角色 404，撤销当前会话同时清 Cookie。 |
| `/api/v1/api-tokens` | GET / POST | 列出/签发自动化令牌（POST 同源；明文仅返回一次，列表不含明文）。 |
| `/api/v1/api-tokens/<id>` | DELETE | 同源撤销自动化令牌。 |
| `/api/v1/access-log` | GET | 返回单存储最近命名下载鉴权记录裸数组（仅内存、最多 100 条、新到旧）。 |
| `/api/v1/config-check` | POST | 管理域私有配置静态检查（仅 POST、同源、`application/json`、受重型请求额度限制）；请求 `{format,content}`，返回裸 `{valid,issues,truncated}`。 |
| `/api/v1/clone` | POST | 仅主管理员同源克隆订阅/文件/组合：严格单 JSON `{type:"sub"|"col"|"file",resource,name}`，成功 201 裸 `{type,name,id?}`（组合无 id），未知 404、同类同名 409、非法 400、额度 507；不复制 ID/分享/版本/个人链接/授权/审计。 |
| `/api/v1/config-export` | GET | 仅主管理员同源单资源配置 JSON 下载：严格单值 `type` 与 `resource`；返回 `application/json` 附件 `sub-store_<sub|collection|file>_<清理名>.json`，文档 `{format:"stepout-config",version:1,type,resource}` 不含 ID/授权/历史；订阅本地模板引用展开为内联 `template` 并移除 `templateFileId`（失效/远程 422、超限 507，不泄露内容）；下载内容含敏感配置，须按敏感数据保管。 |
| `/api/v1/subscriptions/<id>/nodes` | GET | 管理域私有节点预览：严格查询参数 `page/pageSize/q/protocol/source/stage`，返回白名单节点与固定步骤统计，不返回连接凭据。 |
| `/api/v1/restore/preview` | POST | 恢复预检：复用真实恢复校验，只读返回 `{subscriptions,files,added,changed,removed,unchanged,fingerprint}`，不写资源/快照。 |
| `/api/v1/personal-links` | POST / DELETE | 仅主管理员同源个人长期只读链接签发/撤销：严格单 JSON `{type:"sub"|"col",resource:...}`（未知字段/多文档/非法类型/缺失资源固定拒绝），POST 裸 `{path:"/share/p/<opaque>/<token>"}`、DELETE 裸 `{ok:true}`，自动化令牌/跨源 403、旧 Backend 密钥 401、旧域管理写入 404；文件不支持；公开 `GET /share/p/<opaque>/<token>` 仅允许单值 `target`、`format=nodes`、`includeUnsupportedProxy`、`prettyYaml`/`pretty-yaml`、`noFlow`（缺省 auto/nodes，选项默认为空），拒绝 `check/refresh/noCache/name/url/content/$options`、`format=profile`、重复值与未知参数，不核销授权。 |
| `/api/v1/audit` | GET | 唯一存储最近 200 条脱敏写操作审计（仅管理员，裸 `{items:[...]}` 新到旧）；不含路径、资源名、正文、IP 或令牌。 |
| `/api/v1/notifications` | GET / PATCH | 读取/局部更新单存储通知配置；响应脱敏，仅同源，POST 等其他方法 405。 |
| `/api/v1/health-devices`、`/api/v1/health-devices/<id>` | GET / POST / DELETE | 设备健康反馈管理：列出脱敏统计、签发仅交付一次的设备令牌、按 ID 撤销。 |
| `/api/v1/health-report` | POST | 客户端设备主动上报自身探测结果；仅独立设备 Bearer 令牌（非管理密钥或自动化令牌），统一单存储；带 `X-Stepout-Space` 头返回 400。 |
| `/api/v1/gist/backup`、`/api/v1/gist/restore`、`/api/v1/gist/publish` | POST | Gist 快照备份、恢复与成品发布；令牌可由请求体或 `GIST_TOKEN` 提供。 |
| `/studio`、`/studio/` | GET / HEAD | 管理域 `/` 与 `/studio` 均 307 到 `/studio/`（其他方法 405）；`/studio/` 为工作台 SPA（`go:embed` 静态资源，严格 CSP，仅可信 Host 可访问）。旧 `/manage/<key>/` 也 307 到 `/studio/`。 |

### 3.3 Sub-Store 兼容写入 API（`/{key}/api/*`、`/manage/<key>/api/*`）

统一 JSON 包装：成功 `{"status":"success","data":...}`；失败 `{"status":"failed","error":{"code","type","message"}}`。JSON 请求必须 `Content-Type: application/json`；名称在同类资源内唯一；支持原生 ID 作为名称别名；条件写入支持 `If-Match`；批量 PUT 替换唯一业务存储中的对应资源集合，不再有跨站/跨空间隔离。`internal/subextras` 已提供扩展存储层，下表扩展路由由 `manager` 按契约接入。旧域 `substore.woyin.me` 仅通过旧 Backend 密钥经 `/<legacyKey>/api/*` 与 `/<legacyKey>/download/*` 到达同一存储。

| 路径 | 方法 | 说明 |
|---|---|---|
| `/api/subs` | GET / POST / PUT | 列出订阅（不含敏感正文）/新建/全量替换（`[]`）。 |
| `/api/sub/:name` | GET / PATCH / DELETE | 读取/局部合并（保留未提交字段）/删除；`raw=1` 可下载原始 JSON。 |
| `/api/collections` | GET / POST / PUT | 列出/新建/全量替换组合订阅。 |
| `/api/collection/:name` | GET / PATCH / DELETE | 读取/局部合并/删除组合。 |
| `/api/files` | GET / POST / PUT | 列出文件（列表不返回 `content`）/新建/全量替换。 |
| `/api/file/:name` | GET / PATCH / DELETE | GET 导出纯文本；PATCH 合并；DELETE 删除（`mode` 仅接受 `permanent`）。 |
| `/api/wholeFile/:name` | GET | 读取完整文件文档（含 `content`）；PATCH/DELETE 返回 405。 |
| `/api/wholeFiles` | GET | 列出完整文件文档；仅支持 GET。 |
| `/api/tokens` | GET | 列出令牌授权（不返回明文；含独立 `id`、`deviceName`、`lastUsedAt`、可选 `alias`）。 |
| `/api/tokens/:id` | DELETE | 按独立授权 ID 撤销令牌（单存储统一授权）。 |
| `/api/token` | POST | 签发限次/限时令牌，可带 `deviceName` 与可选 `alias`（必须搭配随机令牌，不可同时提交自定义 `token`）；带别名时响应返回 `shortPath: "/share/s/{alias}/{token}"`，明文仅交付一次。 |
| `/api/token/:token` | DELETE | 兼容旧入口：按明文令牌撤销。 |
| `/api/artifacts` | GET / POST / PUT | 列出/创建/全量替换扩展产物（按 `name` 唯一）。 |
| `/api/artifact/:name` | GET / PATCH / DELETE | 读取/局部合并/删除产物。 |
| `/api/sync/artifacts` | GET / POST | 产物同步契约；不得自动探测、预取或无条件重试，网络中断先核对版本/摘要。 |
| `/api/settings` | GET / PATCH | 读取/局部更新扩展设置。 |
| `/api/archives` | GET / POST | 列出/创建归档记录。 |
| `/api/storage` | GET | 返回唯一业务存储完整数据快照（subscriptions/collections/files/artifacts/settings/archives，含敏感内容；不是用量/限额指标）。 |
| `/api/utils/backup` | GET | 仅 GET；`action=upload` 上传或 `action=download` 从 Gist 恢复整站备份；恢复先校验再原子替换，不自动重试，POST 返回 405。 |
| `/api/access-log` | GET | 唯一存储最近命名下载鉴权记录裸数组（仅内存、最多 100 条、新到旧）。 |
| `/api/sub/flow/:name` | GET | 查询订阅流量/到期信息。 |
| `/download/:name[/:target]`、`/download/collection/:name[/:target]` | GET | 兼容下载入口；目标可由路径、`platform`/`target` 或 UA 推断。导出查询参数 `url/content/$options/source/sourceType/sourceName/process` 返回 422。 |

**`process` 数组支持范围**

- 元素必须是对象；`disabled:true` 的操作跳过并保留；`type` 必须为字符串。
- `Regex Filter`：`args.regex` 为字符串数组，`args.keep` 为布尔，映射到原生 `Include`（keep=true）或 `Exclude`。
- `Regex Rename Operator`：`args.regex` 为 `[{expr, now}]`（或字符串项），追加到 `Rename`。
- `Regex Delete Operator`：`args.regex` 列表替换为空串后追加到 `Rename`。
- `Sort Operator`：设置 `Sort=true`。
- `Script Filter` / `Script Operator`：仅当 `args.mode` 为空或 `"script"` 且 `args.content` 为非空字符串时写入 `Script`；`mode="link"` 或缺少内容返回 422 `UNSUPPORTED_FEATURE`。
- 其他已启用 `type` 返回 422；顶层不支持字段（`mergeSources`、`proxy`、`ignoreFailedRemoteSub`、`ignoreFailedRemoteFile`、`responseTransformers`、`agePublicKey`、`sourceType`、`sourceName` 等非空值）返回 422；文件仅支持 `type=text`；订阅名称不得包含 `/`。

### 3.4 D1/D2 已实现限制与隐私边界

- **源回退与阈值**：`RefreshPolicy` 支持 `disableStale`、`maxDropPercent`（0 或 1–99）、`maxStaleSeconds`（0 或 1–2592000）。拒绝空正文、HTML 错误页、不可解析订阅及严格超过阈值的节点骤减（`(last-current)*100 > maxDropPercent*last`，等于边界允许）。仅在非强制、`disableStale=false`、缓存可用且请求未取消（超时允许）时回退到最后有效副本；`maxStaleSeconds` 只能缩短基础保留期，不能延长；强制刷新仍校验并拒绝超阈值骤减，不回退。源正文上限 8 MiB、失败重试冷却 30 秒；分享下载不得强制刷新或覆盖来源。
- **配置版本**：配置变化/恢复生成版本，分享变化不生成；每资源最多 20 个版本、单项压缩 2 MiB、全局 16 MiB，按最旧裁剪并保护刚写入/被替换版本；元数据不含正文/URL/请求头/凭据，版本历史不进入整站备份。
- **会话与设备**：`/api/v1/auth/*` 仅主管理密钥可登录与使用；会话存储根层 `stepout-sessions.json`（0600、最多 256 条、读取上限 512 KiB），只保存会话 ID 摘要与设备描述；旧 HMAC Cookie 迁移为持久会话且已撤销记录不重建；持久化 `substore` 角色会话在加载时被过滤；旧 Backend 密钥不能登录；主密钥轮换/变更后旧会话失效。
- **分享/下载令牌**：`deviceName` 最多 128 字节，自定义 token 最多 512 字节；仅返回一次明文；列表含独立随机 ID/设备名/最近使用时间；支持按 ID 撤销并保留按明文撤销旧入口；单存储统一授权，管理域与旧域分享共用同一计数，授权记录最多 100000 条；命名分享每次访问（含缓存命中）核销次数并更新 `lastUsedAt`。个人长期只读链接为独立机制（`/share/p/<opaque>/<token>`），不占授权计数、不出现在令牌列表、无过期/次数，撤销走 `/api/v1/personal-links`，详见 §3.11。
- **自动化令牌**：`/api/v1/tokens` 签发参数限定 `kind` 为 `subscriptions|files`、`permission` 为 `read|write`、`days` 1–365、名称 ≤128 字符无控制符、`resourceId` 匹配 `[A-Za-z0-9_-]{1,128}`；令牌 `stp_` 前缀、明文仅一次、只存摘要于根层 `stepout-api-tokens.json`（0600、最多 256 条、文件上限 512 KiB），绑定主角色与主密钥代际；旧 Backend 密钥轮换不影响主自动化令牌。仅允许精确路径 `/api/v1/<kind>/<resourceId>`（禁止查询串/RawPath/Opaque）的 `GET`，以及 `write` 权限带当前 `If-Match` 的 `PUT`；其他路径/方法 403，失效/撤销/过期 401，存储故障 503 + `Retry-After: 1`。**隐私提示**：单资源 `GET` 返回完整 `spec`（含 URL、请求头、脚本/模板、正文与处理配置），只读令牌也可读取全部敏感配置，`write` 令牌可覆盖配置，只能发给可信自动化。
- **最近访问**：`/api/v1/access-log` 仅驻留内存、单存储最多 100 条、重启清空；只记录 `/share/sub|col|file/<name>` 与 `/share/p/<opaque>/<token>` 允许/拒绝尝试，拒绝项不保存用户输入，不是全站持久审计。
- **存储与备份**：唯一业务存储最多 256 个资源、单文档 8 MiB、资源总量受 `MANAGER_MAX_BYTES`（默认 32 MiB）限制；脚本 128 KiB、模板 1 MiB、远程 URL 1–16（文件 1）、请求头最多 32。整站备份仅含 manifest 与订阅/文件资源 JSON，不含组合（含 `_stepoutIdentity`）、个人长期链接凭据（业务根 `personal-links/links.json` 与 `key.bin`）、令牌、扩展数据、会话、版本历史或运行状态；最多 5 份、合计/单包上限 64 MiB；恢复先校验并创建安全快照后原子切换，保留资源 ID 与分享摘要但刷新 updatedAt/ETag；恢复移除或恢复前已陈旧的订阅会失效对应个人链接，保留同一 ID 的个人链接继续有效。
- **前端入口**：管理域 `/` 与 `/studio` 307 到 `/studio/`，`/studio/` 为 `go:embed` SPA，仅 GET/HEAD、严格 CSP、仅可信 Host 可访问；工作台为单一视图，不提供空间切换，也不发送 `X-Stepout-Space`；「分享与令牌」含分享令牌、登录设备、自动化令牌、最近访问，「我的与系统」含状态、备份恢复、Gist、Backend 独立 API 域/凭据与公开分享源管理；旧 `/manage/<key>/` 仅 307 到 `/studio/`，旧内嵌管理页已移除，`/` 转换页保留在 Hub 域。

### 3.5 D3 已实现能力（配置静态检查、命名模板与去重）

- **配置静态检查接口**：仅管理域私有 `POST /api/v1/config-check`（受 `/api/v1/*` 鉴权与同源校验；跨源 403、非 POST 405 且 `Allow: POST`、非 `application/json` 415、未知字段/多余 JSON 文档/格式错误 400、输入超限 413、额度饱和按网关拒绝或超时 504）；旧 `/manage/<key>/api/config-check` 不暴露；工作台的规则转换页提供配置检查。请求体仅允许 `format`（`mihomo` 或 `rules`）与 `content` 两个字段；响应为裸 JSON `{valid,issues:[{severity,line,message}],truncated}`，按行号稳定排序，`issues` 最多 100 条，超出置 `truncated:true`；仅 error 使 `valid:false`；消息不回显配置原文。
- **检查限制**：请求体 4 MiB、正文 512 KiB、单行 4096 字节；YAML 原始节点 20000、嵌套深度 64、别名 128、别名展开后节点 50000；代理 1024、策略组 512、provider 512、规则 2048；超限返回 413。与其他重型请求共用受控额度（`h.acquire`）。
- **检查内容**：`mihomo` 校验根节点映射、`dns` 已知字段类型、`proxies`/`proxy-providers`/`rule-providers`/`proxy-groups` 结构与重名、策略组空组（`include-all`/`include-all-proxies`/`include-all-providers` 可免除）、引用未定义节点/策略组/provider、策略组循环引用，以及 `rules` 中的 `RULE-SET` 规则集引用、CIDR 语法/地址族与目标策略引用（内置 `DIRECT`/`REJECT`/`REJECT-DROP`/`PASS`/`COMPATIBLE`/`GLOBAL` 可用）。`rules` 支持纯文本逐行、YAML 列表与含 `rules` 的映射；括号深度感知逗号拆分；`MATCH`/`FINAL` 必须恰好 2 字段；语法错误与 CIDR 错误为 error，同条件同目标为 warning「规则重复」、同条件异目标为 warning「规则冲突」、`MATCH` 后规则为 warning「不可达」；独立 `rules` 模式不校验目标策略名与规则集定义。
- **命名模板（`processing.nameTemplate`）**：原生资源与组合的 `processing` 选项支持 `nameTemplate` 字符串（兼容写入也可经 `processing` 对象传入，但 Sub-Store `process` 数组不支持命名模板）。占位符仅 `{name}`、`{region}`、`{flag}`、`{index}`（从 01 起两位序号）、`{rate}`；地区由国旗表情、中文名、国家代码与中英文/城市别名表识别，未知地区在模板需要 `{region}`/`{flag}` 时回退原名；渲染结果折叠空白、空结果回退原名、按 UTF-8 边界截断到 512 字节，重名追加稳定序号 ` 2`、` 3` 保证唯一；应用顺序在包含/排除/重命名/去重之后、排序之前。模板最长 512 字节、不得含控制字符、只允许上述占位符（未知占位符或残留花括号拒绝）；校验失败按无效请求拒绝（原生 400，兼容包装 `INVALID_REQUEST`）。重命名最多 32 条、替换文本与正则各最多 1024 字节。
- **去重（`processing.deduplicate`）**：忽略 `name`，按其余全部连接字段的 JSON 身份比较，相同连接只保留首个；在命名模板之前执行，模板不会合并或重新去重节点。`processing.sort` 在模板之后按最终名称稳定排序。当前工作台编辑表单支持 `include`/`exclude`/`rename`/`deduplicate`/`sort`，订阅编辑器还支持 `nameTemplate`。
- **维护测试命令**：`go test -race ./internal/manager -run 'TestConfigCheck'`、`go test -race ./internal/subscription -run 'TestNameTemplate|TestDeduplicate|TestTemplateHelper'`；提交前仍运行 `./scripts/check-quality.sh`。

### 3.6 D4 已实现能力（设备健康反馈与刷新通知）

- **设备健康反馈**：`POST /api/v1/health-report` 仅接受独立设备 Bearer 令牌（`Authorization: Bearer dvc_...`，不是管理密钥或自动化令牌），只允许 POST（其他方法 405 且带 `Allow`）、要求 `Content-Type: application/json`（否则 415）；正文严格单个 JSON 且不得含未知字段，必须同时提供 `ok`（布尔）与 `latencyMs`（整数，裁剪到 0–600000 毫秒），否则 400；正文上限 1 KiB（超限 413）。缺失/未知/已撤销令牌返回 401 + `WWW-Authenticate: Bearer`；每设备 60 秒固定窗口最多 20 次上报，超限 429 + `Retry-After`（至少 1 秒）；存储不可用 503。统一单存储，不再接受 `X-Stepout-Space`（400）。
- **设备管理端**：`GET /api/v1/health-devices` 返回按 ID 排序的脱敏视图 `{id,name,lastSeenAt,checks,successes,medianMs,history}`，`history` 为最近 7 个 UTC 自然日升序 `{day,checks,successes,medianMs}`（无数据补零）；`POST /api/v1/health-devices` 请求 `{"name":...}`，返回 `{"id","token"}`，`dvc_` 明文令牌仅返回一次、服务端只存摘要；`DELETE /api/v1/health-devices/<id>` 撤销，未知 ID 404，`/health-devices/<id>` 其他方法 405。管理端要求管理域鉴权与同源 Origin。
- **设备限制**：单存储最多 128 台设备、设备名 1–128 字节且不得含控制字符；存储文件 `device-health/devices.json`（目录 0700、文件 0600、上限 2 MiB、原子写入）；保留最近 128 个样本、每日 64 个样本与 7 天按天统计；进程内最多缓存 16 个存储实例、32 条分片锁。**语义边界**：设备上报是客户端主动上报自身探测结果（`ok`/`latencyMs` 由客户端提供），不是服务器对订阅源或目标站点的测速/探测；服务端不主动做连通性测试，也不校验数值真实性。
- **刷新通知配置**：`GET /api/v1/notifications` 返回脱敏摘要 `{enabled,webhookConfigured,telegramConfigured,threshold}`（不含地址、Bot token、Chat ID）；`PATCH` 局部更新，缺省字段保留原值、空串清除，校验失败 400；仅同源（跨源 403），非 GET/PATCH 405；旧 `/manage/<key>/api/notifications` 不暴露（404）。配置持久化到 `notify/settings.json`（目录 0700、文件 0600、上限 64 KiB、原子写入）。工作台系统页提供通知设置。
- **通知字段与校验**：`enabled` 布尔；`webhookUrl` 必须为无用户信息的 `https` 地址且 ≤2048 字节；`telegramBotToken` 匹配 `^[0-9]{1,20}:[A-Za-z0-9_-]{10,200}$` 且 ≤256 字节；`telegramChatId` 匹配 `^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,64})$` 且 ≤128 字节；`threshold` 1–6（默认 3）；`enabled=true` 时至少配置一个渠道。
- **通知触发范围（仅已实现）**：刷新连续失败达到阈值时发送 `refresh_failed`，恢复后发送 `refresh_recovered`。订阅刷新成功时复用缓存中的流量信息，剩余流量不超过 10% 时发送 `flow_low`，到期时间在 3 天内或已过期时发送 `flow_expiring`。后两类按资源、事件和 UTC 日期在内存中去重，缺少相应数据时跳过。设备上报不触发通知。消息包含事件、资源短 ID、失败次数和时间，流量与到期提醒分别附带 `remainingPercent` 和 `expiresInDays`，不含资源名、URL、密钥或原始错误。内存去重上限 256、队列长度 8、非阻塞丢弃满队列、网络失败不重试且不影响刷新；出站使用 SSRF 防护传输、5 秒超时、禁止重定向、响应读取上限 4096 字节。
- **维护测试命令**：`go test -race ./internal/manager -run 'TestDeviceHealth'`、`go test -race ./internal/manager -run 'TestNotifications'`；提交前仍运行 `./scripts/check-quality.sh`。

### 3.7 第14–17批已实现能力（转换链接、节点预览、模板绑定、恢复预检、短链别名、审计与压测）

- **多源转换链接与掩码**：工作台转换链接生成旧端点 `/file/_start_/{输入}/_end_/?type=…&target=…[&policy=…]`；多远程 URL 用 `😂` 分隔后整体 `encodeURIComponent`，本地文本用占位地址 `http://local.text` 与 `localtext=`。不得混合远程与本地、单个 URL 不得含 `😂`、多链接首项不得等于占位地址、链接超过 8192 字节拒绝生成；旧端点与 `POST /api/convert` 对多 URL/顺序/重复/百分号/`+`/`&`/`#`/Unicode 输出一致；`localtext` 不缓存，`POST /api/convert` 请求体上限 2 MiB。已保存的源 URL 与自定义 Headers 在编辑表单默认掩码只读，未展开保存时回传原值不清空既有配置；短链接默认掩码、显示 30 秒自动隐藏、退出登录立即清除。掩码不是服务端加密。
- **节点预览与步骤停用**：`GET /api/v1/subscriptions/<id>/nodes` 仅管理域私有（自动化令牌 403；旧 `/manage` 不暴露）。参数仅 `page`（1–1000000）、`pageSize`（1–100，超过 100 且 ≤1000000 裁剪为 100，其余 400）、`q`（≤256 字节无控制符）、`protocol`（≤64 字节小写）、`source`（≥0 整数，0 未知）、`stage`（空或 `filter/rename/deduplicate/template/sort/script`）；未知或重复参数 400。响应裸 `{raw,filtered,duplicates,final,total,page,pageSize,protocols,sources,nodes,steps}`；节点字段仅 `{index,name,protocol,source,rate}`，步骤固定顺序 `filter→rename→deduplicate→template→sort→script` 的 `{id,enabled,before,after}`；`stage` 在指定步骤后截止，`script` 仅在最终或 `stage=script` 执行；多来源 `source` 为 1 起 URL 序号（本地 1），脚本后按完整节点内容保守映射，冲突/未知为 0。`processing.disabledSteps` 仅接受上述六个标识、不得重复，停用只跳过执行并保留原参数。订阅、节点预览与组合订阅导出均遵守 `script` 停用（组合在 `gather` 中跳过 `runScript` 并保留脚本配置）；组合编辑表单提供与订阅一致的六步启停开关，回归见 `TestCollectionDisabledScriptExportAndRestart` 与 `TestAssetsWave18CollectionStepsAndProcessingPreserve`。预览共用重型额度：队列满 503 + `Retry-After: 2`、超时 504、处理失败/无剩余节点 422、未知资源 404。
- **模板文件绑定**：订阅 `spec.templateFileId` 引用同存储 `source=local` 文件；与内联 `template` 互斥、仅订阅可用、目标文件不得再引用模板；非法/不存在/远程返回 400（兼容包装 `INVALID_REQUEST`）。内联 `template` ≤1 MiB；被引用文件受文件资源上限约束。删除被引用文件返回 409。模板仅在导出目标为空/`clash`/`mihomo`/`stash`/`surge` 生效（`format=nodes` 不解析也不套用模板）；引用缺失/变远程/嵌套时导出 422 明确报错，不回退默认模板。模板内容更新或回滚会改变订阅 ETag 并穿透普通/分享/强刷缓存。兼容写入支持 `templateFileId`；自动化令牌 `PUT` 不得新增或更换该字段（403）。
- **恢复预检**：`POST /api/v1/restore/preview` 仅管理域私有、同源、POST（其他 405 + `Allow: POST`）、`Content-Type: application/gzip`（否则 415）、请求体 ≤64 MiB、共用重型额度（队列满 503 + `Retry-After: 2`、超时 504）。校验与真实恢复一致：gzip/tar 完整、仅普通文件、唯一 `manifest.json` `format=1`（旧清单缺 `fingerprint` 允许，存在须匹配实际内容指纹）、条目 `<资源ID>.json` 合法且不重复、≤256 资源、单条 ≤8 MiB、合计 ≤空间 `MANAGER_MAX_BYTES`、记录严格 JSON 无未知字段/多文档、ID 与文件名一致、`Spec` 校验通过、`ShareDigest` 为空或 64 位小写十六进制；非法 400、超限 507。成功返回裸 `{subscriptions,files,added,changed,removed,unchanged,fingerprint}`，不含正文/URL/请求头/凭据；只读，不写资源、不生成安全快照、不留暂存目录；工作台确认后才执行真实恢复。
- **可撤销短链别名**：签发分享令牌可带 `alias`（3–32 字节小写字母/数字/连字符，首尾字母或数字，单存储内唯一）。别名必须搭配随机令牌：与自定义 `token` 同时提交被拒绝；令牌明文仍只返回一次。带别名时签发响应增加 `shortPath: "/share/s/{alias}/{token}"`；列表仅返回 `alias` 与元数据，不返回明文；磁盘只存令牌摘要与别名。`GET /share/s/{alias}/{token}` 必须别名与令牌摘要同时匹配且授权可用，核销一次、更新 `lastUsedAt`、记录最近访问并复用目标导出/缓存；任何不匹配/过期/用尽/撤销/非 GET 统一 404，拒绝访问不记录输入；单存储统一，撤销后别名立即失效且可重新签发；无别名的旧记录可加载但不能走短链。
- **操作审计**：`GET /api/v1/audit` 仅管理员（自动化令牌 403、匿名 401、跨源 403、非 GET 405 + `Allow: GET`），返回裸 `{items:[{at,method,action,status,actor}]}` 新到旧；`at` UTC RFC3339，`action` 固定中文白名单（未知写路由为“写操作”），`actor` 仅 `admin|automation`。仅记录已鉴权进入工作台分发的 `/api/v1/*` `POST/PUT/PATCH/DELETE`，排除 `restore/preview`、`config-check`、`audit` 及读请求/OPTIONS；旧 `/manage` 直接写入、分享下载与未鉴权请求不在范围；不保存路径、资源名/ID、正文、IP、令牌或错误原文。单存储 `audit/operations.json`（目录 0700、文件 0600、≤256 KiB、最近 200 条、32 分片锁、原子替换），重启保留，写入失败忽略不影响业务，不进入整站备份，不是防篡改/全站安全审计。
- **可复现隔离压测**：命令 `scripts/stress/run.sh --short`、`scripts/stress/run.sh --full`、`scripts/stress/run.sh --long`，容器固定 `--network none --cpus 1 --memory 256m --memory-swap 256m`，服务环境 `GOMAXPROCS=1 GOMEMLIMIT=144MiB MAX_CONCURRENT_CONVERSIONS=1 MANAGER_CONCURRENCY=1 MANAGER_MAX_QUEUE=4`，使用唯一临时容器/镜像并清理。第15批长模式实际运行 121.80 s、退出码 0、passed=true：`memory.max`=268435456、`memory.swap.max`=0、`cpu.max`=`100000 100000`、整容器 `memory.peak`=86,224,896 B、服务 `VmHWM`=80,156 kB、采样最大 `VmRSS`=68,288 kB、驱动 `VmHWM`=13,124 kB、`oom_kill` 增量 0、`memory.events` 全 0；长模式导出 13,774 次全 200（命中 10,329，P95 50.13 ms）、刷新 78 次全 200（P95 112.71 ms）、快照 40 次全 201（P95 54.41 ms）、拥塞 200:5/503:3（503 带 `Retry-After=2`）、冷/热分相 冷 200:5/503:5、热 200:10 命中 10；场景 P95 100/500/1000/3000 节点为 7.13/19.01/27.98/73.75 ms，JS 18.94 ms、5000 规则 18.69 ms、1500 节点组合 35.47 ms；`/data` 长模式 9,185,341→10,179,029 B（+993,688，文件 63→71），整轮 +12,403,339 B（文件系统可用 -77,111,296 B）；恢复前后 4 目标 sha256 一致。**限制**：`memory.peak` 含服务/驱动/页缓存，服务内存以 `VmHWM` 近似而非 Go 堆；1 秒采样非瞬时峰值；磁盘为逻辑字节差值；仅回环与合成数据，未覆盖 10000 节点上限、备份超限、人工 OOM、真实外网源、Gist、WebAuthn、设备健康上报；`SSRF_BLOCK_PRIVATE=false` 仅用于容器回环 mock，生产默认 `true` 未验证；容器结果不等同于 Fly.io 生产实测，`oom_kill=0` 仅代表本次运行。
- **维护测试命令**：`go test -race ./internal/subscription -run 'TestProcessStaged|TestOptionsDisabledSteps'`、`go test -race ./internal/manager -run 'TestNodePreview|TestNodeSteps|TestTemplateRef|TestPreviewRestore'`、`go test -race ./internal/grants -run 'TestAlias'`、`go test -race ./internal/server -run 'TestConversionLink|TestShortShare|TestStudioAudit|TestRestorePreviewStudioRoute'`；提交前仍运行 `./scripts/check-quality.sh`。

### 3.8 通行密钥和版本比较

- `GET /api/v1/passkeys` 和 `DELETE /api/v1/passkeys/{id}` 限主管理员。`POST /api/v1/passkeys/{register|login}/{begin|finish}` 走 WebAuthn，注册需主权限并重新校验管理密钥，登录成功复用会话。必须保留固定 RP、严格 Origin、用户验证和一次性挑战。最多 32 条，存于 `stepout-passkeys.json`。
- `GET /api/v1/{subscriptions|files}/{id}/versions/{version}/diff` 返回当前 ETag 和 `{changedFields,addedLines,removedLines}`。字段名限白名单。行数表示历史至当前去掉共同首尾后的变化区间。禁止回显正文和凭据，恢复仍须 If-Match。

### 3.9 第28批统一架构（单存储、Backend API、旧凭据与升级回滚）

- **单一业务存储与原地复用**：进程只创建一套 `manager.New`、一个调度器与一套 `grants` 存储。`internal/server/store_layout.go` 的 `resolveBusinessRoot` 按 `substore` → `main` → `root` 顺序选择唯一含业务数据的目录，默认回退 `<MANAGER_DATA_DIR>/substore`；生产 v8 的 `/data/manager/substore`（8 订阅/5 文件/7 授权/版本/审计/扩展）原样原地复用，`main` 的空 `extras` 与 `runtime/backup-state.json` 不算业务数据，根层 `stepout-sessions.json`、`stepout-api-tokens.json`、`stepout-passkeys.json`、`stepout-spaces.json` 保留在根。业务检测覆盖资源文档（含活动代际）、授权/审计/设备健康/通知/扩展记录，以及嵌套 `collections`、`versions/<id>/*`、`backups`，并采用有界读取避免吞错或跟随软链。
- **冲突保护与启动失败**：若 `substore`、`main`、根目录中有两个及以上包含业务数据，启动明确报错 `multiple management roots contain business data; refusing to overwrite`，不迁移、不删除、不覆盖任一侧文件；仅一侧有数据时复用该侧。
- **旧 Backend 凭据权限**：`SUBSTORE_BACKEND_KEY` 仅用于旧域 `substore.woyin.me` 的 `/<legacyKey>/{api,download}/*` 兼容入口（内部安全别名到主密钥路径，保留 RawPath/查询/请求体，禁止访问根路径与管理页），以及旧域公开 `/share/*` 的同一核销存储；不能登录、不能获得 `/api/v1/*`、Passkey、自动化令牌、Backend 凭据、审计、设备管理或原生 `/manage` 权限。旧域兼容 API 中 `/api/storage` 与 `/api/utils/backup` 属含敏感数据的既有兼容边界。
- **Backend API 与公开分享源**：`GET/PUT /api/v1/backend` 仅主管理员同源，响应裸 `{host,key,enabled,publicOrigin}` 且不回显主密钥；轮换/更新仅原子写入根层 `stepout-spaces.json`（0600）并替换内存状态，不重建存储、调度器或切换数据目录。`host` 不得等于管理域或 Hub 域；`publicOrigin` 仅允许空（回退当前可信工作台同源）或与管理域精确同源，前后端一致拒绝其他域、凭据、路径、查询与片段，避免分享令牌被拼到无关域；校验失败不落盘。旧 `/api/v1/spaces*` 已下线 404。
- **旧空间头拒绝与登录跳转**：任何带 `X-Stepout-Space` 头的 `/api/v1/*` 请求返回 400 `space header not supported`，不再按命名空间路由；`/api/v1/auth/login` 仅接受主管理密钥并签发主角色会话；管理域 `/`、`/studio`、合法 `/manage/<key>/` 均固定同源 307 到 `/studio/`（不携带密钥/查询串），旧内嵌管理页已移除；工作台单一视图无空间切换。
- **转换与配置检查边界**：Script-Hub 域名仅提供公开转换页、`GET/POST /api/convert`、`/formats`、`/version` 与旧 `/file/_start_/…/_end_/`，无后台管理、无分享、无工作台；`/api/v1/`、`/manage`、`/share`、`/studio` 与密钥前缀返回 404。配置静态检查仅管理域私有 `POST /api/v1/config-check`（见 §3.5），旧 `/manage/<key>/api/config-check` 不暴露。
- **升级与回滚**：升级不搬迁数据、不改写既有资源/授权/版本/审计文件；轮换只新增或更新根层 `stepout-spaces.json`。新代码仅按需新增业务根 `personal-links/`（0700 目录、`links.json`/`key.bin` 0600）并在 `collections/groups.json` 为组合写入 `_stepoutIdentity`（不改旧字段，v8 代码保留未知 JSON 字段）。配置格式兼容 v8 的 `subStoreKey`/`subStoreHost` 与可选 `publicOrigin`；回退 v8 镜像前先备份整个 `/data/manager`（含 `stepout-spaces.json`、业务根 `personal-links/` 与 `collections/groups.json`），同一目录布局可被 v8 读取；回退后 `/api/v1/personal-links` 与 `/share/p/...` 不再由旧代码提供（旧分享/令牌仍可用），重新升级可沿用原 `personal-links/` 目录。生产回归判据：`/api/v1/subscriptions` 8、`/files` 5、`/tokens` 7、版本/审计/扩展保留、旧分享 200、个人链接签发/读取/撤销、重启前后计数一致；两侧均有数据时拒绝启动且两侧文件摘要不变。
- **维护测试命令**：`go test -race ./internal/server -run 'TestUnifiedArchitectureContract|TestBackend|TestStoreLayout|TestHostRouting|TestLegacy|TestShortShare'`、`go test -race ./internal/manager -run 'TestLegacyCompatStudioVersionAndAuditReuse|TestStudioGrantLegacyVisibilityReuse'`；提交前仍运行 `./scripts/check-quality.sh`。

### 3.10 第31–33批多目标导出、兼容检查、签发与核销、二维码

- **导出入口与 target/format**：管理域私有 `GET /api/v1/subscriptions/<id>/export`、`GET /api/v1/download/collection/<encodeURIComponent(name)>`（旧 `/manage/<key>/api/subscriptions/<id>/export` 同样标记私有管理导出）；旧兼容 `/download/<name>[/<target>]`、`/download/collection/<name>[/<target>]` 与分享 `/share/sub|col|file/<name>`、`/share/s/<alias>/<token>` 接受同一组 `target`/`format`，但拒绝 `check`。`target` 取值 `auto|stash|mihomo|clash|egern|surfboard|surge|surgemac|loon|shadowrocket|quantumultx|singbox|v2ray|uri|base64|json`（共 16 个规范目标，其中 surfboard/quantumultx/singbox/json/surgemac/v2ray 为第35批纯节点目标）；原生管理域严格大小写，未知值非检查请求 400；省略时原生导出默认 `clash` 不推断 UA，集合/兼容下载/分享省略时按 UA 推断。`auto` 先按旧 UA 优先级 `surge→mihomo→shadowrocket→egern→loon→stash→clash`，未命中再匹配新增 `surfboard`、`quantumult`→`quantumultx`、`sing-box`/`singbox`、`v2ray`（`surgemac` 不单独推断，Surge UA 仍按旧规则→`surge`），未知回退 `clash`，且仅允许显式 `format=nodes`（否则 422 `auto_requires_nodes`）。兼容/分享入口归一化去空白与小写，仅保留旧别名 `clashmeta`→`clash`；`v2ray` 已为规范目标，输出与 `shadowrocket` 字节一致（旧链接内容不变）；静态不兼容返回 422（兼容入口 `UNSUPPORTED_FEATURE`）。`format` 为空保留旧语义与旧缓存键，第35批 6 个纯节点目标把空 `format` 归一为 `nodes`（共用缓存键），`nodes` 仅纯节点内容，`profile` 仅完整配置；未知值非检查请求 400。文件资源不支持 `format`/`check`（400），导出始终原始文本。缓存键、flight 与 stale 回退按解析后目标+格式隔离；`clash/mihomo/stash/egern` 为 `application/yaml; charset=utf-8`，`json/singbox` 为 `application/json; charset=utf-8`，其余 `text/plain; charset=utf-8`。
- **支持矩阵**：`nodes`：clash/mihomo/stash 为仅 `proxies:` YAML；surge 为无节标题纯代理行；loon 为仅 `[Proxy]` 节；egern 为 `proxies:` YAML；uri 为 URI 明文逐行；base64 为 URI 明文列表标准 Base64（带填充）；shadowrocket 为 Base64 URI 列表；surfboard 为 Surfboard 节点行（不支持字段如 tfo/不支持的加密明确报错）；quantumultx 为节点行（名称含 `=,`/控制符等拒绝）；singbox 为 `{"outbounds":[...],"endpoints":[]}`（ss/vmess/vless/trojan/http/socks5/hysteria2/tuic/anytls，按官方规则校验加密/CIDR/传输字段）；surgemac 为 Surge Mac 策略行（独立语法，不含配置段落）；v2ray 为带填充标准 Base64 的 URI 列表且与 shadowrocket 字节一致；json 为两空格缩进 JSON 数组（保留原始字段、`<>&` 不转义、校验基础字段/重名/无效值）；auto 按 UA。`profile`：surge 支持（空模板生成完整配置，非空模板替换/追加 `[Proxy]`），组合仅 surge；clash/mihomo/stash 仅当存在合法完整模板（YAML 映射且含 `proxies` 之外顶层段落）时支持（`stash` 已纳入模板支持目标），仅 `proxies` 模板/无模板返回 422 `template_required`；loon/egern/uri/base64/shadowrocket/surfboard/quantumultx/singbox/surgemac/v2ray/json 返回 422 `profile_unsupported`。`nodes` 不解析也不套用模板（含内联 `template` 与 `templateFileId`）；`profile` 缺失或失效模板引用返回 422（`template_missing`），不静默降级；不可表示协议/字段/加密/重名/节点数返回 422 `field_or_protocol_unsupported`（或 `duplicate_node_name`/`node_count_invalid`），不回显节点名、口令等凭据或原始错误。
- **兼容检查**：仅私有管理导出入口接受 `check=1`（旧 Backend 密钥别名、旧兼容下载、分享与短链拒绝；分享在核销前拒绝且不消耗次数；文件 400）；`check` 仅唯一值 `1`，否则 400 `check_invalid`。检查共用重型额度、模板解析与 `profile.CheckMode` 流式真实渲染，不写输出缓存、不改资源、不签发也不核销授权。响应为裸 JSON：成功 200 `{ok:true,target,format}`（auto 返回解析后目标），不兼容 422 `{ok:false,code,message}`。`code` 为固定安全英文分类（`auto_requires_nodes`、`target_unsupported`、`format_unsupported`、`profile_unsupported`、`template_required`、`template_not_supported`、`template_too_large`、`template_invalid`、`template_missing`、`node_count_invalid`、`duplicate_node_name`、`field_or_protocol_unsupported`、`render_invalid`、`resource_unavailable`），`message` 为固定中文提示，不回显节点名、URL、密码、模板或原始错误；检查与导出使用同一 UA。
- **签发与专属链接**：`POST /api/v1/token`（兼容 `/api/token` 同逻辑）新增可选扁平 `target` 与 `format`；提交任一即校验：必须 `sub`/`col`（file 400）、枚举合法、资源存在（缺失 400）且静态组合可签发（auto 仅 nodes、profile 仅 surge 或 clash/mihomo/stash 订阅、组合 profile 仅 surge）；不带两字段时保留旧签发契约（含旧行为）。响应保留 `token/id/shortPath` 并新增同源相对 `data.path`：命名分享 `/share/sub|col/<PathEscape(name)>?token=<token>[&target=...][&format=...]`，别名短链 `/share/s/<alias>/<token>[?target=...][&format=...]`，不含任何密钥；`shortPath` 仍为无查询串基础短链。`clash/mihomo/stash`+`profile` 无完整模板时签发仅做静态校验（返回链接），真实访问返回 422，不静默降级。`options.mode=none` 修复为不限时、不限次授权；混入任何过期/次数参数（`expiresIn`、`expiresUnit`、`expiresValue`、`count`、`usedCount`、顶层 `count`/`exp`/`options.exp`）返回 400；扁平 `options.count`/`options.exp` 兼容回退且顶层优先。核销：命名分享与短链每次真实 GET 原子核销 1 次、更新 `lastUsedAt` 并记录最近访问；静态非法参数、`check`、auto+非 nodes、不支持的 profile 目标在核销前拒绝且不计数。已知边界：短链核销前无法获知资源类型，profile+clash/mihomo/stash 若实际指向无完整模板的订阅或组合会在核销后导出 422。
- **旧链接与旧令牌**：无 `target`/`format` 的旧分享链接、旧下载地址与既有令牌记录保持完全旧行为；旧兼容下载保留旧 UA 推断、`clashmeta`→`clash` 别名与 `v2ray` 规范目标（正文与原 shadowrocket 字节一致）、无 format 时模板语义与流式信封并接受新参数（非法返回 422 封装）；分享入口仍剥离 `refresh=true`。旧令牌记录不保存 target/format，链接查询参数由签发时的 `data.path` 携带。
- **二维码与隐私**：`/studio/qr.js` 由 `go:embed` 嵌入且仅经严格 CSP（`script-src 'self'`，无内联脚本/样式、`eval`、外网请求、浏览器存储）；来源为裁剪的 `qrcode-generator@1.4.4`（MIT，见 `internal/studio/QR-NOTICE.md`）。`window.StepoutQR.draw(canvas,text)` 本地绘制白底黑块（纠错 M、UTF-8 字节模式、最大 2331 字节、4px 模块、4 模块静区），`clear(canvas)` 清空并归零；超长/空/非字符串/非法画布在绘制前清空并抛带 `code` 错误（`ERR_QR_TOO_LONG`、`ERR_QR_EMPTY`、`ERR_QR_TEXT`、`ERR_QR_CANVAS`、`ERR_QR_ENCODE`）。二维码可被任何扫码器还原为含令牌链接，不能用于隐藏敏感令牌；工作台默认掩码，显示/二维码 30 秒自动隐藏并清除，关闭弹窗、切换视图、退出登录、改授权条件或切换导出选择立即清空；不写浏览器存储、不把明文写入 DOM 属性/`textContent`、不发外网请求。
- **工作台操作路径**：卡片「更多 → 高级导出」或客户端列表底部「高级导出（模板 / 完整配置 / 下载）→ 打开高级导出」打开统一导出弹窗（标题「导出订阅」/「导出组合订阅」），默认「自动识别（按设备 UA）」+「节点列表（nodes）」，打开即执行不核销 `check=1`；控件含 16 客户端、内容类型、授权条件（限时/限次/到期时间/不限）、有效时长/最多访问次数/到期时间、设备名称（可选）、短链别名（可选）；按钮「重新检查兼容性」「预览内容」「下载文件」「生成订阅链接」「完成」，结果区「专属订阅链接（仅显示一次）」+「复制链接」「显示」「二维码」「撤销该链接」。切换客户端/内容类型只更新链接参数不重复签发；修改授权条件提示需重新签发（按钮变「重新签发订阅链接」）；预览/下载走管理 GET（不经过 `/share`、不核销），下载文件名安全清洗并按规范目标扩展名（yaml/conf/json/txt）；旧「多目标导出预览」默认 Clash 无 format，旧「分享链接」弹窗仅改 URL 不重发令牌且不含 check，令牌页支持 16 客户端/内容类型、`data.path` 专属链接与本地二维码（文件类型禁用提示）。卡片 16 行客户端列表、按需复制/查看/二维码、显式替换旧分享与个人链接详见 §3.11。
- **维护测试命令**：`go test -race ./internal/profile -run 'TestWriteMode|TestCheckMode|TestExtraTargets'`、`go test -race ./internal/subscription -run 'TestWriteJSONNodes|TestWriteSingBoxNodes|TestWriteExtraNodes'`、`go test -race ./internal/server -run 'TestExportGrant|TestExportMode32|TestExtraClients36'`、`go test -race ./internal/manager -run 'TestExportMode|TestCollectionNameEscaped|TestExtraTargets'`、`go test -race ./internal/studio -run 'TestStudio32|TestStepoutQR|TestStudio35'`。

### 3.11 第35–37批工作台交互、16 客户端目标与个人长期链接

- **16 行客户端列表**：卡片为紧凑卡片（左标 + 粗体名 + 单行副标题 + 右侧 3 图标「更多操作 / 编辑 / 展开快捷操作」）；订阅/组合卡片主体或聚焦 Enter/空格打开 `clientDialog`（16 行固定顺序：通用订阅 auto、Stash、Mihomo、Clash、Egern、Surfboard、Surge、Surge Mac、Loon、Shadowrocket、Quantumult X、sing-box、V2Ray、URI、Base64、JSON，对应规范小写 target），文件卡片主体不可点击。每行「查看 / 复制 / 二维码」；打开列表零网络请求、不批量检查/预签发。第一层（更多操作）订阅含专属分享授权/复制通用链接/刷新/预览/节点/历史版本/流量查询/高级导出，组合含专属分享授权/复制通用链接/多目标预览/高级导出，文件含分享/预览/历史版本；第二层（展开快捷操作或触控横滑）为克隆副本/导出配置 JSON/删除。
- **按需操作**：行「复制」与卡片「复制通用链接」仅在点击时调用一次 `POST /api/v1/personal-links`，同源拼接 `?target=<target>&format=nodes`（通用链接固定 auto/nodes）；剪贴板失败展示可见只读兜底输入并全选（30 秒/关闭/切换清除）。行「查看」仅一次管理 GET `.../export?target=<target>&format=nodes&check=1`，成功打开预览、不兼容显示安全中文原因与分类码且不打开。行「二维码」仅在点击时获取个人链接并本地 `window.StepoutQR` 绘制，再次点击只清理不重发，关闭/切换/退出/30 秒清空像素与尺寸。高级导出默认折叠，点「打开高级导出」才打开统一导出弹窗并执行既有不核销检查。无浏览器存储、无内联脚本/外网请求。
- **个人长期只读链接**：`POST/DELETE /api/v1/personal-links` 仅主管理员同源严格单 JSON `{type:"sub"|"col",resource:...}`，POST 裸 `{path:"/share/p/<22位opaque>/<43位token>"}`、DELETE 裸 `{ok:true}`，自动化令牌/跨源 403、旧 Backend 密钥 401、旧域管理写入 404，文件不支持。公开 GET `/share/p/{opaque}/{token}` 仅 GET、管理域与旧域可用、Hub 域 404；路径固定两段拒绝 RawPath/Opaque/额外段；查询仅单值 `target`、`format=nodes`、`includeUnsupportedProxy`、`prettyYaml`/`pretty-yaml`、`noFlow`（缺省 auto/nodes），拒绝 `check/refresh/noCache/name/url/content/$options`、`format=profile`、重复/未知参数（400）；错误凭据统一 404 且不记录输入；复用订阅导出缓存/flight 与组合聚合/渲染重型额度，不核销任何授权，访问日志记录允许/拒绝尝试但不保存输入。
- **绑定与生命周期**：订阅按不可变资源 ID 绑定，组合按 `collections/groups.json` 中的持久稳定身份 `_stepoutIdentity` 绑定（不暴露 API；旧组合缺失时首次签发才生成并原子写回）。更新配置、恢复历史版本、改名、重启保持同一地址；订阅删除或同名重建（新 ID）、组合删除或同名重建（新身份）、兼容批量替换移除、整站/Gist 恢复移除或恢复前已陈旧订阅绑定均失效旧链接（404）并需重新签发；撤销个人链接后旧地址 404，不影响其它资源与旧分享。
- **存储与隐私**：业务根 `personal-links/`（目录 0700；`links.json`/`key.bin` 0600；明文令牌以 AES-256-GCM 加密、独立随机密钥；原子写；最多 4096 条、`links.json` ≤4 MiB）；不进入令牌列表、不占授权计数、不进入整站快照/Gist 备份；跨卷迁移需保留整个 `/data/manager`（含业务根 `personal-links/` 与 `collections/groups.json`）。恢复只失效被移除/陈旧订阅的个人链接，保留同一 ID 的链接；组合不在整站备份中，恢复不改写组合身份。
- **个人链接 vs 旧分享/令牌**：个人链接长期只读、无过期/次数、仅 nodes + 可选 target、仅绑定 sub/col、撤销用同 JSON DELETE（界面先确认）；旧分享/令牌可限时/限次/到期/不限、每次 GET 原子核销并更新 `lastUsedAt`、可签发 sub/col/file 与 target/format（含 profile 静态校验）、按授权 ID/明文/旧分享撤销，存 `permissions/`（最多 100000 条、列表无明文）。
- **专属分享授权与显式替换**：卡片更多或客户端列表底部「专属分享授权」打开 `shareDialog`，打开不发 POST、不重发/失效既有分享；已有分享时按钮为「替换现有分享」，确认「确认替换」后才替换，取消不发请求且旧分享仍 200。订阅/文件保留旧分享区块（客户端/内容类型只改 URL、不重签令牌、不含 check）；组合隐藏旧分享区块，仅个人链接或到令牌页签发令牌。个人链接区「复制个人链接 / 二维码 / 撤销个人链接」按需获取、默认掩码、30 秒自动隐藏/清除、撤销先确认再 DELETE、取消不发请求、切换/关闭/退出清理在途响应。令牌页支持 16 客户端与 nodes/profile，新规范目标含纯节点限制及扩展名（yaml/conf/json/txt）。
- **升级回滚注意点**：升级不搬迁/改写既有资源、授权、版本、审计；仅在业务根按需新增 `personal-links/` 与在 `collections/groups.json` 增加 `_stepoutIdentity`（v8 代码保留未知 JSON 字段）。回滚到第35批前镜像前先备份整个 `/data/manager`（含 `stepout-spaces.json`、`personal-links/`、`collections/groups.json`）；回退后 `/api/v1/personal-links` 与 `/share/p/...` 不可用（旧分享/令牌仍可用），重新升级可沿用原目录。保持纯 Go 单进程、Fly.io `shared-cpu-1x`/`cpus=1`/`memory_mb=256`、SJC、`GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`、`MAX_CONCURRENT_CONVERSIONS=1`、`MANAGER_CONCURRENCY=1`、`MANAGER_MAX_QUEUE=4`。
- **维护测试命令**：`go test -race ./internal/server -run 'TestExtraClients36|TestPersonalLinks36'`、`go test -race ./internal/manager -run 'TestPersonalLink|TestPersonalLinks|TestExtraTargets'`、`go test -race ./internal/groups -run 'TestIdentity'`、`go test -race ./internal/studio -run 'TestStudio35'`、`go test -race ./internal/subscription -run 'TestWriteJSONNodes|TestWriteSingBoxNodes|TestWriteExtraNodes'`；提交前仍运行 `./scripts/check-quality.sh`。

### 3.12 第40–42批紧凑卡片、克隆与单资源配置导出、客户端弹窗开关

- **卡片界面与键盘/触控**：订阅/组合/文件统一紧凑卡片（图标、粗体名称省略号但保留完整可访问名、单行来源副标题、右侧更多操作/编辑/展开快捷操作三图标）。第一层（更多操作，文档流内展开）按类型收纳既有能力（见 §3.11 与上方条目）；第二层（展开快捷操作或触控横滑 `|dx|>40px` 且 `|dy|<30px`）为克隆副本（蓝）、导出配置 JSON（绿）、删除（红，走确认弹窗）。订阅/组合卡片主体 `role="button" tabindex="0"`，Enter/空格打开客户端列表；文件卡片主体不可点击。按钮维护 `aria-expanded`；无打开弹窗时 Esc 收起全部卡片层，切换视图收起；操作层不使用绝对定位浮层，桌面/平板/手机三档零水平溢出、按钮无遮挡。
- **克隆 API（`POST /api/v1/clone`）**：仅主管理员同源（主密钥 Bearer 或主角色会话 Cookie）；自动化令牌 403、跨源 403、匿名/旧 Backend 密钥 401、旧域/Hub 404；拒绝 RawPath/Opaque/查询串（400）；仅 POST（405 + `Allow: POST`）。请求严格单 JSON（`application/json`，未知字段/多文档 400）：`{"type":"sub"|"col"|"file","resource":"<订阅/文件ID 或 组合名称>","name":"<新名称>"}`。成功 201 裸 JSON `{"type","name","id"}`（组合无 `id`），不回显正文；未知资源 404、同类同名 409（持锁原子检查不覆盖）、非法 400、额度/数量上限 507。复制业务 `Spec` 或组合业务字段（含 `templateFileId` 原样指向同一文件 ID）；不复制 ID、分享摘要、版本历史、SubStore 附加元数据、个人链接身份、授权、审计或管理密钥；订阅/文件生成新 32 位 ID，组合由 `groups.Create` 生成新稳定身份；订阅新名称不得含 `/`；并发同名仅 1 个 201。
- **单资源配置 JSON 导出 API（`GET /api/v1/config-export`）**：权限边界同克隆；仅 GET（405 + `Allow: GET`）；查询严格仅单值 `type` 与 `resource`（缺失/重复/未知/非法 400），资源未知 404。响应 `Content-Type: application/json; charset=utf-8`、`Cache-Control: no-store`、`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`Content-Disposition: attachment; filename="<ASCII回退>"; filename*=UTF-8''<百分号编码>`；附件名 `sub-store_<sub|collection|file>_<清理名>.json`（控制字符与 `/\:*?"<>|` 替换为 `_`，UTF-8 边界截断 120 字节）。文档 `{"format":"stepout-config","version":1,"type":"sub","resource":{...}}`：`sub`/`file` 为完整 `Spec`，`col` 为组合 JSON（不含 `_stepoutIdentity`）；不含 ID、shareDigest、updatedAt、版本历史、substore 元数据、个人链接/授权/审计/管理密钥。订阅引用本地模板文件时导出展开为内联 `template` 并移除 `templateFileId`（纯内联模板不变；引用缺失/远程/嵌套 422、展开后超 1 MiB 内联上限 507，错误不回显内容或内部 ID，且不修改源资源）；克隆仍保留站内 `templateFileId` 关联。重建方式为改名后 POST 原生集合端点，无独立导入端点。**下载文件敏感内容提醒**：单资源配置 JSON、导出文件、整站快照/备份均含 URL、请求头、脚本/模板、正文或凭据等敏感配置；仅主管理员可下载，须按敏感数据保管，不得提交仓库、粘贴公共渠道或分享给不受信设备。
- **客户端弹窗四开关（`clientDialog`，每次打开重置为仅「在网页中预览」开启，不写浏览器存储）**：前三项按固定顺序追加 `includeUnsupportedProxy=true`、`prettyYaml=true`、`noFlow=true`，默认全部省略；查询参数为真值语义（存在非空值即启用，`noFlow=` 关闭、`noFlow=false` 启用、`pretty-yaml` 为别名；工作台发送 `=true`）。「含不支持的协议」：仅省略该目标对该协议既不支持也不输出的提示字段（Surfboard 省略 `packet-encoding/client-fingerprint/up`，其 trojan/anytls 已支持并默认输出的 `tfo` 不得省略；Quantumult X 省略 `packet-encoding/client-fingerprint/up`；Surge Mac 省略 `packet-encoding/up`）后输出节点行；Clash/Mihomo/Stash/JSON 默认原样保留（启用后逐字节不变）；Surge/Loon/Egern/URI/Base64/Shadowrocket/sing-box/V2Ray 仍 422（`unsupported_proxy_not_includable`）；语义/安全字段（`reality-opts/grpc-opts/ws-opts/tls/skip-cert-verify/flow/cipher/uuid`、密码等）永不省略，不伪造协议、不静默丢节点。「更易读的 YAML」：Clash/Mihomo/Stash（nodes 与 profile）与 Egern 由 4 空格改为 2 空格块缩进、语义等价；JSON/URI/INI 不受影响；默认输出逐字节不变。「不查询订阅流量信息」：全部导出路径不查询流量、不输出 `Subscription-Userinfo`，`/api/v1/sub/flow/<name>` 带真值 `noFlow` 返回 400 `NO_FLOW_INFO`，缓存键按选项隔离；文件资源忽略渲染效果。「在网页中预览」（仅前端）：勾选时行「查看」走管理 GET `check=1` 打开预览，取消时改为管理 GET 下载当前导出文件（不发 `check=1`、不发个人链接、不核销授权）。
- **兼容与边界**：个人长期链接白名单放行单值 `includeUnsupportedProxy`、`prettyYaml`/`pretty-yaml`、`noFlow`，仍拒绝 `check/refresh/noCache/name/url/content/$options`、`format=profile`、重复值与未知参数；个人链接不核销授权，旧分享/短链每次 GET 仍原子核销 1 次并更新 `lastUsedAt`。旧链接、旧令牌、个人权限逻辑与单机约束（纯 Go 单进程、Fly.io `shared-cpu-1x`/`cpus=1`/`memory_mb=256`、SJC、`GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`、`MAX_CONCURRENT_CONVERSIONS=1`、`MANAGER_CONCURRENCY=1`、`MANAGER_MAX_QUEUE=4`）保持不变。
- **维护测试命令**：`go test -race ./internal/server -run 'TestResourceClone|TestExportOptions40|TestExportOptions41'`、`go test -race ./internal/manager -run 'TestExportOptions'`、`go test -race ./internal/subscription -run 'TestExportOptions'`、`go test -race ./internal/studio -run 'TestCompact40|TestStudio35|TestStudio32|TestStepoutQR'`；提交前仍运行 `./scripts/check-quality.sh`。

## 4. 质量门禁（必须遵守）

每次提交前运行：

```bash
./scripts/check-quality.sh
```

脚本依次执行：

1. `go vet ./...`
2. `go test -race ./...`
3. `go test -coverprofile=/tmp/stepout.cover ./...`
4. `go run ./internal/quality -baseline docs/quality-baseline.json -cover /tmp/stepout.cover`

硬门槛：

- 总语句覆盖率 `>= 80%`；无基线的新包 `>= 85%`。
- 新增函数中文注释率 `>= 90%`；新增导出项必须有中文注释。
- 新增函数圈复杂度 `<= 10`。
- **不得破坏 `docs/quality-baseline.json` 继承基线**：不得删除、放宽或下调既有基线条目来规避门禁；只允许通过修复代码或补充测试达标，确需更新基线须经明确评审。
- 测试必须验证真实执行路径或持久化状态，禁止用跳过测试、空断言或降低断言强度换取通过。

专项维护测试（不替代上述门禁）：

```bash
go test -race ./internal/manager -run 'TestConfigCheck'
go test -race ./internal/manager -run 'TestDeviceHealth'
go test -race ./internal/manager -run 'TestNotifications'
go test -race ./internal/subscription -run 'TestNameTemplate|TestDeduplicate|TestTemplateHelper'
```

## 5. 前端与安全纪律

- 前端静态资源必须 `go:embed`，不引入 Node.js 运行时依赖或外网资源。
- 工作台与新页面使用严格 CSP：`default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`；**禁止内联脚本、内联样式、`eval` 和 `unsafe-inline`**。
- 桌面、平板、手机三档布局均须**零水平溢出**（无横向滚动条、长文本/表格/代码块在容器内换行或滚动）；改动 UI 后用真实浏览器在三种视口验证。
- **禁止提交 `.env.fly` 或任何真实密钥**：密钥只通过 Fly Secrets 或本地未跟踪环境注入；`fly.toml`、源码、测试、日志和文档不得出现真实令牌、Backend Key 或私有订阅 URL。
- 管理 API 默认拒绝非管理域访问；旧域名只开放其原有公开/兼容路径；Origin/同源校验、SSRF 防护、请求体与解压上限不得削弱。
- 旧链接、分享令牌、ETag/条件写入、错误包装与流式响应行为属于兼容契约，修改前先写回归测试。
