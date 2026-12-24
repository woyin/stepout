# AGENTS.md — Stepout 后续 AI Agent 开发规范

本文件约束所有后续 AI Agent 与自动化任务。修改代码前先读本文件；项目级规则优先于全局规则。

## 1. 产品与硬件硬约束

- **纯 Go 单进程**：生产只运行一个 Go 二进制，不引入 Node.js、外部转换服务、额外数据库进程、第二台 Machine 或 swap。
- **部署规格**：Fly.io 单台 shared-cpu-1x / 256 MB；`cpus = 1`、`memory_mb = 256`，数据落在单个 `/data` Volume。
- **内存目标**：`GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`（运行时软目标，需用整机内存与压测校准，不得以 Go 堆指标代替整机指标）。
- **并发保护**：冷转换同时只放行 1 个（`MAX_CONCURRENT_CONVERSIONS=1`）；重型预览、导出、刷新与备份共用受控额度；队列只保存小型描述符，默认 `MANAGER_MAX_QUEUE=4`，超限早拒绝并返回 429/503 + `Retry-After`。缓存命中、`/healthz` 走独立受限通道；组合任务在同一额度内展开，禁止递归等待自己的名额。
- **容量边界**：限制请求体、解压后字节、节点数、单行长度、YAML 复杂度、输出与临时文件；超限明确报错，不得截断后发布。

## 2. 架构与目录职责

| 目录 | 职责与边界 |
|---|---|
| `internal/server` | HTTP 入口、可信 Host 精确分发（scripthub / substore / stepout 三域名）、主站与 Sub-Store 双命名空间（`stepout-spaces.json` 热更新）、`/api/v1/*` 私有 API 鉴权、流式响应与刷新限流。旧路径必须在 SPA 回退和路径清理之前处理，保留 RawPath/RawQuery/重复参数/尾斜杠/方法/请求体/UA。 |
| `internal/manager` | 资源存储与原生管理 API、Sub-Store 兼容读写接口（`compat.go`、`compat_model.go`、`compat_process.go`）、组合订阅、令牌签发、备份恢复、Gist 动作、调度与指标。两套 API 共用同一资源身份，兼容写入必须让原生 API 可见。 |
| `internal/scriptvm` | 内嵌 Goja 执行用户 JavaScript（过滤、节点操作、文件与响应脚本），补齐受控宿主 API；不承诺任意 Node.js 模块兼容。 |
| `internal/profile` | 订阅与完整配置的流式导出（Clash/Mihomo、Surge、Loon、Shadowrocket、Egern、URI 等）与响应头处理。 |
| `internal/groups` | 组合订阅（collections）持久化、字段校验、`process` 数组校验与子订阅聚合。 |
| `internal/grants` | 限次/限时分享令牌授权记录、摘要校验、原子计数与撤销。 |
| `internal/subextras` | Sub-Store 扩展数据持久化：artifacts、settings、archives；目录 0700、文件 0600、最大 8 MiB、原子写入、并发安全。 |
| `internal/flowinfo` | 解析并聚合 `Subscription-Userinfo` 流量与到期信息。 |
| `internal/gistsync` | GitHub Gist 发布、备份与恢复的受限 HTTP 客户端。 |
| `internal/studio` | 工作台前端静态资源，通过 `go:embed` 编译进二进制，运行时不读磁盘、不依赖外网。 |
| `internal/quality` | AST 质量门禁：复杂度、导出项中文注释、新增函数注释率、覆盖率与基线继承校验。 |
| `internal/subscription`、`internal/rewrite`、`internal/rule`、`internal/cache`、`internal/httpclient`、`internal/ssrf` 等 | 节点解析/处理/导出、重写与规则转换、缓存、HTTP 与 SSRF 防护等基础能力。 |

## 3. API 契约表

### 3.1 原生管理 API（`/manage/<key>/api/*`）

| 路径 | 方法 | 说明 |
|---|---|---|
| `/manage/<key>/` | GET | 原生管理页面（同源与 Origin 校验）。 |
| `/manage/<key>/api/capabilities` | GET | 返回订阅处理与导出能力说明。 |
| `/manage/<key>/api/subscriptions` | GET / POST | 列出/新建订阅资源（`{spec:...}` DTO）。 |
| `/manage/<key>/api/subscriptions/<id>` | GET / PUT / DELETE | 读取（带 ETag）/条件更新（必须 `If-Match`）/删除。 |
| `/manage/<key>/api/subscriptions/<id>/refresh` | POST | 强制刷新并记录运行状态。 |
| `/manage/<key>/api/subscriptions/<id>/export` | GET | 按目标格式流式导出。 |
| `/manage/<key>/api/subscriptions/<id>/share` | POST / DELETE | 创建/撤销分享链接。 |
| `/manage/<key>/api/files`、`.../files/<id>[/*]` | 同上 | 固定文件资源；文件不接受节点处理；`export` 返回文本，禁止以 HTML/JS 执行。 |
| `/manage/<key>/api/status`、`/metrics`、`/backup-status` | GET | 资源状态、运行指标、备份状态。 |
| `/manage/<key>/api/backups` | GET / POST | 列出/生成一致性快照。 |
| `/manage/<key>/api/backups/<name>` | GET | 下载 tar.gz 快照。 |
| `/manage/<key>/api/restore` | POST | 上传 `application/gzip` 快照恢复（独立校验后原子替换）。 |

旧域名别名：`/{key}/api/*`、`/{key}/download/<name>`、`/share/subscriptions/<id>/<token>`、`/share/files/<id>/<token>` 等保留原有包装与权限语义；`substore.woyin.me` 下的 `{P}/api/*` 与 `{P}/download/*` 沿用部署前缀 `P`。

### 3.2 工作台 API（`/api/v1/*`）

仅管理域可用，`Authorization: Bearer <key>`；主密钥可带 `X-Stepout-Space: substore` 切换子站命名空间，子站密钥只能访问自身命名空间。响应默认 `Cache-Control: no-store`。

| 路径 | 方法 | 说明 |
|---|---|---|
| `/api/v1/spaces` | GET | 返回 main/substore 两空间的 host、Backend URL 路径、启用状态与密钥。 |
| `/api/v1/spaces/substore` | PUT | 更新子站 `key`/`host` 或 `{"rotate":true}` 热轮换；持久化到 `stepout-spaces.json` 并立即生效。 |
| `/api/v1/*` | * | 映射到当前命名空间的 `/manage/<key>/api/*`；额外支持 `collections`、`collection`、`tokens`、`token`、`sub/flow/:name`、`download/collection/...`。 |
| `/api/v1/gist/backup`、`/api/v1/gist/restore`、`/api/v1/gist/publish` | POST | Gist 快照备份、恢复与成品发布；令牌可由请求体或 `GIST_TOKEN` 提供。 |
| `/studio/` | GET | 工作台 SPA（`go:embed` 静态资源，严格 CSP）。 |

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
| `/api/tokens` | GET | 列出令牌授权（不返回明文）。 |
| `/api/token` | POST | 签发限次/限时令牌，明文仅交付一次。 |
| `/api/token/:token` | DELETE | 撤销令牌。 |
| `/api/artifacts` | GET / POST / PUT | 列出/创建/全量替换扩展产物（按 `name` 唯一）。 |
| `/api/artifact/:name` | GET / PATCH / DELETE | 读取/局部合并/删除产物。 |
| `/api/sync/artifacts` | GET / POST | 产物同步契约；不得自动探测、预取或无条件重试，网络中断先核对版本/摘要。 |
| `/api/settings` | GET / PATCH | 读取/局部更新扩展设置。 |
| `/api/archives` | GET / POST | 列出/创建归档记录。 |
| `/api/storage` | GET | 查询扩展存储用量与限额。 |
| `/api/utils/backup` | GET / POST | 下载/恢复整站备份；恢复先校验再原子替换，不自动重试。 |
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

## 5. 前端与安全纪律

- 前端静态资源必须 `go:embed`，不引入 Node.js 运行时依赖或外网资源。
- 工作台与新页面使用严格 CSP：`default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`；**禁止内联脚本、内联样式、`eval` 和 `unsafe-inline`**。
- 桌面、平板、手机三档布局均须**零水平溢出**（无横向滚动条、长文本/表格/代码块在容器内换行或滚动）；改动 UI 后用真实浏览器在三种视口验证。
- **禁止提交 `.env.fly` 或任何真实密钥**：密钥只通过 Fly Secrets 或本地未跟踪环境注入；`fly.toml`、源码、测试、日志和文档不得出现真实令牌、Backend Key 或私有订阅 URL。
- 管理 API 默认拒绝非管理域访问；旧域名只开放其原有公开/兼容路径；Origin/同源校验、SSRF 防护、请求体与解压上限不得削弱。
- 旧链接、分享令牌、ETag/条件写入、错误包装与流式响应行为属于兼容契约，修改前先写回归测试。
