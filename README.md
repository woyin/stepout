# Stepout

Stepout 是把 Sub-Store 与 Script-Hub 的能力合并到单个 Go 进程的整合服务：纯 Go 实现，不依赖 Node.js、外部转换服务或额外数据库进程，目标部署规格为 Fly.io 单台 shared-cpu-1x / 256MB（1× CPU、256 MB 内存）。

现有仓库基于 Script-Hub 的 Go 模块（`github.com/script-hub-org/script-hub`），配置、路由、转换与订阅处理均在 `internal/` 下，入口为根目录 `main.go`。

> 后续 AI Agent 与贡献者的开发规范、完整 API 契约与质量门禁见 [AGENTS.md](AGENTS.md)。

## 旧域名兼容规则

同一进程按可信 Host 精确分发，两个旧域名由新应用直接响应原路径（不做跳转、不依赖旧站在线）：

| 域名 | 路径 | 行为 |
|---|---|---|
| `scripthub.woyin.me` | `/`、`/file/_start_/{source}/_end_/?type=…&target=…`、`/api/convert`、`/formats` | 旧 GET、POST 原样进入 Go 转换处理器 |
| `scripthub.woyin.me` | `/manage/{key}/…`、`/{key}/api/files`、`/{key}/download/{name}`、`/share/subscriptions/{id}/{token}`、`/share/files/{id}/{token}` | 启用时保留原生与兼容 API 包装、管理书签及原分享权限 |
| `substore.woyin.me` | `{P}/download/{name}[/{target}]`、`{P}/download/collection/{name}[/{target}]`、`{P}/api/*` | 沿用现有前缀 `P`（可为空，仅取自部署配置）、编码与 User-Agent 选择逻辑 |
| `substore.woyin.me` | `/share/sub/…`、`/share/col/…`、`/share/file/…` | 保留分享入口、查询参数、目标格式、令牌次数与过期行为 |
| `stepout.woyin.me` | `/`、`/studio`、`/studio/`、`/manage/<key>/` 等管理入口 | `/studio` 以 307 跳转到 `/studio/`；`/studio/` 为 `go:embed` 工作台 SPA（登录、订阅、组合、文件、规则转换、分享与令牌、我的与系统），`/manage/<key>/` 保留旧原生管理页；管理 API 默认拒绝其他域名访问 |

未知 Host 在已配置 Host 白名单（`SCRIPTHUB_HOST` / `STEPOUT_HOST` 等）时返回 404；`/healthz` 始终可用。旧路径在 SPA 回退与任何路径清理之前处理，保留 RawPath、RawQuery、重复参数、尾斜杠、请求方法、请求体、UA 与原有响应头。

完整部署指南见 [docs/deploy-fly.md](docs/deploy-fly.md)，Fly 配置模板见 [fly.toml.example](fly.toml.example)，CI 流水线见 [.github/workflows/ci.yml](.github/workflows/ci.yml)。

## 环境变量

以下默认值来自 `internal/config/config.go`：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `PORT` / `HOST` | `9100` / `0.0.0.0` | HTTP 监听地址 |
| `SUBSTORE_HOST` | `substore.woyin.me` | Sub-Store 旧域名 |
| `SCRIPTHUB_HOST` | 空 | Script-Hub 旧域名（如 `scripthub.woyin.me`） |
| `STEPOUT_HOST` | 空 | Stepout 管理域名（如 `stepout.woyin.me`） |
| `SUBSTORE_BACKEND_KEY` | 空 | Sub-Store 独立命名空间密钥（敏感）；可用 Fly Secrets 预设，也可登录 `/studio/` 在「我的与系统」在线修改或一键热轮换（持久化到 `/data/manager/stepout-spaces.json`，立即生效无需重启），并在工作台顶部直接切换管理两个命名空间 |
| `MANAGER_BACKEND_KEY` | 空 | 管理端后端密钥（敏感） |
| `GIST_TOKEN` | 空 | Gist 同步令牌（敏感） |
| `CACHE_DIR` / `CACHE_TTL_SECONDS` / `CACHE_MAX_BYTES` | 系统临时目录下 `script-hub-cache` / `86400` / `800<<20` | 缓存目录与限额 |
| `MANAGER_DATA_DIR` / `MANAGER_MAX_BYTES` / `MANAGER_SOURCE_MAX_KB` | `data/manager` / `32<<20` / `8192` | 管理端数据目录与限额 |
| `MAX_CONCURRENT_CONVERSIONS` | `2`（代码默认；生产必须设为 `1`） | 冷转换并发上限 |
| `MANAGER_CONCURRENCY` / `MANAGER_MAX_QUEUE` | `2` / `0`（代码默认；生产模板为 `1` / `4`） | 管理端并发与排队上限（超限拒绝并带 `Retry-After`） |
| `HTTP_TIMEOUT` / `REQUEST_TIMEOUT` / `PARSER_BODY_MAX` | `20` / `60` / `600` | 超时与请求体上限（KB） |
| `REFRESH_JOBS_FILE` / `REFRESH_STATUS_FILE` / `REFRESH_COOLDOWN_SECONDS` / `REFRESH_MAX_PER_MINUTE` | 空 / 缓存目录派生 / `60` / `10` | 后台刷新任务配置与限流 |
| `SSRF_BLOCK_PRIVATE` | `true` | 拦截内网地址的 SSRF 防护 |
| `GOMAXPROCS` / `GOMEMLIMIT` | Go 运行时默认 | 256MB 机型建议 `1` / `144MiB`（设计起点，需压测校准） |

### Fly Secrets

密钥不进仓库、不进 `fly.toml`，用 Fly Secrets 注入：

```bash
fly secrets set SUBSTORE_BACKEND_KEY=... MANAGER_BACKEND_KEY=... GIST_TOKEN=...
```

非敏感配置（`SUBSTORE_HOST`、`SCRIPTHUB_HOST`、`STEPOUT_HOST`、`GOMAXPROCS`、`GOMEMLIMIT`、`CACHE_DIR`、`MANAGER_DATA_DIR`、并发与队列上限等）放在 `fly.toml` 的 `[env]` 中。

`SUBSTORE_BACKEND_KEY` 既可通过 Fly Secrets 预设，也可登录 `/studio/` 在「我的与系统」里在线修改或一键热轮换，修改会持久化到 `/data/manager/stepout-spaces.json` 并立即生效、无需重启；工作台顶部可切换管理两个命名空间。

## 本地运行

```bash
go run .                                   # 默认监听 0.0.0.0:9100
PORT=9100 SCRIPTHUB_HOST=scripthub.woyin.me STEPOUT_HOST=stepout.woyin.me go run .
curl -s localhost:9100/healthz             # 健康检查
```

## 质量门禁

```bash
./scripts/check-quality.sh
```

脚本依次执行：

1. `go vet ./...`
2. `go test -race ./...`
3. `go test -coverprofile=/tmp/stepout.cover ./...`
4. `go run ./internal/quality -baseline docs/quality-baseline.json -cover /tmp/stepout.cover`

第 4 步按 `docs/quality-baseline.json` 校验复杂度、文档与覆盖率，存在违规时以非零状态码退出。

专项维护测试（不替代上述门禁）：

```bash
go test -race ./internal/manager -run 'TestConfigCheck'
go test -race ./internal/manager -run 'TestDeviceHealth'
go test -race ./internal/manager -run 'TestNotifications'
go test -race ./internal/subscription -run 'TestNameTemplate|TestDeduplicate|TestTemplateHelper'
```

## Sub-Store 兼容写入 API

兼容入口位于 `/{key}/api/*`、`/manage/<key>/api/*`（旧域名的 `{P}/api/*` 前缀按部署配置沿用）。JSON 请求需 `Content-Type: application/json`，响应统一为 `{"status":"success","data":...}` 或 `{"status":"failed","error":{...}}`；批量写入仅限当前命名空间，且写入后原生 `/manage/<key>/api/*` 立即可见。扩展数据（artifacts/settings/archives）持久化由 `internal/subextras` 提供。

| 路径 | 方法 | 说明 |
|---|---|---|
| `/api/subs` | GET / POST / PUT | 列出订阅 / 新建 / 全量替换 |
| `/api/sub/:name` | GET / PATCH / DELETE | 读取（`raw=1` 下载原始 JSON）/ 局部合并 / 删除 |
| `/api/collections` | GET / POST / PUT | 列出 / 新建 / 全量替换组合订阅 |
| `/api/collection/:name` | GET / PATCH / DELETE | 读取 / 局部合并 / 删除组合 |
| `/api/files` | GET / POST / PUT | 列出文件（不含 `content`）/ 新建 / 全量替换 |
| `/api/file/:name` | GET / PATCH / DELETE | GET 导出纯文本 / 局部合并 / 删除（`mode` 仅支持 `permanent`） |
| `/api/wholeFile/:name` | GET | 读取完整文件文档（含 `content`） |
| `/api/wholeFiles` | GET | 列出完整文件文档 |
| `/api/tokens` | GET | 列出令牌授权（不返回明文，含独立 `id`、`deviceName`、`lastUsedAt`） |
| `/api/tokens/:id` | DELETE | 按独立授权 ID 撤销令牌 |
| `/api/token` | POST | 签发令牌（可带 `deviceName`），明文仅返回一次 |
| `/api/token/:token` | DELETE | 兼容旧入口：按明文令牌撤销 |
| `/api/artifacts` | GET / POST / PUT | 列出 / 创建 / 全量替换扩展产物 |
| `/api/artifact/:name` | GET / PATCH / DELETE | 读取 / 局部合并 / 删除产物 |
| `/api/sync/artifacts` | GET / POST | 产物同步（禁止自动探测、预取与无条件重试） |
| `/api/settings` | GET / PATCH | 读取 / 局部更新扩展设置 |
| `/api/archives` | GET / POST | 列出 / 创建归档记录 |
| `/api/storage` | GET | 返回当前空间完整数据快照（subscriptions/collections/files/artifacts/settings/archives，含敏感内容；不是用量/限额指标） |
| `/api/utils/backup` | GET | 仅 GET；用 `action=upload` 上传或 `action=download` 从 Gist 恢复整站备份（先校验后原子替换），POST 返回 405 |
| `/api/access-log` | GET | 返回当前空间最近命名下载鉴权记录裸数组（仅内存、最多 100 条、新到旧） |

## D1/D2 管理能力与限制

以下能力均已接入当前代码；未实现的能力不要按已完成描述。

### 源回退与刷新阈值

- `RefreshPolicy` 支持 `disableStale`、`maxDropPercent`（`0` 或 `1–99`）、`maxStaleSeconds`（`0` 或 `1–2592000`）。
- 源更新会拒绝空内容、HTML 错误页（`text/html` / `application/xhtml+xml` 或正文以 `<` 开头）和无法解析的订阅；节点数下降严格超过阈值（`(last-current)*100 > maxDropPercent*last`）时拒绝，等于边界允许。
- 校验失败时，只有在非强制刷新、`disableStale=false`、缓存可用且请求未被取消（超时允许）时，才回退到该空间/资源版本/源 URL 与请求头隔离的最后有效副本；`maxStaleSeconds` 只能缩短基础回退保留期，不能延长。强制刷新仍会校验并拒绝超阈值骤减，不提供回退。
- 源正文上限为 8 MiB，源失败重试冷却 30 秒；公开分享下载会移除 `noCache` / `refresh`，不能触发强制刷新或覆盖来源。

### 配置版本与 If-Match

- 资源 `GET` 返回 `ETag`；`PUT` 必须带 `If-Match`（缺失 428，过期/不匹配 409）。配置变化或恢复历史时生成版本快照，分享状态变化不生成版本。
- `GET /manage/<key>/api/{subscriptions|files}/<id>/versions` 返回裸版本元数据数组与当前资源一致的 `ETag`；`POST .../versions/<version>/restore` 必须带当前 `If-Match`，恢复后生成新版本并返回新资源与 `ETag`；跨资源或未知版本返回 404。
- 版本元数据不含配置正文、URL、请求头或凭据；每资源最多 20 个版本、单个压缩版本最多 2 MiB、全局版本总量最多 16 MiB，超限按最旧裁剪并保护刚写入/被替换版本。版本历史不进入整站备份。

### 登录会话与设备撤销

- `POST /api/v1/auth/login` 校验同源 Origin 与主/子站密钥，签发 HttpOnly、SameSite=Strict 会话 Cookie（HTTPS 下 Secure）；勾选 `remember` 持久化 30 天，否则为浏览器会话 Cookie；会话最长 30 天。
- `GET /api/v1/auth/sessions` 返回 `{sessions, currentSessionId}`，每项含 `id/role/current/createdAt/expiresAt/device`；`DELETE /api/v1/auth/sessions/<id>` 仅同源、仅当前角色空间可撤销（跨角色 404），撤销当前会话同时清 Cookie；`POST /api/v1/auth/logout` 撤销服务端会话并清 Cookie，旧 Cookie 重放失效。
- 会话存储 `stepout-sessions.json` 权限 0600、最多 256 条、文件读取上限 512 KiB，只保存会话 ID 摘要与设备描述，不保存明文 Cookie；旧 HMAC Cookie 首次使用会迁移为持久会话，已撤销记录不会被重建。密钥轮换后旧会话自然失效。

### 分享/下载令牌与设备名

- `POST /api/v1/token` 签发 `sub` / `file` / `col` 令牌，可带 `deviceName`（最多 128 字节）与 `token` 自定义值（最多 512 字节）；支持限次、限时（`duration` / `count` / `datetime` / `none`），未知期限模式拒绝签发。
- 明文令牌仅在签发响应返回一次；列表不返回明文，包含独立随机 `id`、`kind/name/deviceName/used/count/expires/lastUsedAt`。`DELETE /api/v1/tokens/<id>` 按 ID 撤销；`DELETE /api/v1/token/<token>` 保留旧明文撤销入口。主站与子站令牌隔离，跨空间撤销/使用无效；授权记录最多 100000 条。
- 命名分享 `/share/sub|col|file/<name>` 每次访问都核销次数（包括缓存命中）并更新 `lastUsedAt`，撤销立即生效。

### 自动化令牌（单资源权限与隐私）

- 工作台「分享与令牌」页通过 `GET/POST /api/v1/api-tokens` 列出/签发、`DELETE /api/v1/api-tokens/<id>` 撤销自动化令牌；写入要求同源 Origin。签发参数 `{name, kind, resourceId, permission, days}`：`kind` 仅 `subscriptions` / `files`，`permission` 仅 `read` / `write`，`days` 1–365，名称最多 128 字符且无控制字符，`resourceId` 匹配 `[A-Za-z0-9_-]{1,128}`。
- 令牌以 `stp_` 开头，明文仅返回一次；只持久化摘要到 `stepout-api-tokens.json`（0600，最多 256 条，文件上限 512 KiB），绑定当前空间角色与密钥代际，子站/主站密钥轮换后旧令牌失效；列表不返回明文，记录最近使用时间。
- 自动化令牌只允许精确路径 `/api/v1/<kind>/<resourceId>` 且不得带查询串、RawPath 或 Opaque：`GET` 只读/读写令牌均可；`PUT` 仅 `write` 权限可用且必须带当前 `If-Match`（缺失 428、过期 409）。其他路径/方法（含导出、删除、列表、空间接口）返回 403；失效/撤销/过期返回 401，存储损坏或不可用返回 503 + `Retry-After: 1`。
- **隐私提示**：该单资源 `GET` 返回完整 `spec`，包含源 URL、请求头、脚本/模板、正文与处理配置；只读令牌也能读取其中全部敏感配置，`write` 令牌还能覆盖配置。请仅向可信自动化签发并严格限定单个资源。

### 最近访问

- `GET /api/v1/access-log` 返回当前空间命名下载鉴权记录裸数组，按新到旧排序，仅驻留内存、最多 100 条、服务重启清空。
- 只记录 `/share/sub|col|file/<name>` 的允许/拒绝尝试：允许项含 `time/kind/name/allowed:true`（名称最多 256 字节），拒绝项只保留时间与 `allowed:false`，不保存用户输入；不是全站持久审计日志。

### 存储容量与备份范围

- 资源上限：每空间最多 256 个资源、单文档 8 MiB、空间资源文档总量受 `MANAGER_MAX_BYTES`（默认 32 MiB）限制；远程源 1–16 个 URL（文件恰好 1 个），请求头最多 32 个；脚本 128 KiB、模板 1 MiB。超限明确报错，不截断发布。
- `/api/storage` 返回当前空间完整数据快照（含订阅/文件/组合/扩展数据），不是用量或限额查询；其中可能包含敏感 URL、请求头与正文。
- 整站快照 `tar.gz` 仅包含 `manifest.json`（格式 1）与订阅/文件资源 JSON（含 Spec 中的 URL、请求头、脚本/模板、正文与分享摘要）；不包含组合、分享令牌、自动化令牌、扩展数据、登录会话、版本历史或运行状态。备份最多保留 5 份、合计与单包上限 64 MiB；每日仅在数据变化时自动创建检查快照，手动快照与恢复前安全快照始终创建。
- 恢复先校验 gzip/tar、manifest、资源 ID/字段/Spec、重复项与上限，再创建恢复前安全快照并原子切换；恢复保留资源 ID 与分享摘要，但更新 `updatedAt` 并使旧 `ETag` 变化。备份包含凭据，须按敏感数据保管。

### 前端入口

- `/studio` 307 到 `/studio/`；`/studio/` 是 `go:embed` 工作台 SPA，仅允许 GET/HEAD，带严格 CSP，不依赖外网或浏览器持久化密钥。
- 登录后顶部可切换主空间与 Sub-Store 独立空间；「分享与令牌」包含分享令牌、登录设备、自动化令牌与最近访问；「我的与系统」包含系统状态、备份恢复、Gist 同步、兼容 Backend URL 复制与子站密钥管理。
- `STEPOUT_HOST` 配置时只有该可信 Host 可访问 `/studio/` 与 `/api/v1/*`；旧 `/manage/<key>/` 原生管理页和 `/` 转换页继续保留。

**`process` 数组支持范围**：`disabled:true` 跳过；支持 `Regex Filter`（`args.regex` + `args.keep`）、`Regex Rename Operator`、`Regex Delete Operator`、`Sort Operator`、`Script Filter` / `Script Operator`（仅 `args.mode` 为空或 `script` 且 `args.content` 非空，否则 422）；其他已启用操作、`mode=link`、未知顶层字段与非 `text` 文件返回 422 `UNSUPPORTED_FEATURE`。完整契约与错误码见 [AGENTS.md](AGENTS.md)。

## D3 配置检查与节点命名/去重

以下能力均已接入当前代码；未实现的能力不要按已完成描述。

### 配置静态检查（`POST /api/v1/config-check`）

- 仅管理域私有 `/api/v1/*` 路由，需管理密钥鉴权与同源 Origin；只接受 `POST`（其他方法 405 且带 `Allow: POST`）、`Content-Type: application/json`（否则 415）、单个 JSON 对象且不得含未知字段（否则 400）。旧 `/manage/<key>/api/config-check` 不暴露；工作台的规则转换页提供配置检查。
- 请求体仅允许 `format`（`mihomo` 或 `rules`）与 `content` 两个字段；成功返回裸 JSON（不是 Sub-Store 包装）`{"valid":bool,"issues":[{"severity":"error|warning","line":int,"message":string}],"truncated":bool}`，按行号稳定排序；问题最多返回 100 条，超出时 `truncated:true`；仅存在 `error` 时 `valid:false`；提示消息不回显配置原文或密钥。
- 与其他重型请求共用受控额度；额度饱和按网关规则拒绝（429/503 + `Retry-After`）或超时返回 504。
- 硬限制（超限返回 413）：请求体 4 MiB、正文 512 KiB、单行 4096 字节；YAML 原始节点 20000、嵌套深度 64、别名 128、别名展开后节点 50000；代理 1024、策略组 512、provider 512、规则 2048。
- `mihomo` 检查：根节点必须为映射；`dns` 已知字段类型（布尔/字符串/字符串列表/映射）；`proxies`、`proxy-providers`、`rule-providers`、`proxy-groups` 的结构与重名；策略组空组（`include-all`、`include-all-proxies`、`include-all-providers` 可免除）；策略组引用未定义节点/策略组或未定义 provider；策略组循环引用；`rules` 中的 `RULE-SET` 规则集引用、CIDR 语法与地址族、目标策略引用（内置 `DIRECT`/`REJECT`/`REJECT-DROP`/`PASS`/`COMPATIBLE`/`GLOBAL` 视为已定义）。
- `rules` 检查：支持纯文本逐行、YAML 列表与含 `rules` 的映射；按括号深度拆分逗号；`MATCH`/`FINAL` 必须恰好 2 字段；语法错误与 CIDR 错误为 `error`，同条件同目标为 warning「规则重复」、同条件异目标为 warning「规则冲突」、`MATCH`/`FINAL` 之后的规则为 warning「不可达」。独立 `rules` 模式不校验目标策略名与规则集定义（这两项在 `mihomo` 模式的 `rules` 中校验）。

可复制示例（密钥仅通过环境变量注入，勿写入仓库；本地调试用 `http://localhost:9100`，线上替换为可信管理域）：

```bash
curl -sS -X POST "http://localhost:9100/api/v1/config-check" \
  -H "Authorization: Bearer $STEPOUT_KEY" \
  -H "Content-Type: application/json" \
  --data-binary @- <<'JSON'
{"format":"rules","content":"DOMAIN-SUFFIX,example.com,DIRECT\nMATCH,DIRECT\n"}
JSON
```

返回示例：

```json
{"valid":true,"issues":[],"truncated":false}
```

### 节点命名模板与去重（`processing.nameTemplate` / `processing.deduplicate`）

- 原生订阅/文件资源与组合的 `processing` 选项支持 `nameTemplate` 字符串；兼容写入也可经 `processing` 对象传入该字段，但 Sub-Store `process` 数组只映射 `Regex Filter` / `Regex Rename Operator` / `Regex Delete Operator` / `Sort Operator` / `Script Filter` / `Script Operator`，不支持命名模板。工作台编辑表单目前支持 `include`/`exclude`/`rename`/`deduplicate`/`sort`，订阅编辑器还支持 `nameTemplate`。
- 占位符仅 `{name}`、`{region}`、`{flag}`、`{index}`（从 `01` 起两位序号）、`{rate}`。地区由国旗表情、中文名、国家代码与中英文/城市别名表识别；模板需要 `{region}` 或 `{flag}` 而无法识别地区时回退原名；渲染结果折叠空白、空结果回退原名、按 UTF-8 边界截断到 512 字节，重名追加稳定序号 ` 2`、` 3` 保证唯一。模板最长 512 字节、不得含控制字符、只允许上述占位符（未知占位符或残留花括号被拒绝）；校验失败按无效请求拒绝（原生 400，兼容包装 `INVALID_REQUEST`）。重命名最多 32 条、替换文本与正则各最多 1024 字节。
- 应用顺序：包含/排除过滤 → 重命名 → 去重 → 命名模板 → 排序。`deduplicate` 忽略 `name`，按其余全部连接字段的 JSON 身份比较并只保留首个，因此在模板之前执行，模板不会合并或重新去重节点；`sort` 在模板之后按最终名称稳定排序。

`processing` 字段示例（放入原生 `spec.processing` 或兼容写入的 `processing` 对象；原生更新仍需带当前 `If-Match` 并提交完整 `spec`）：

```json
{
  "processing": {
    "nameTemplate": "{flag} {region} {rate} {index}",
    "deduplicate": true,
    "sort": true
  }
}
```

## D4 设备健康反馈与刷新通知

以下能力均已接入当前代码；未实现的能力不要按已完成描述。

### 设备健康反馈（客户端主动上报）

- 客户端接口：`POST /api/v1/health-report`，仅接受独立设备 Bearer 令牌（`Authorization: Bearer dvc_...`，不是管理密钥或自动化令牌），只允许 POST（其他方法 405）、要求 `Content-Type: application/json`（否则 415）；正文必须是单个 JSON 且不得含未知字段，必须同时提供 `ok`（布尔）与 `latencyMs`（整数，裁剪到 0–600000 毫秒），否则 400；正文上限 1 KiB（超限 413）。缺失/未知/已撤销令牌返回 401 + `WWW-Authenticate: Bearer`；每设备 60 秒固定窗口最多 20 次上报，超限 429 + `Retry-After`（至少 1 秒）；存储不可用 503。子站设备通过请求头 `X-Stepout-Space: substore` 路由到子站命名空间，主/子站设备令牌按数据目录隔离、互不通用。
- 管理接口：`GET /api/v1/health-devices` 返回按 ID 排序的脱敏视图 `{id,name,lastSeenAt,checks,successes,medianMs,history}`，`history` 为最近 7 个 UTC 自然日升序 `{day,checks,successes,medianMs}`（无数据补零）；`POST /api/v1/health-devices` 请求 `{"name":...}`，返回 `{"id","token"}`，`dvc_` 明文令牌仅返回一次、服务端只存摘要；`DELETE /api/v1/health-devices/<id>` 撤销，未知 ID 404，`/health-devices/<id>` 其他方法 405。管理端要求管理域鉴权与同源 Origin。
- 限制与存储：每空间最多 128 台设备、设备名 1–128 字节且不得含控制字符；存储文件 `device-health/devices.json`（目录 0700、文件 0600、上限 2 MiB、原子写入）；保留最近 128 个样本、每日 64 个样本与 7 天按天统计；进程内最多缓存 16 个存储实例、32 条分片锁。
- **语义边界**：这是客户端主动上报自身探测结果（`ok`/`latencyMs` 由客户端提供），不是服务器对订阅源或目标站点的测速/探测；服务端不主动做连通性测试，也不校验数值真实性。

### 刷新通知配置

- `GET /api/v1/notifications` 返回脱敏摘要 `{enabled,webhookConfigured,telegramConfigured,threshold}`（不含地址、Bot token、Chat ID）；`PATCH` 局部更新，缺省字段保留原值、空串清除，校验失败 400；仅同源（跨源 403），非 GET/PATCH 405；旧 `/manage/<key>/api/notifications` 不暴露（404）。配置持久化到 `notify/settings.json`（目录 0700、文件 0600、上限 64 KiB、原子写入）。工作台系统页提供通知设置。
- 字段与校验：`enabled` 布尔；`webhookUrl` 必须为无用户信息的 `https` 地址且 ≤2048 字节；`telegramBotToken` 匹配 `^[0-9]{1,20}:[A-Za-z0-9_-]{10,200}$` 且 ≤256 字节；`telegramChatId` 匹配 `^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,64})$` 且 ≤128 字节；`threshold` 1–6（默认 3）；`enabled=true` 时至少配置一个渠道。
- 触发范围（仅已实现）：刷新连续失败达到阈值时发送 `refresh_failed`，恢复后发送 `refresh_recovered`。订阅刷新成功时复用缓存中的流量信息，剩余流量不超过 10% 时发送 `flow_low`，到期时间在 3 天内或已过期时发送 `flow_expiring`。后两类按资源、事件和 UTC 日期在内存中去重，缺少相应数据时跳过。设备上报不触发通知。消息包含事件、资源短 ID、失败次数和时间，流量与到期提醒分别附带 `remainingPercent` 和 `expiresInDays`，不含资源名、URL、密钥或原始错误。内存去重上限 256、队列长度 8、非阻塞丢弃满队列、网络失败不重试且不影响刷新；出站使用 SSRF 防护传输、5 秒超时、禁止重定向、响应读取上限 4096 字节。

### 可复制示例（不含真实密钥）

密钥与设备令牌只通过环境变量或本地未跟踪配置注入，勿写入仓库、`fly.toml` 或日志；示例地址使用占位域：

```bash
# 签发设备令牌（管理域；明文 token 只返回一次）
curl -sS -X POST "http://localhost:9100/api/v1/health-devices" \
  -H "Authorization: Bearer $STEPOUT_KEY" \
  -H "Content-Type: application/json" \
  --data '{"name":"living-room-router"}'

# 客户端主动上报（独立设备令牌；子空间追加 X-Stepout-Space: substore）
curl -sS -X POST "http://localhost:9100/api/v1/health-report" \
  -H "Authorization: Bearer $DEVICE_TOKEN" \
  -H "Content-Type: application/json" \
  --data '{"ok":true,"latencyMs":42}'

# 配置刷新失败/恢复通知（只写占位地址，不提交真实 webhook 或 Bot token）
curl -sS -X PATCH "http://localhost:9100/api/v1/notifications" \
  -H "Authorization: Bearer $STEPOUT_KEY" \
  -H "Content-Type: application/json" \
  --data '{"enabled":true,"webhookUrl":"https://notify.example.invalid/hook","threshold":3}'
```

### 维护测试命令

```bash
go test -race ./internal/manager -run 'TestDeviceHealth'
go test -race ./internal/manager -run 'TestNotifications'
```

## 通行密钥、IP 归属与版本比较

- 在「我的与系统」注册通行密钥时，主管理员需重新输入管理密钥。登录页可选择浏览器或系统认证器，原密钥仍可用于登录和恢复。生产环境需通过 HTTPS 访问 `STEPOUT_HOST` 指定的域名。通行密钥绑定域名和当前主密钥，换域名或轮换主密钥后需重新注册。撤销通行密钥后，如需让已登录设备下线，请在登录设备列表中撤销相应会话。
- IP 查询仅接受单个 IPv4 或 IPv6 地址。把有使用许可的 MMDB 文件放入 `<MANAGER_DATA_DIR>/main/geo/` 或 `<MANAGER_DATA_DIR>/substore/geo/`，分别命名为 `country.mmdb` 和 `asn.mmdb`，每个最大 64 MiB。两个库均可选，服务不会自动下载。结果只说明数据库记录的归属，不能据此推断实际出口或访问质量。
- 在订阅或文件的「历史」中点「比较差异」。工作台显示变化字段及去掉相同首尾行后的正文区间大小。中间未变化的行也可能计入区间。恢复前请核对版本，若当前资源已变化，请刷新历史后重试。

## Fly.io 部署

```bash
# 1. 本地质量门禁
./scripts/check-quality.sh

# 2. 首次创建或复用已有 App（以仓库中的 fly.toml / Dockerfile 为准）
fly launch --no-deploy            # 或复用现有 App：fly apps create / fly config validate
fly volumes create data --size 1 --region <region>   # 挂载到 /data，供 CACHE_DIR 与 MANAGER_DATA_DIR 使用

# 3. 注入密钥
fly secrets set SUBSTORE_BACKEND_KEY=... MANAGER_BACKEND_KEY=... GIST_TOKEN=...

# 4. 部署并验证
fly deploy
fly status
curl -s https://stepout.woyin.me/healthz
```

注意：Fly Volume 无自动复制；单机更新存在短暂停机风险。切换前先备份旧卷与可恢复快照，并在部署环境核对 DNS、TLS 与实际域名归属，不要假设同一域名可同时绑定两个 App。域名与部署配置以下文“旧域名兼容规则”和 `fly.toml` 为准；本 README 中的部署命令需在真实环境执行验证，仓库内测试不能替代 Fly Proxy 上的公网验证。
