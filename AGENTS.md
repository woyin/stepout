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
| `internal/server` | HTTP 入口、可信 Host 精确分发（scripthub 仅公开转换、substore 旧域仅分享与旧密钥兼容、stepout 管理域）、单业务存储根解析（`store_layout.go` 原地复用 substore/main/root 并拒绝多根冲突，根层认证文件保留）、`/api/v1/*` 私有 API 鉴权、`GET/PUT /api/v1/backend` 独立 Backend 凭据与公开分享源、持久登录会话与自动化受限令牌、流式响应与刷新限流。旧路径必须在 SPA 回退和路径清理之前处理，保留 RawPath/RawQuery/重复参数/尾斜杠/方法/请求体/UA。 |
| `internal/manager` | 单业务存储上的资源存储与原生管理 API、配置版本历史与条件写入、Sub-Store 兼容读写接口（`compat.go`、`compat_model.go`、`compat_process.go`）、旧 Backend 密钥内部安全别名（`backend_alias.go`，仅旧域 API/download）、旧 `/manage/<key>/` 书签同源 307 到 `/studio/`、源更新保护/回退、组合订阅、分享令牌签发、内存最近访问、备份恢复、Gist 动作、调度与指标。两套 API 共用同一资源身份，兼容写入必须让原生 API 可见；配置静态检查见 `config_check*.go`。 |
| `internal/scriptvm` | 内嵌 Goja 执行用户 JavaScript（过滤、节点操作、文件与响应脚本），补齐受控宿主 API；不承诺任意 Node.js 模块兼容。 |
| `internal/profile` | 订阅与完整配置的流式导出（Clash/Mihomo、Surge、Loon、Shadowrocket、Egern、URI 等）与响应头处理。 |
| `internal/groups` | 组合订阅（collections）持久化、字段校验、`process` 数组校验与子订阅聚合。 |
| `internal/grants` | 限次/限时分享令牌授权记录、摘要校验、原子计数与撤销。 |
| `internal/subextras` | Sub-Store 扩展数据持久化：artifacts、settings、archives；目录 0700、文件 0600、最大 8 MiB、原子写入、并发安全。 |
| `internal/flowinfo` | 解析并聚合 `Subscription-Userinfo` 流量与到期信息。 |
| `internal/gistsync` | GitHub Gist 发布、备份与恢复的受限 HTTP 客户端。 |
| `internal/studio` | 工作台前端静态资源，通过 `go:embed` 编译进二进制，运行时不读磁盘、不依赖外网。 |
| `internal/quality` | AST 质量门禁：复杂度、导出项中文注释、新增函数注释率、覆盖率与基线继承校验。 |
| `internal/subscription`、`internal/rewrite`、`internal/rule`、`internal/cache`、`internal/httpclient`、`internal/ssrf` 等 | 节点解析/处理/导出、命名模板与去重（`name_template.go`）、重写与规则转换、缓存、HTTP 与 SSRF 防护等基础能力。 |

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

旧域名边界：`substore.woyin.me` 仅开放 `/share/*` 与 `/<旧 Backend 密钥>/{api,download}/*`（内部安全别名到唯一主存储，保留 RawPath/查询/请求体）；`/manage/*`、`/studio/*`、`/api/v1/*`、`/`、`/api/convert`、`/formats`、`/version` 与主密钥路径返回 404。`scripthub.woyin.me` 仅开放公开转换（`/`、`/api/convert`、`/formats`、`/version`、`/file/_start_/…/_end_/`），拒绝 `/manage`、`/share`、`/studio`、`/api/v1` 与两把密钥前缀；未知 Host 404，`/healthz` 全局可用。旧 Backend 密钥不再拥有主管理权限：不能登录、访问 `/api/v1/*`、Passkey、自动化令牌、Backend 凭据、审计或原生 `/manage`，仅按既有兼容契约访问旧域 API/download（其中 `/api/storage` 与 `/api/utils/backup` 含业务敏感数据）。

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
| `/api/v1/subscriptions/<id>/nodes` | GET | 管理域私有节点预览：严格查询参数 `page/pageSize/q/protocol/source/stage`，返回白名单节点与固定步骤统计，不返回连接凭据。 |
| `/api/v1/restore/preview` | POST | 恢复预检：复用真实恢复校验，只读返回 `{subscriptions,files,added,changed,removed,unchanged,fingerprint}`，不写资源/快照。 |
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
- **分享/下载令牌**：`deviceName` 最多 128 字节，自定义 token 最多 512 字节；仅返回一次明文；列表含独立随机 ID/设备名/最近使用时间；支持按 ID 撤销并保留按明文撤销旧入口；单存储统一授权，管理域与旧域分享共用同一计数，授权记录最多 100000 条；命名分享每次访问（含缓存命中）核销次数并更新 `lastUsedAt`。
- **自动化令牌**：`/api/v1/tokens` 签发参数限定 `kind` 为 `subscriptions|files`、`permission` 为 `read|write`、`days` 1–365、名称 ≤128 字符无控制符、`resourceId` 匹配 `[A-Za-z0-9_-]{1,128}`；令牌 `stp_` 前缀、明文仅一次、只存摘要于根层 `stepout-api-tokens.json`（0600、最多 256 条、文件上限 512 KiB），绑定主角色与主密钥代际；旧 Backend 密钥轮换不影响主自动化令牌。仅允许精确路径 `/api/v1/<kind>/<resourceId>`（禁止查询串/RawPath/Opaque）的 `GET`，以及 `write` 权限带当前 `If-Match` 的 `PUT`；其他路径/方法 403，失效/撤销/过期 401，存储故障 503 + `Retry-After: 1`。**隐私提示**：单资源 `GET` 返回完整 `spec`（含 URL、请求头、脚本/模板、正文与处理配置），只读令牌也可读取全部敏感配置，`write` 令牌可覆盖配置，只能发给可信自动化。
- **最近访问**：`/api/v1/access-log` 仅驻留内存、单存储最多 100 条、重启清空；只记录 `/share/sub|col|file/<name>` 允许/拒绝尝试，拒绝项不保存用户输入，不是全站持久审计。
- **存储与备份**：唯一业务存储最多 256 个资源、单文档 8 MiB、资源总量受 `MANAGER_MAX_BYTES`（默认 32 MiB）限制；脚本 128 KiB、模板 1 MiB、远程 URL 1–16（文件 1）、请求头最多 32。整站备份仅含 manifest 与订阅/文件资源 JSON，不含组合、令牌、扩展数据、会话、版本历史或运行状态；最多 5 份、合计/单包上限 64 MiB；恢复先校验并创建安全快照后原子切换，保留资源 ID 与分享摘要但刷新 updatedAt/ETag。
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
- **模板文件绑定**：订阅 `spec.templateFileId` 引用同存储 `source=local` 文件；与内联 `template` 互斥、仅订阅可用、目标文件不得再引用模板；非法/不存在/远程返回 400（兼容包装 `INVALID_REQUEST`）。内联 `template` ≤1 MiB；被引用文件受文件资源上限约束。删除被引用文件返回 409。模板仅在导出目标为空/`clash`/`mihomo`/`surge` 生效；引用缺失/变远程/嵌套时导出 422 明确报错，不回退默认模板。模板内容更新或回滚会改变订阅 ETag 并穿透普通/分享/强刷缓存。兼容写入支持 `templateFileId`；自动化令牌 `PUT` 不得新增或更换该字段（403）。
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
- **升级与回滚**：升级不搬迁数据、不改写既有资源/授权/版本/审计文件；轮换只新增或更新根层 `stepout-spaces.json`。配置格式兼容 v8 的 `subStoreKey`/`subStoreHost` 与可选 `publicOrigin`；回退 v8 镜像前先备份 `stepout-spaces.json`，同一目录布局可被 v8 读取。生产回归判据：`/api/v1/subscriptions` 8、`/files` 5、`/tokens` 7、版本/审计/扩展保留、旧分享 200、搜索/写入双向可见、重启前后计数一致；两侧均有数据时拒绝启动且两侧文件摘要不变。
- **维护测试命令**：`go test -race ./internal/server -run 'TestUnifiedArchitectureContract|TestBackend|TestStoreLayout|TestHostRouting|TestLegacy|TestShortShare'`、`go test -race ./internal/manager -run 'TestLegacyCompatStudioVersionAndAuditReuse|TestStudioGrantLegacyVisibilityReuse'`；提交前仍运行 `./scripts/check-quality.sh`。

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
