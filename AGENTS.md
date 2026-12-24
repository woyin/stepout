# AGENTS.md — Stepout 后续 AI Agent 开发规范

本文件约束所有后续 AI Agent 与自动化任务。修改代码前先读本文件；项目级规则优先于全局规则。

## 1. 产品与硬件硬约束

- **纯 Go 单进程**：生产只运行一个 Go 二进制，不引入 Node.js、外部转换服务、额外数据库进程、第二台 Machine 或 swap。
- **部署规格**：Fly.io 单台 shared-cpu-1x / 256 MB；`cpus = 1`、`memory_mb = 256`，数据落在单个 `/data` Volume。
- **内存目标**：`GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`（运行时软目标，需用整机内存与压测校准，不得以 Go 堆指标代替整机指标）。
- **并发保护**：冷转换同时只放行 1 个（`MAX_CONCURRENT_CONVERSIONS=1`）；重型预览、导出、刷新与备份共用受控额度；队列只保存小型描述符，生产必须显式设置 `MANAGER_CONCURRENCY=1`、`MANAGER_MAX_QUEUE=4`，超限早拒绝并返回 429/503 + `Retry-After`。代码默认值见 `internal/config/config.go`（当前更宽），不得以默认值放宽生产硬约束。缓存命中、`/healthz` 走独立受限通道；组合任务在同一额度内展开，禁止递归等待自己的名额。
- **容量边界**：限制请求体、解压后字节、节点数、单行长度、YAML 复杂度、输出与临时文件；超限明确报错，不得截断后发布。

## 2. 架构与目录职责

| 目录 | 职责与边界 |
|---|---|
| `internal/server` | HTTP 入口、可信 Host 精确分发（scripthub / substore / stepout 三域名）、主站与 Sub-Store 双命名空间（`stepout-spaces.json` 热更新）、`/api/v1/*` 私有 API 鉴权、持久登录会话与自动化受限令牌、流式响应与刷新限流。旧路径必须在 SPA 回退和路径清理之前处理，保留 RawPath/RawQuery/重复参数/尾斜杠/方法/请求体/UA。 |
| `internal/manager` | 资源存储与原生管理 API、配置版本历史与条件写入、Sub-Store 兼容读写接口（`compat.go`、`compat_model.go`、`compat_process.go`）、源更新保护/回退、组合订阅、分享令牌签发、内存最近访问、备份恢复、Gist 动作、调度与指标。两套 API 共用同一资源身份，兼容写入必须让原生 API 可见；配置静态检查见 `config_check*.go`。 |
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
| `/manage/<key>/` | GET | 原生管理页面（同源与 Origin 校验）。 |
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

旧域名别名：`/{key}/api/*`、`/{key}/download/<name>`、`/share/subscriptions/<id>/<token>`、`/share/files/<id>/<token>` 等保留原有包装与权限语义；`substore.woyin.me` 下的 `{P}/api/*` 与 `{P}/download/*` 沿用部署前缀 `P`。

### 3.2 工作台 API（`/api/v1/*`）

仅管理域可用，`Authorization: Bearer <key>`；主密钥可带 `X-Stepout-Space: substore` 切换子站命名空间，子站密钥只能访问自身命名空间。响应默认 `Cache-Control: no-store`。

| 路径 | 方法 | 说明 |
|---|---|---|
| `/api/v1/spaces` | GET | 返回 main/substore 两空间的 host、Backend URL 路径、启用状态与密钥。 |
| `/api/v1/spaces/substore` | PUT | 更新子站 `key`/`host` 或 `{"rotate":true}` 热轮换；持久化到 `stepout-spaces.json` 并立即生效。 |
| `/api/v1/*` | * | 映射到当前命名空间的 `/manage/<key>/api/*`；额外支持 `collections`、`collection`、`tokens`、`token`、`sub/flow/:name`、`download/collection/...`。 |
| `/api/v1/auth/login` | POST | 同源校验密钥，签发 HttpOnly/SameSite=Strict 会话 Cookie；`remember` 持久化 30 天，否则会话级 Cookie。 |
| `/api/v1/auth/logout` | POST | 同源撤销当前服务端会话并清 Cookie，旧 Cookie 重放失效。 |
| `/api/v1/auth/sessions` | GET | 返回当前角色空间的 `{sessions, currentSessionId}`，含 `id/role/current/createdAt/expiresAt/device`。 |
| `/api/v1/auth/sessions/<id>` | DELETE | 同源撤销指定登录设备会话；跨角色 404，撤销当前会话同时清 Cookie。 |
| `/api/v1/api-tokens` | GET / POST | 列出/签发自动化令牌（POST 同源；明文仅返回一次，列表不含明文）。 |
| `/api/v1/api-tokens/<id>` | DELETE | 同源撤销自动化令牌。 |
| `/api/v1/access-log` | GET | 返回当前空间最近命名下载鉴权记录裸数组（仅内存、最多 100 条、新到旧）。 |
| `/api/v1/config-check` | POST | 管理域私有配置静态检查（仅 POST、同源、`application/json`、受重型请求额度限制）；请求 `{format,content}`，返回裸 `{valid,issues,truncated}`。 |
| `/api/v1/notifications` | GET / PATCH | 读取/局部更新当前空间通知配置；响应脱敏，仅同源，POST 等其他方法 405。 |
| `/api/v1/health-devices`、`/api/v1/health-devices/<id>` | GET / POST / DELETE | 设备健康反馈管理：列出脱敏统计、签发仅交付一次的设备令牌、按 ID 撤销。 |
| `/api/v1/health-report` | POST | 客户端设备主动上报自身探测结果；仅独立设备 Bearer 令牌（非管理密钥），子空间用 `X-Stepout-Space: substore`。 |
| `/api/v1/gist/backup`、`/api/v1/gist/restore`、`/api/v1/gist/publish` | POST | Gist 快照备份、恢复与成品发布；令牌可由请求体或 `GIST_TOKEN` 提供。 |
| `/studio`、`/studio/` | GET / HEAD | `/studio` 307 到 `/studio/`；工作台 SPA（`go:embed` 静态资源，严格 CSP，仅可信 Host 可访问）。 |

### 3.3 Sub-Store 兼容写入 API（`/{key}/api/*`、`/manage/<key>/api/*` 及子站 `{P}/api/*`）

统一 JSON 包装：成功 `{"status":"success","data":...}`；失败 `{"status":"failed","error":{"code","type","message"}}`。JSON 请求必须 `Content-Type: application/json`；名称在同类资源内唯一；支持原生 ID 作为名称别名；条件写入支持 `If-Match`；批量 PUT 仅作用于当前命名空间，禁止跨站删除。`internal/subextras` 已提供扩展存储层，下表扩展路由由 `manager` 按契约接入。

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
| `/api/tokens` | GET | 列出令牌授权（不返回明文；含独立 `id`、`deviceName`、`lastUsedAt`）。 |
| `/api/tokens/:id` | DELETE | 按独立授权 ID 撤销令牌（主/子站隔离）。 |
| `/api/token` | POST | 签发限次/限时令牌，可带 `deviceName`，明文仅交付一次。 |
| `/api/token/:token` | DELETE | 兼容旧入口：按明文令牌撤销。 |
| `/api/artifacts` | GET / POST / PUT | 列出/创建/全量替换扩展产物（按 `name` 唯一）。 |
| `/api/artifact/:name` | GET / PATCH / DELETE | 读取/局部合并/删除产物。 |
| `/api/sync/artifacts` | GET / POST | 产物同步契约；不得自动探测、预取或无条件重试，网络中断先核对版本/摘要。 |
| `/api/settings` | GET / PATCH | 读取/局部更新扩展设置。 |
| `/api/archives` | GET / POST | 列出/创建归档记录。 |
| `/api/storage` | GET | 返回当前空间完整数据快照（subscriptions/collections/files/artifacts/settings/archives，含敏感内容；不是用量/限额指标）。 |
| `/api/utils/backup` | GET | 仅 GET；`action=upload` 上传或 `action=download` 从 Gist 恢复整站备份；恢复先校验再原子替换，不自动重试，POST 返回 405。 |
| `/api/access-log` | GET | 当前空间最近命名下载鉴权记录裸数组（仅内存、最多 100 条、新到旧）。 |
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
- **会话与设备**：`/api/v1/auth/*` 会话存储 `stepout-sessions.json`（0600、最多 256 条、读取上限 512 KiB），只保存会话 ID 摘要与设备描述；旧 HMAC Cookie 迁移为持久会话且已撤销记录不重建；撤销跨角色 404，密钥轮换后旧会话失效。
- **分享/下载令牌**：`deviceName` 最多 128 字节，自定义 token 最多 512 字节；仅返回一次明文；列表含独立随机 ID/设备名/最近使用时间；支持按 ID 撤销并保留按明文撤销旧入口；主/子站隔离，授权记录最多 100000 条；命名分享每次访问（含缓存命中）核销次数并更新 `lastUsedAt`。
- **自动化令牌**：`/api/v1/api-tokens` 签发参数限定 `kind` 为 `subscriptions|files`、`permission` 为 `read|write`、`days` 1–365、名称 ≤128 字符无控制符、`resourceId` 匹配 `[A-Za-z0-9_-]{1,128}`；令牌 `stp_` 前缀、明文仅一次、只存摘要于 `stepout-api-tokens.json`（0600、最多 256 条、文件上限 512 KiB），绑定空间角色与密钥代际。仅允许精确路径 `/api/v1/<kind>/<resourceId>`（禁止查询串/RawPath/Opaque）的 `GET`，以及 `write` 权限带当前 `If-Match` 的 `PUT`；其他路径/方法 403，失效/撤销/过期 401，存储故障 503 + `Retry-After: 1`。**隐私提示**：单资源 `GET` 返回完整 `spec`（含 URL、请求头、脚本/模板、正文与处理配置），只读令牌也可读取全部敏感配置，`write` 令牌可覆盖配置，只能发给可信自动化。
- **最近访问**：`/api/v1/access-log` 仅驻留内存、每空间最多 100 条、重启清空；只记录 `/share/sub|col|file/<name>` 允许/拒绝尝试，拒绝项不保存用户输入，不是全站持久审计。
- **存储与备份**：每空间最多 256 个资源、单文档 8 MiB、空间资源总量受 `MANAGER_MAX_BYTES`（默认 32 MiB）限制；脚本 128 KiB、模板 1 MiB、远程 URL 1–16（文件 1）、请求头最多 32。整站备份仅含 manifest 与订阅/文件资源 JSON，不含组合、令牌、扩展数据、会话、版本历史或运行状态；最多 5 份、合计/单包上限 64 MiB；恢复先校验并创建安全快照后原子切换，保留资源 ID 与分享摘要但刷新 updatedAt/ETag。
- **前端入口**：`/studio` 307 到 `/studio/`；`/studio/` 为 `go:embed` SPA，仅 GET/HEAD、严格 CSP、仅可信 Host 可访问；「分享与令牌」含分享令牌、登录设备、自动化令牌、最近访问，「我的与系统」含状态、备份恢复、Gist、Backend URL 与子站密钥管理；`/manage/<key>/` 旧原生管理页与 `/` 转换页保留。

### 3.5 D3 已实现能力（配置静态检查、命名模板与去重）

- **配置静态检查接口**：仅管理域私有 `POST /api/v1/config-check`（受 `/api/v1/*` 鉴权与同源校验；跨源 403、非 POST 405 且 `Allow: POST`、非 `application/json` 415、未知字段/多余 JSON 文档/格式错误 400、输入超限 413、额度饱和按网关拒绝或超时 504）；旧 `/manage/<key>/api/config-check` 不暴露；工作台的规则转换页提供配置检查。请求体仅允许 `format`（`mihomo` 或 `rules`）与 `content` 两个字段；响应为裸 JSON `{valid,issues:[{severity,line,message}],truncated}`，按行号稳定排序，`issues` 最多 100 条，超出置 `truncated:true`；仅 error 使 `valid:false`；消息不回显配置原文。
- **检查限制**：请求体 4 MiB、正文 512 KiB、单行 4096 字节；YAML 原始节点 20000、嵌套深度 64、别名 128、别名展开后节点 50000；代理 1024、策略组 512、provider 512、规则 2048；超限返回 413。与其他重型请求共用受控额度（`h.acquire`）。
- **检查内容**：`mihomo` 校验根节点映射、`dns` 已知字段类型、`proxies`/`proxy-providers`/`rule-providers`/`proxy-groups` 结构与重名、策略组空组（`include-all`/`include-all-proxies`/`include-all-providers` 可免除）、引用未定义节点/策略组/provider、策略组循环引用，以及 `rules` 中的 `RULE-SET` 规则集引用、CIDR 语法/地址族与目标策略引用（内置 `DIRECT`/`REJECT`/`REJECT-DROP`/`PASS`/`COMPATIBLE`/`GLOBAL` 可用）。`rules` 支持纯文本逐行、YAML 列表与含 `rules` 的映射；括号深度感知逗号拆分；`MATCH`/`FINAL` 必须恰好 2 字段；语法错误与 CIDR 错误为 error，同条件同目标为 warning「规则重复」、同条件异目标为 warning「规则冲突」、`MATCH` 后规则为 warning「不可达」；独立 `rules` 模式不校验目标策略名与规则集定义。
- **命名模板（`processing.nameTemplate`）**：原生资源与组合的 `processing` 选项支持 `nameTemplate` 字符串（兼容写入也可经 `processing` 对象传入，但 Sub-Store `process` 数组不支持命名模板）。占位符仅 `{name}`、`{region}`、`{flag}`、`{index}`（从 01 起两位序号）、`{rate}`；地区由国旗表情、中文名、国家代码与中英文/城市别名表识别，未知地区在模板需要 `{region}`/`{flag}` 时回退原名；渲染结果折叠空白、空结果回退原名、按 UTF-8 边界截断到 512 字节，重名追加稳定序号 ` 2`、` 3` 保证唯一；应用顺序在包含/排除/重命名/去重之后、排序之前。模板最长 512 字节、不得含控制字符、只允许上述占位符（未知占位符或残留花括号拒绝）；校验失败按无效请求拒绝（原生 400，兼容包装 `INVALID_REQUEST`）。重命名最多 32 条、替换文本与正则各最多 1024 字节。
- **去重（`processing.deduplicate`）**：忽略 `name`，按其余全部连接字段的 JSON 身份比较，相同连接只保留首个；在命名模板之前执行，模板不会合并或重新去重节点。`processing.sort` 在模板之后按最终名称稳定排序。当前工作台编辑表单支持 `include`/`exclude`/`rename`/`deduplicate`/`sort`，订阅编辑器还支持 `nameTemplate`。
- **维护测试命令**：`go test -race ./internal/manager -run 'TestConfigCheck'`、`go test -race ./internal/subscription -run 'TestNameTemplate|TestDeduplicate|TestTemplateHelper'`；提交前仍运行 `./scripts/check-quality.sh`。

### 3.6 D4 已实现能力（设备健康反馈与刷新通知）

- **设备健康反馈**：`POST /api/v1/health-report` 仅接受独立设备 Bearer 令牌（`Authorization: Bearer dvc_...`，不是管理密钥或自动化令牌），只允许 POST（其他方法 405 且带 `Allow`）、要求 `Content-Type: application/json`（否则 415）；正文严格单个 JSON 且不得含未知字段，必须同时提供 `ok`（布尔）与 `latencyMs`（整数，裁剪到 0–600000 毫秒），否则 400；正文上限 1 KiB（超限 413）。缺失/未知/已撤销令牌返回 401 + `WWW-Authenticate: Bearer`；每设备 60 秒固定窗口最多 20 次上报，超限 429 + `Retry-After`（至少 1 秒）；存储不可用 503。子站设备通过 `X-Stepout-Space: substore` 路由到子站命名空间，主/子站设备令牌按数据目录隔离、互不通用。
- **设备管理端**：`GET /api/v1/health-devices` 返回按 ID 排序的脱敏视图 `{id,name,lastSeenAt,checks,successes,medianMs,history}`，`history` 为最近 7 个 UTC 自然日升序 `{day,checks,successes,medianMs}`（无数据补零）；`POST /api/v1/health-devices` 请求 `{"name":...}`，返回 `{"id","token"}`，`dvc_` 明文令牌仅返回一次、服务端只存摘要；`DELETE /api/v1/health-devices/<id>` 撤销，未知 ID 404，`/health-devices/<id>` 其他方法 405。管理端要求管理域鉴权与同源 Origin。
- **设备限制**：每空间最多 128 台设备、设备名 1–128 字节且不得含控制字符；存储文件 `device-health/devices.json`（目录 0700、文件 0600、上限 2 MiB、原子写入）；保留最近 128 个样本、每日 64 个样本与 7 天按天统计；进程内最多缓存 16 个存储实例、32 条分片锁。**语义边界**：设备上报是客户端主动上报自身探测结果（`ok`/`latencyMs` 由客户端提供），不是服务器对订阅源或目标站点的测速/探测；服务端不主动做连通性测试，也不校验数值真实性。
- **刷新通知配置**：`GET /api/v1/notifications` 返回脱敏摘要 `{enabled,webhookConfigured,telegramConfigured,threshold}`（不含地址、Bot token、Chat ID）；`PATCH` 局部更新，缺省字段保留原值、空串清除，校验失败 400；仅同源（跨源 403），非 GET/PATCH 405；旧 `/manage/<key>/api/notifications` 不暴露（404）。配置持久化到 `notify/settings.json`（目录 0700、文件 0600、上限 64 KiB、原子写入）。工作台系统页提供通知设置。
- **通知字段与校验**：`enabled` 布尔；`webhookUrl` 必须为无用户信息的 `https` 地址且 ≤2048 字节；`telegramBotToken` 匹配 `^[0-9]{1,20}:[A-Za-z0-9_-]{10,200}$` 且 ≤256 字节；`telegramChatId` 匹配 `^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,64})$` 且 ≤128 字节；`threshold` 1–6（默认 3）；`enabled=true` 时至少配置一个渠道。
- **通知触发范围（仅已实现）**：刷新连续失败达到阈值时发送 `refresh_failed`，恢复后发送 `refresh_recovered`。订阅刷新成功时复用缓存中的流量信息，剩余流量不超过 10% 时发送 `flow_low`，到期时间在 3 天内或已过期时发送 `flow_expiring`。后两类按资源、事件和 UTC 日期在内存中去重，缺少相应数据时跳过。设备上报不触发通知。消息包含事件、资源短 ID、失败次数和时间，流量与到期提醒分别附带 `remainingPercent` 和 `expiresInDays`，不含资源名、URL、密钥或原始错误。内存去重上限 256、队列长度 8、非阻塞丢弃满队列、网络失败不重试且不影响刷新；出站使用 SSRF 防护传输、5 秒超时、禁止重定向、响应读取上限 4096 字节。
- **维护测试命令**：`go test -race ./internal/manager -run 'TestDeviceHealth'`、`go test -race ./internal/manager -run 'TestNotifications'`；提交前仍运行 `./scripts/check-quality.sh`。

### 3.5 通行密钥、IP 查询和版本比较

- `GET /api/v1/passkeys` 和 `DELETE /api/v1/passkeys/{id}` 限主管理员。`POST /api/v1/passkeys/{register|login}/{begin|finish}` 走 WebAuthn，注册需主权限并重新校验管理密钥，登录成功复用会话。必须保留固定 RP、严格 Origin、用户验证和一次性挑战。最多 32 条，存于 `stepout-passkeys.json`。
- `POST /api/v1/geo-lookup` 接收 `{ip}`，仅按当前空间读取 `geo/country.mmdb` 和 `geo/asn.mmdb`，不得把地址发往第三方。缺库时检查 `countryAvailable` 和 `asnAvailable`。
- `GET /api/v1/{subscriptions|files}/{id}/versions/{version}/diff` 返回当前 ETag 和 `{changedFields,addedLines,removedLines}`。字段名限白名单。行数表示历史至当前去掉共同首尾后的变化区间。禁止回显正文和凭据，恢复仍须 If-Match。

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
