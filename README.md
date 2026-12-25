# Stepout

Stepout 是把 Sub-Store 与 Script-Hub 的能力合并到单个 Go 进程的整合服务：纯 Go 实现，不依赖 Node.js、外部转换服务或额外数据库进程，目标部署规格为 Fly.io 单台 shared-cpu-1x / 256MB（区域 SJC 圣何塞，1× CPU、256 MB 内存），所有订阅/文件/授权/版本/审计与个人链接凭据保存在唯一业务存储根；Script-Hub 域名只保留公开转换，不提供后台管理或分享。

现有仓库基于 Script-Hub 的 Go 模块（`github.com/script-hub-org/script-hub`），配置、路由、转换与订阅处理均在 `internal/` 下，入口为根目录 `main.go`。

> 后续 AI Agent 与贡献者的开发规范、完整 API 契约与质量门禁见 [AGENTS.md](AGENTS.md)。

## 旧域名兼容规则

同一进程按可信 Host 精确分发，两个旧域名由新应用直接响应原路径（不做跳转、不依赖旧站在线）：

| 域名 | 路径 | 行为 |
|---|---|---|
| `scripthub.woyin.me` | `/`、`/file/_start_/{source}/_end_/?type=…&target=…`、`/api/convert`、`/formats`、`/version` | 仅公开转换；旧 GET、POST 原样进入 Go 转换处理器；`/manage`、`/share`、`/studio`、`/api/v1` 与密钥前缀返回 404 |
| `substore.woyin.me` | `/<旧 Backend 密钥>/api/*`、`/<旧 Backend 密钥>/download/*` | 旧 Backend 密钥经内部安全别名访问唯一业务存储（保留 RawPath、查询、请求体），沿用 Sub-Store 的 JSON 包装、编码与 User-Agent 目标推断 |
| `substore.woyin.me` | `/share/sub/…`、`/share/col/…`、`/share/file/…`、`/share/s/…`、`/share/p/…` | 公开分享、短链与个人长期只读链接（与管理域同源；旧分享/短链共用授权存储和核销计数，个人链接不核销授权） |
| `stepout.woyin.me` | `/`、`/studio`、`/studio/` | 管理域根 `/` 与 `/studio` 均 307 到 `/studio/`；`/studio/` 为 `go:embed` 工作台 SPA（登录、订阅、组合、文件、规则转换与配置检查、分享与令牌、我的与系统） |
| `stepout.woyin.me` | `/manage/<key>/`、`/manage/<key>/api/*`、`/api/v1/*` | 合法 `/manage/<key>/` 书签仅 307 到 `/studio/`（不携带密钥/查询串），旧内嵌管理页已移除；管理 API 默认拒绝其他域名与其他 Host 访问 |

旧 Backend 密钥（`SUBSTORE_BACKEND_KEY`）不再拥有主管理权限：不能登录工作台、访问 `/api/v1/*`、Passkey、自动化令牌、Backend 凭据、审计或原生 `/manage`，只能在旧域通过 `/<legacyKey>/api/*` 与 `/<legacyKey>/download/*` 使用既有兼容契约（其中 `/api/storage` 与 `/api/utils/backup` 含业务敏感数据）。`X-Stepout-Space` 已废弃，任何 `/api/v1/*` 请求带该头返回 400。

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
| `SUBSTORE_BACKEND_KEY` | 空 | 旧 Backend 兼容密钥（敏感，32–128 位 URL-safe、不得等于主密钥）；仅用于旧域 `/<legacyKey>/api/*` 与 `/<legacyKey>/download/*`，可用 Fly Secrets 预设或通过工作台/`PUT /api/v1/backend` 在线修改或热轮换（持久化到 `/data/manager/stepout-spaces.json`，不重建存储、不切换数据目录） |
| `STEPOUT_PUBLIC_ORIGIN` | 空 | 可选公开分享源（http/https 裸源）；仅当与可信管理域精确同源时生效，否则忽略并回退当前工作台同源；持久化配置 `publicOrigin` 优先 |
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

## 单业务存储、Backend API 与升级回滚

- **单一业务存储与原地复用**：进程只创建一套管理器、调度器和授权存储。`internal/server/store_layout.go` 的 `resolveBusinessRoot` 按 `substore` → `main` → `root` 选择唯一业务数据目录，均无业务数据时默认 `<MANAGER_DATA_DIR>/substore`；线上 v8 的 `/data/manager/substore`（订阅/文件/授权/版本/审计/扩展）原样原地复用，`main` 下空 `extras` 与 `runtime/backup-state.json` 不算业务数据，根层 `stepout-sessions.json`、`stepout-api-tokens.json`、`stepout-passkeys.json`、`stepout-spaces.json` 留在根。业务检测覆盖资源文档（含活动代际）、授权/审计/设备/通知/扩展记录以及嵌套 `collections`、`versions/<id>/*`、`backups`。
- **冲突保护**：若 `substore`、`main`、根目录中有两个及以上包含业务数据，启动直接失败并报 `multiple management roots contain business data; refusing to overwrite`，不搬迁、不删除、不覆盖任一侧文件。
- **Backend API（`GET/PUT /api/v1/backend`）**：仅主管理员同源；响应裸 JSON `{host,key,enabled,publicOrigin}`，永不回显主密钥。`PUT` 支持 `{key}`、`{rotate:true}`（不可同时提交 `key`）、`{host}`、`{publicOrigin}`，空更新或校验失败返回 400 且不落盘。`key` 必须 32–128 位 URL-safe 且不等于主密钥；`host` 非空且不得等于管理域或 Hub 域；`publicOrigin` 仅允许为空（分享链接回退当前可信工作台同源）或与管理域精确同源，拒绝其他域、凭据、路径、查询与片段。保存时以 0600 原子写入根层 `stepout-spaces.json` 并热更新内存，不重建存储/调度器、不切换业务目录。
- **旧空间接口下线**：`/api/v1/spaces` 与 `/api/v1/spaces/substore` 均返回 404；工作台不再显示空间切换，登录只接受主管理密钥（旧 Backend 密钥 401），持久化的 `substore` 角色会话在加载时被过滤。
- **升级与回滚**：升级不搬数据、不改写既有资源/授权/版本/审计文件，轮换只新增或更新根层 `stepout-spaces.json`。文件字段兼容 v8 的 `subStoreKey`/`subStoreHost` 与可选 `publicOrigin`；回退 v8 镜像前先备份 `stepout-spaces.json`，同一 `substore` 目录布局可被 v8 读取。升级后建议复测 8 订阅 / 5 文件 / 7 授权、版本与审计保留、旧分享 200、工作台与旧域读写双向可见、重启后计数一致。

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
go test -race ./internal/subscription -run 'TestProcessStaged|TestOptionsDisabledSteps'
go test -race ./internal/manager -run 'TestNodePreview|TestNodeSteps|TestTemplateRef|TestPreviewRestore'
go test -race ./internal/grants -run 'TestAlias'
go test -race ./internal/server -run 'TestConversionLink|TestShortShare|TestStudioAudit|TestRestorePreviewStudioRoute'
```

## Sub-Store 兼容写入 API

兼容入口位于 `/{key}/api/*`、`/manage/<key>/api/*`，旧域 `substore.woyin.me` 通过 `/<旧 Backend 密钥>/api/*` 与 `/<旧 Backend 密钥>/download/*` 访问同一业务存储。JSON 请求需 `Content-Type: application/json`，响应统一为 `{"status":"success","data":...}` 或 `{"status":"failed","error":{...}}`；单业务存储下批量 PUT 替换对应集合，写入后原生 `/manage/<key>/api/*` 立即可见。扩展数据（artifacts/settings/archives）持久化由 `internal/subextras` 提供。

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
| `/api/storage` | GET | 返回唯一业务存储完整数据快照（subscriptions/collections/files/artifacts/settings/archives，含敏感内容；不是用量/限额指标） |
| `/api/utils/backup` | GET | 仅 GET；用 `action=upload` 上传或 `action=download` 从 Gist 恢复整站备份（先校验后原子替换），POST 返回 405 |
| `/api/access-log` | GET | 返回唯一存储最近命名下载鉴权记录裸数组（仅内存、最多 100 条、新到旧） |

## D1/D2 管理能力与限制

以下能力均已接入当前代码；未实现的能力不要按已完成描述。

### 源回退与刷新阈值

- `RefreshPolicy` 支持 `disableStale`、`maxDropPercent`（`0` 或 `1–99`）、`maxStaleSeconds`（`0` 或 `1–2592000`）。
- 源更新会拒绝空内容、HTML 错误页（`text/html` / `application/xhtml+xml` 或正文以 `<` 开头）和无法解析的订阅；节点数下降严格超过阈值（`(last-current)*100 > maxDropPercent*last`）时拒绝，等于边界允许。
- 校验失败时，只有在非强制刷新、`disableStale=false`、缓存可用且请求未被取消（超时允许）时，才回退到该存储的资源版本/源 URL 与请求头隔离的最后有效副本；`maxStaleSeconds` 只能缩短基础回退保留期，不能延长。强制刷新仍会校验并拒绝超阈值骤减，不提供回退。
- 源正文上限为 8 MiB，源失败重试冷却 30 秒；公开分享下载会移除 `noCache` / `refresh`，不能触发强制刷新或覆盖来源。

### 配置版本与 If-Match

- 资源 `GET` 返回 `ETag`；`PUT` 必须带 `If-Match`（缺失 428，过期/不匹配 409）。配置变化或恢复历史时生成版本快照，分享状态变化不生成版本。
- `GET /manage/<key>/api/{subscriptions|files}/<id>/versions` 返回裸版本元数据数组与当前资源一致的 `ETag`；`POST .../versions/<version>/restore` 必须带当前 `If-Match`，恢复后生成新版本并返回新资源与 `ETag`；跨资源或未知版本返回 404。
- 版本元数据不含配置正文、URL、请求头或凭据；每资源最多 20 个版本、单个压缩版本最多 2 MiB、全局版本总量最多 16 MiB，超限按最旧裁剪并保护刚写入/被替换版本。版本历史不进入整站备份。

### 登录会话与设备撤销

- `POST /api/v1/auth/login` 校验同源 Origin 与主管理密钥（旧 Backend 密钥返回 401），签发 HttpOnly、SameSite=Strict 会话 Cookie（HTTPS 下 Secure）；勾选 `remember` 持久化 30 天，否则为浏览器会话 Cookie；会话最长 30 天；响应 `{"ok":true,"role":"main"}`。
- `GET /api/v1/auth/sessions` 返回 `{sessions, currentSessionId}`，每项含 `id/role/current/createdAt/expiresAt/device`；`DELETE /api/v1/auth/sessions/<id>` 仅同源、仅主角色可撤销（跨角色 404），撤销当前会话同时清 Cookie；`POST /api/v1/auth/logout` 撤销服务端会话并清 Cookie，旧 Cookie 重放失效。
- 会话存储 `stepout-sessions.json` 权限 0600、最多 256 条、文件读取上限 512 KiB，只保存会话 ID 摘要与设备描述，不保存明文 Cookie；旧 HMAC Cookie 首次使用会迁移为持久会话，已撤销记录不会被重建。密钥轮换后旧会话自然失效。

### 分享/下载令牌与设备名

- `POST /api/v1/token` 签发 `sub` / `file` / `col` 令牌，可带 `deviceName`（最多 128 字节）与 `token` 自定义值（最多 512 字节）；支持限次、限时、到期时间与不限（`duration` / `count` / `datetime` / `none`，`none` 不得混用任何次数或过期参数），未知期限模式拒绝签发。可选扁平 `target` / `format`（仅 `sub`/`col` 且需通过静态组合与资源存在校验），响应新增同源相对路径 `data.path`；详见下文第31–33批小节。
- 明文令牌仅在签发响应返回一次；列表不返回明文，包含独立随机 `id`、`kind/name/deviceName/used/count/expires/lastUsedAt`。`DELETE /api/v1/tokens/<id>` 按 ID 撤销；`DELETE /api/v1/token/<token>` 保留旧明文撤销入口。单一存储统一授权，管理域与旧域分享共用同一计数；授权记录最多 100000 条。
- 命名分享 `/share/sub|col|file/<name>` 每次访问都核销次数（包括缓存命中）并更新 `lastUsedAt`，撤销立即生效。
- 个人长期只读链接使用独立 `POST/DELETE /api/v1/personal-links` 与 `GET /share/p/<opaque>/<token>`，不占授权次数也不出现在令牌列表；与旧分享/令牌的有效期、权限和撤销区别见下文第35–37批小节。

### 自动化令牌（单资源权限与隐私）

- 工作台「分享与令牌」页通过 `GET/POST /api/v1/api-tokens` 列出/签发、`DELETE /api/v1/api-tokens/<id>` 撤销自动化令牌；写入要求同源 Origin。签发参数 `{name, kind, resourceId, permission, days}`：`kind` 仅 `subscriptions` / `files`，`permission` 仅 `read` / `write`，`days` 1–365，名称最多 128 字符且无控制字符，`resourceId` 匹配 `[A-Za-z0-9_-]{1,128}`。
- 令牌以 `stp_` 开头，明文仅返回一次；只持久化摘要到根层 `stepout-api-tokens.json`（0600，最多 256 条，文件上限 512 KiB），绑定主角色与主密钥代际；旧 Backend 密钥轮换不影响主自动化令牌；列表不返回明文，记录最近使用时间。
- 自动化令牌只允许精确路径 `/api/v1/<kind>/<resourceId>` 且不得带查询串、RawPath 或 Opaque：`GET` 只读/读写令牌均可；`PUT` 仅 `write` 权限可用且必须带当前 `If-Match`（缺失 428、过期 409）。其他路径/方法（含导出、删除、列表、Backend 凭据）返回 403；失效/撤销/过期返回 401，存储损坏或不可用返回 503 + `Retry-After: 1`。
- **隐私提示**：该单资源 `GET` 返回完整 `spec`，包含源 URL、请求头、脚本/模板、正文与处理配置；只读令牌也能读取其中全部敏感配置，`write` 令牌还能覆盖配置。请仅向可信自动化签发并严格限定单个资源。

### 最近访问

- `GET /api/v1/access-log` 返回单一存储的命名下载鉴权记录裸数组，按新到旧排序，仅驻留内存、最多 100 条、服务重启清空。
- 只记录 `/share/sub|col|file/<name>` 与 `/share/p/<opaque>/<token>` 的允许/拒绝尝试：允许项含 `time/kind/name/allowed:true`（名称最多 256 字节），拒绝项只保留时间与 `allowed:false`，不保存用户输入；不是全站持久审计日志。

### 存储容量与备份范围

- 资源上限：单一业务存储最多 256 个资源、单文档 8 MiB、资源文档总量受 `MANAGER_MAX_BYTES`（默认 32 MiB）限制；远程源 1–16 个 URL（文件恰好 1 个），请求头最多 32 个；脚本 128 KiB、模板 1 MiB。超限明确报错，不截断发布。
- `/api/storage` 返回唯一业务存储的完整数据快照（含订阅/文件/组合/扩展数据），不是用量或限额查询；其中可能包含敏感 URL、请求头与正文。
- 整站快照 `tar.gz` 仅包含 `manifest.json`（格式 1）与订阅/文件资源 JSON（含 Spec 中的 URL、请求头、脚本/模板、正文与分享摘要）；不包含组合、个人长期链接凭据（`personal-links/`）、分享令牌、自动化令牌、扩展数据、登录会话、版本历史或运行状态。备份最多保留 5 份、合计与单包上限 64 MiB；每日仅在数据变化时自动创建检查快照，手动快照与恢复前安全快照始终创建。
- 恢复先校验 gzip/tar、manifest、资源 ID/字段/Spec、重复项与上限，再创建恢复前安全快照并原子切换；恢复保留资源 ID 与分享摘要，但更新 `updatedAt` 并使旧 `ETag` 变化；恢复移除订阅或发现恢复前已陈旧订阅绑定时会失效这些订阅的个人长期链接（保留同一 ID 的订阅链接继续有效），组合及其稳定身份不受恢复影响。备份包含凭据，须按敏感数据保管。

### 前端入口

- `/studio` 与 `/` 均 307 到 `/studio/`；`/studio/` 是 `go:embed` 工作台 SPA，仅允许 GET/HEAD，带严格 CSP，不依赖外网或浏览器持久化密钥。
- 工作台为单一视图，不提供空间切换，也不发送 `X-Stepout-Space`；「分享与令牌」包含分享令牌、登录设备、自动化令牌与最近访问；「我的与系统」包含系统状态、备份恢复、Gist 同步、Backend 独立 API 域/凭据、公开分享源与状态。
- `STEPOUT_HOST` 配置时只有该可信 Host 可访问 `/studio/` 与 `/api/v1/*`；旧 `/manage/<key>/` 仅做固定同源 307 到 `/studio/`（有效主密钥校验后，不带密钥或查询串），旧内嵌管理页已移除；`/` 转换页保留在 Script-Hub 域。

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

- 客户端接口：`POST /api/v1/health-report`，仅接受独立设备 Bearer 令牌（`Authorization: Bearer dvc_...`，不是管理密钥或自动化令牌），只允许 POST（其他方法 405）、要求 `Content-Type: application/json`（否则 415）；正文必须是单个 JSON 且不得含未知字段，必须同时提供 `ok`（布尔）与 `latencyMs`（整数，裁剪到 0–600000 毫秒），否则 400；正文上限 1 KiB（超限 413）。缺失/未知/已撤销令牌返回 401 + `WWW-Authenticate: Bearer`；每设备 60 秒固定窗口最多 20 次上报，超限 429 + `Retry-After`（至少 1 秒）；存储不可用 503。统一单存储，带 `X-Stepout-Space` 头返回 400。
- 管理接口：`GET /api/v1/health-devices` 返回按 ID 排序的脱敏视图 `{id,name,lastSeenAt,checks,successes,medianMs,history}`，`history` 为最近 7 个 UTC 自然日升序 `{day,checks,successes,medianMs}`（无数据补零）；`POST /api/v1/health-devices` 请求 `{"name":...}`，返回 `{"id","token"}`，`dvc_` 明文令牌仅返回一次、服务端只存摘要；`DELETE /api/v1/health-devices/<id>` 撤销，未知 ID 404，`/health-devices/<id>` 其他方法 405。管理端要求管理域鉴权与同源 Origin。
- 限制与存储：单存储最多 128 台设备、设备名 1–128 字节且不得含控制字符；存储文件 `device-health/devices.json`（目录 0700、文件 0600、上限 2 MiB、原子写入）；保留最近 128 个样本、每日 64 个样本与 7 天按天统计；进程内最多缓存 16 个存储实例、32 条分片锁。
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

# 客户端主动上报（独立设备令牌；统一单存储，携带 X-Stepout-Space 会返回 400）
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

## 第14–17批工作台能力与限制

以下能力均已接入当前代码；未实现或已知缺陷会明确标注，不按已完成承诺。

### 多源转换链接与敏感字段掩码

- 工作台「规则转换」的“复制转换链接”生成旧端点链接：`/file/_start_/{输入}/_end_/?type=…&target=…[&policy=…]`。多远程来源用 `😂` 分隔后整体 `encodeURIComponent`；本地文本模式使用占位地址 `http://local.text` 并通过 `localtext=` 传正文。旧端点与 `POST /api/convert` 对多 URL、顺序、重复项、已有百分号编码、`+`、`&`、`#` 与 Unicode 的输出一致（回归：`TestConversionLink_OldFormatMatchesPOSTForRewrite`、`TestConversionLink_LocalTextMatchesPOST`）。
- 链接生成限制：远程链接与本地文本不能混合；单个远程链接不得包含保留分隔符 `😂`；多链接首项不得等于本地占位地址；链接总长超过 8192 字节会拒绝生成。`localtext` 输入不参与远程转换缓存；`refresh=true` 仍受公开刷新限流约束。`POST /api/convert` 请求体上限 2 MiB，必须提供 `type` 且提供 `urls` 或 `args.localtext` 之一。
- 掩码保存：订阅/文件编辑表单中已保存的源 URL 与自定义 Headers 打开时默认脱敏只读，点击“展开查看编辑”后才可修改；未展开直接保存时前端回传原已保存值，不会清空既有 URL/Headers（回归：`TestAssetsWave14CompatLinkAndSensitiveMasks`）。新签发分享短链接默认掩码显示，显示 30 秒后自动隐藏，退出登录立即清除。该掩码只避免肩窥，不是服务端加密，服务端仍按原值保存与返回。

### 节点预览与步骤停用

- `GET /api/v1/subscriptions/<id>/nodes` 仅管理域私有接口（需管理密钥/登录会话与同源；自动化令牌因精确路径限制返回 403；旧 `/manage/<key>/api/...` 不暴露该路由）。查询参数仅允许 `page`（1–1000000，默认 1）、`pageSize`（1–100，超过 100 但不超过 1000000 时裁剪为 100，否则 400）、`q`（名称包含，≤256 字节且无控制字符）、`protocol`（≤64 字节，小写匹配）、`source`（非负整数来源序号，0 表示未知来源）、`stage`（空或 `filter`/`rename`/`deduplicate`/`template`/`sort`/`script`）。未知或重复参数返回 400。
- 响应为裸 JSON：`{raw,filtered,duplicates,final,total,page,pageSize,protocols,sources,nodes,steps}`；`nodes` 每项仅白名单字段 `{index,name,protocol,source,rate}`，不回显连接凭据；`steps` 为固定顺序 `filter→rename→deduplicate→template→sort→script` 的 `{id,enabled,before,after}`。指定 `stage` 时在该步骤后截止，只返回该阶段节点；`script` 仅在最终或 `stage=script` 时执行。多来源的 `source` 为 1 起的 URL 序号，本地为 1；脚本执行后按完整节点内容保守映射，无法唯一匹配或重复来源冲突记为 0。
- `processing.disabledSteps` 支持上述六个固定标识，不允许重复或未知值；停用某步骤只跳过执行并保留原参数，不改变未停用时的默认行为。订阅导出与节点预览遵守 `script` 停用（回归：`TestNodeStepsDefaultAndStage`、`TestNodeStepsDisabledAndExport`、`TestProcessStagedDisabledStepsPreserveConfig`）。
- 组合订阅导出同样遵守 `processing.disabledSteps` 的 `script` 停用：`internal/manager/collections.go` 的 `gather` 在脚本步骤被禁用时跳过 `runScript` 并保留脚本与处理配置（回归：`TestCollectionDisabledScriptExportAndRestart`）。组合编辑表单提供与订阅一致的六步启停开关（过滤/重命名/去重/命名模板/排序/脚本）及命名模板输入，保存时保留原有 `processing.disabledSteps`、`nameTemplate` 与未知字段（回归：`TestAssetsWave18CollectionStepsAndProcessingPreserve`）。
- 节点预览与其他重型请求共用受控额度：队列满返回 503 + `Retry-After: 2`，等待超时 504，处理失败/无剩余节点 422，未知资源 404。

### 模板文件绑定（`templateFileId`）

- 订阅 `spec` 可用 `templateFileId` 引用同存储本地文件作为配置模板；与内联 `template` 互斥，仅订阅可设置，文件资源不能设置。引用的 ID 必须通过资源 ID 校验，目标文件必须是 `source=local` 的本地文件且自身不得再引用模板；不满足返回 400（兼容写入包装为 `INVALID_REQUEST`）。内联 `template` 上限 1 MiB；被引用文件内容受文件资源上限约束。
- 删除仍被订阅引用的模板文件返回 409，不会静默解除引用。模板在导出目标为空、`clash`、`mihomo`、`stash`、`surge` 时生效（`format=nodes` 不解析也不套用模板）；其他目标不使用配置模板。引用文件缺失、被改为远程或嵌套引用时导出返回 422 明确报错，不回退默认模板。
- 模板文件内容变化或回滚会改变依赖订阅的 ETag，并使普通导出、分享导出与强制刷新缓存穿透（回归：`TestTemplateRefValidationAndLifecycle`、`TestTemplateRefExportCacheShareAndPenetration`、`TestTemplateRefInvalidNotSilentDefault`）。兼容写入支持 `templateFileId`；自动化受限令牌的 `PUT` 即使具备 `write` 权限也不得新增或更换 `templateFileId`（403）。

### 恢复预检（`POST /api/v1/restore/preview`）

- 仅管理域私有接口，要求管理密钥/登录会话与同源；自动化令牌返回 403；仅 `POST`（其他方法 405 且 `Allow: POST`）；`Content-Type` 必须为 `application/gzip`（否则 415）；请求体上限 64 MiB；与恢复共用重型请求额度（队列满 503 + `Retry-After: 2`，超时 504）。
- 预检复用真实恢复的完整校验流：gzip/tar 可读且尾部完整；仅普通文件；唯一 `manifest.json` 且 `format=1`（旧清单缺少 `fingerprint` 允许，存在时须与实际内容指纹一致）；资源条目名必须为 `<资源ID>.json`、ID 合法且不重复、最多 256 个资源、单条 ≤8 MiB、合计不超过当前存储 `MANAGER_MAX_BYTES`；记录 JSON 不得含未知字段或多文档；记录 ID 与文件名一致、`Spec` 通过校验、`ShareDigest` 为空或 64 位小写十六进制。损坏、路径穿越、重复项与超限分别按 400/507 拒绝。
- 成功返回裸 JSON `{subscriptions,files,added,changed,removed,unchanged,fingerprint}`，仅计数与内容指纹，不含正文、URL、请求头或凭据；差异按当前存储资源内容摘要统计。预检只读：不写入资源、不生成恢复前安全快照、不残留暂存目录；工作台在预检确认后才发起真正恢复，预检失败会取消恢复（回归：`TestPreviewRestoreDiffReadOnly`、`TestPreviewRestoreRejectsInvalidArchives`、`TestPreviewRestoreLegacyManifest`、`TestRestorePreviewStudioRoute`）。

### 可撤销短链别名（`/share/s/{alias}/{token}`）

- 签发分享令牌（`POST /api/v1/token`、兼容 `/api/token` 等）可带可选 `alias`：3–32 字节小写字母、数字或连字符，首尾必须为字母或数字，唯一业务存储内唯一。**别名必须搭配随机令牌**：填写自定义 `token` 时再带 `alias` 会被拒绝；令牌仍由服务端随机生成且明文只返回一次。
- 带别名签发成功时响应额外返回 `shortPath: "/share/s/{alias}/{token}"`；列表只返回 `alias` 与授权元数据，不返回明文令牌。别名仅保存在授权记录中，磁盘仍只保存令牌摘要，不保存明文。
- `GET /share/s/{alias}/{token}` 仅在别名与令牌摘要同时匹配且授权可用时生效，核销一次次数、更新 `lastUsedAt`、记录最近访问并复用原目标导出与缓存行为；别名不匹配、令牌错误、过期、次数用尽或已撤销统一返回 404，拒绝访问不记录用户输入；非 GET 也返回 404。单一存储统一授权，撤销后别名立即失效且可重新签发；旧授权记录没有别名仍可加载，但不能走短链（回归：`TestAliasIssueConsumeListAndReload`、`TestShortShareSingleStoreAcrossDomains`、`TestShortShareConcurrentConsume`）。

### 操作审计（`GET /api/v1/audit`）

- 仅管理域管理员可读（自动化令牌 403、匿名 401、跨源 403、非 GET 405 且 `Allow: GET`），返回裸 JSON `{items:[{at,method,action,status,actor}]}`，新到旧排序。`at` 为 UTC RFC3339；`action` 为固定中文白名单（未知写路由归为“写操作”）；`actor` 仅 `admin` 或 `automation`。
- 记录范围：经管理域鉴权后进入工作台分发的 `/api/v1/*` 写请求（`POST`/`PUT`/`PATCH`/`DELETE`）。显式排除 `restore/preview`、`config-check`、`audit` 及所有读请求/OPTIONS；旧 `/manage/<key>/api/*` 直接写入、分享下载与未通过鉴权的请求不在范围内。记录不含请求路径、资源名/ID、正文、IP、令牌或错误原文。
- 存储：单一存储 `audit/operations.json`（目录 0700、文件 0600、上限 256 KiB、最近 200 条、32 分片锁、临时文件原子替换），重启后保留；审计写入失败被忽略，不影响业务响应；不进入整站备份。它不是防篡改或全站安全审计日志（回归：`TestStudioAuditWriteCoverageAndRedaction`、`TestStudioAuditPersistenceRestartIsolationAndFailure`、`TestStudioAuditRetainsLatest200`）。

### 可复现隔离压测（1 CPU / 256 MB / 无 swap）

可复跑命令（使用本机 Docker，仅临时容器与临时镜像标签，退出即清理；报告写入 `.pi-batch/stress15/`）：

```bash
scripts/stress/run.sh --short                 # 快速复测
scripts/stress/run.sh --full                  # 100/500/1000/3000 节点、并发冷/热、刷新/备份恢复与持续循环
scripts/stress/run.sh --long                  # 追加 ≥120 秒导出/刷新/快照并发重叠与逐秒采样
```

容器参数固定为 `--network none --cpus 1 --memory 256m --memory-swap 256m`，服务环境固定 `GOMAXPROCS=1 GOMEMLIMIT=144MiB MAX_CONCURRENT_CONVERSIONS=1 MANAGER_CONCURRENCY=1 MANAGER_MAX_QUEUE=4`。这是容器内隔离复现，**不等同于 Fly.io 生产实测**：容器仅回环网络与合成数据，未覆盖 Fly Proxy/TLS、外网订阅源、Gist、WebAuthn、设备健康上报与真实 Volume 行为。

第15批长模式（`--long`，2026-12-24 实际运行 121.80 s，退出码 0，passed=true）观测结果：

| 指标 | 实测值 |
|---|---|
| cgroup `memory.max` / `memory.swap.max` | 268435456 / 0 |
| `cpu.max` | `100000 100000`（1 核） |
| 整容器 `memory.peak` | 86,224,896 B（含服务、驱动与页缓存） |
| 服务进程 `VmHWM` / 采样最大 `VmRSS` | 80,156 kB / 68,288 kB |
| 驱动进程 `VmHWM` | 13,124 kB |
| `oom_kill` 增量 / `memory.events` 增量 | 0 / 全 0 |
| 长模式导出 | 13,774 次全部 200（缓存命中 10,329），P95 50.13 ms |
| 长模式刷新 / 快照 | 78 次全部 200（P95 112.71 ms）/ 40 次全部 201（P95 54.41 ms） |
| 长模式拥塞（8 并发冷导出） | 200:5 / 503:3，503 均带 `Retry-After=2` |
| 冷/热分相（10 并发） | 冷 200:5 / 503:5（`Retry-After=2`）；热 200:10 且缓存命中 10，P95 3.58 ms |
| 场景 P95（100/500/1000/3000 节点导出） | 7.13 / 19.01 / 27.98 / 73.75 ms |
| 其他场景 P95 | JS 操作 18.94 ms；5000 规则 18.69 ms；1500 节点组合 35.47 ms |
| 长模式 `/data` 逻辑字节 / 文件数 | 9,185,341 → 10,179,029（+993,688）/ 63 → 71 |
| 整轮 `/data` 逻辑字节增量 | +12,403,339 B（容器文件系统可用空间 -77,111,296 B） |
| 恢复一致性 | 恢复前后 4 个目标导出 sha256 一致 |

口径与限制：

- `memory.peak` 是整容器峰值，包含服务、压测驱动与页缓存；服务独立内存以 `/proc/<pid>/status` 的 `VmHWM` 近似，**不是 Go 堆指标**。长模式 1 秒采样，峰值为采样点最大值而非瞬时精确峰值；磁盘增长为 `/data` 逻辑字节差值，不是块级写入量。
- 冷请求 503 是 1 并发 + 4 队列下的合规早拒绝（带 `Retry-After`），不计为成功；任何非预期状态码、节点数不符或空正文判失败。
- 本次未覆盖 10000 节点上限、备份超限拒绝、人工 OOM、真实外网源、Gist、WebAuthn、设备健康上报；`SSRF_BLOCK_PRIVATE=false` 仅用于容器内 127.0.0.1 合成 mock 源，生产默认 `true` 未在本次压测中验证。`oom_kill=0` 仅表示本次运行未发生，不代表生产永不 OOM。

## 第31–33批 多目标导出、兼容检查与专属订阅链接

以下能力均已接入当前代码；未实现或已知边界明确标注。

### 导出入口与 `target` / `format`

- 管理域私有导出：`GET /api/v1/subscriptions/<id>/export`、`GET /api/v1/download/collection/<encodeURIComponent(name)>`（旧 `/manage/<key>/api/subscriptions/<id>/export` 同样标记为私有管理导出）。旧兼容下载 `/download/<name>[/<target>]`、`/download/collection/<name>[/<target>]` 与分享 `/share/sub|col|file/<name>`、`/share/s/<alias>/<token>` 也接受同一组 `target`/`format` 查询参数，但拒绝 `check`。
- `target`：`auto`、`stash`、`mihomo`、`clash`、`egern`、`surfboard`、`surge`、`surgemac`、`loon`、`shadowrocket`、`quantumultx`、`singbox`、`v2ray`、`uri`、`base64`、`json`。省略时保持旧语义：原生管理域订阅导出默认 `clash`（不按 UA 推断）；集合下载、兼容下载与分享默认按 User-Agent 推断。`auto` 先按旧 UA 优先级 `surge` → `mihomo` → `shadowrocket` → `egern` → `loon` → `stash` → `clash` 解析，未命中再匹配新增关键词 `surfboard`、`quantumult`→`quantumultx`、`sing-box`/`singbox`、`v2ray`（`surgemac` 不单独推断，Surge UA 仍按旧规则→`surge`）；未知/空回退 `clash`；`auto` 仅允许且必须显式 `format=nodes`。
- 原生管理域 `target`/`format` 严格匹配小写，未知值在非检查请求返回 400（`target_unsupported` / `format_unsupported`）；兼容/分享入口对目标与格式做去空白与小写归一化，并保留旧目标别名 `clashmeta`→`clash`，静态不兼容返回 422（兼容入口沿用旧错误信封 `UNSUPPORTED_FEATURE`）。`v2ray` 已是规范目标且输出与 `shadowrocket` 字节一致（旧 `?target=v2ray` 链接内容不变）。管理域静态不兼容（`auto`+非 `nodes`、`profile` 不支持目标、组合非 `surge` profile）返回 422。
- `format`：空（省略）完全保留旧导出语义与旧缓存键，第35批 6 个纯节点目标把空 `format` 归一为 `nodes`（与 `format=nodes` 共用缓存键）；`nodes` 仅输出纯节点订阅内容；`profile` 输出完整配置。管理域非检查请求未知 `format` 返回 400。文件资源不支持 `target`/`format` 切换（`format` 非空或 `check=1` 返回 400），导出始终返回原始文本。
- 缓存、并发 flight 与 stale 回退均按解析后的目标 + 格式隔离，不同 `target`/`format` 不会串用缓存。响应头：`clash/mihomo/stash/egern` 为 `application/yaml; charset=utf-8`；`json`/`singbox` 为 `application/json; charset=utf-8`；其余为 `text/plain; charset=utf-8`。

支持矩阵：

| target | format=nodes | format=profile |
|---|---|---|
| clash / mihomo / stash | 支持：仅 `proxies:` YAML | 仅当配置合法完整模板（YAML 映射且含 `proxies` 之外的顶层段落）时支持；无模板或仅 `proxies` 模板返回 422 `template_required`；组合订阅返回 422 |
| surge | 支持：纯代理行列表（无节标题） | 支持：空模板生成完整配置，非空模板替换/追加 `[Proxy]`；组合订阅唯一支持的 profile 目标 |
| loon | 支持：仅 `[Proxy]` 节与节点行 | 拒绝 422 `profile_unsupported` |
| egern | 支持：`proxies:` YAML | 拒绝 422 `profile_unsupported` |
| uri | 支持：URI 明文逐行（通用 URI） | 拒绝 422 `profile_unsupported` |
| base64 | 支持：URI 明文列表的标准 Base64（带填充） | 拒绝 422 `profile_unsupported` |
| shadowrocket | 支持：Base64 URI 列表（旧行为） | 拒绝 422 `profile_unsupported` |
| surfboard | 支持：Surfboard 节点行（`名称=类型,服务器,端口,...`，不含完整配置段落） | 拒绝 422 `profile_unsupported` |
| quantumultx | 支持：Quantumult X 节点行（不支持含 `=,\r\n`/控制符的名称） | 拒绝 422 `profile_unsupported` |
| singbox | 支持：`{"outbounds":[...],"endpoints":[]}`（支持 ss/vmess/vless/trojan/http/socks5/hysteria2/tuic/anytls；按官方规则校验加密/CIDR/传输字段） | 拒绝 422 `profile_unsupported` |
| surgemac | 支持：Surge Mac 策略行（与 Surge 行语法独立，不含完整配置段落） | 拒绝 422 `profile_unsupported` |
| v2ray | 支持：标准 Base64（带填充）URI 列表，与 shadowrocket 字节一致 | 拒绝 422 `profile_unsupported` |
| json | 支持：两空格缩进 JSON 数组（保留原始节点字段，`<>&` 不转义，校验节点上限/重名/无效函数值） | 拒绝 422 `profile_unsupported` |
| auto | 支持（需显式 `format=nodes`，按 UA 解析） | 拒绝 422 `auto_requires_nodes` |

### 模板与 UA 边界

- `format=nodes` 不解析也不套用模板（含内联 `template` 与 `templateFileId`），即使模板缺失或无效也仅输出节点内容。
- `format=profile` 的 `clash/mihomo/stash` 要求订阅配置合法完整模板（内联或 `templateFileId`）；`stash` 已加入模板支持目标。仅 `proxies` 模板、缺失模板或模板引用失效明确返回 422（`template_required` / `template_missing`），不回退默认模板或静默降级为 nodes。`surge` 无模板生成完整配置；组合订阅 `profile` 仅支持 `surge`。
- `auto` 在检查、预览与真实导出使用同一 UA 解析；未知 UA 回退 `clash`。工作台检查按当前浏览器 UA 展示并提示实际结果以访问设备 UA 为准。

### 兼容检查 `check=1`

- 仅私有管理导出入口接受 `check=1`：管理域 `/api/v1/subscriptions/<id>/export`、`/api/v1/download/collection/<encoded>` 与旧 `/manage/<key>/api/subscriptions/<id>/export`。旧 Backend 密钥别名、旧兼容下载、命名分享与短链一律拒绝 `check`（兼容错误信封；分享在核销前拒绝、不消耗次数），文件资源返回 400。
- `check` 仅接受唯一值 `1`，其他取值返回 400 `check_invalid`。检查与导出共用重型请求额度、模板解析与真实渲染器（`profile.CheckMode` 流式校验），不写输出缓存、不修改资源、不签发也不核销授权。
- 响应为裸 JSON（非 Sub-Store 包装）：成功 200 `{"ok":true,"target":"...","format":"..."}`（`auto` 返回解析后目标）；不兼容 422 `{"ok":false,"code":"...","message":"..."}`。`code` 为固定安全英文分类（`auto_requires_nodes`、`target_unsupported`、`format_unsupported`、`profile_unsupported`、`template_required`、`template_not_supported`、`template_too_large`、`template_invalid`、`template_missing`、`node_count_invalid`、`duplicate_node_name`、`field_or_protocol_unsupported`、`render_invalid`、`resource_unavailable`），`message` 为固定中文提示，不回显节点名、URL、密码、模板或原始错误。

### 签发、专属链接与核销

- `POST /api/v1/token`（及兼容 `/api/token`）新增可选扁平字段 `target` 与 `format`（取值同上）；只提交其一也会触发校验：必须是 `sub`/`col`（`file` 400）、枚举合法、资源存在（缺失 400）且静态组合可签发（`auto` 仅 `nodes`、`profile` 仅 `surge` 或 `clash/mihomo/stash` 订阅、组合 `profile` 仅 `surge`）。不带这两个字段时完全保留旧签发契约。`clash/mihomo/stash` + `profile` 但订阅无完整模板时签发仅做静态校验（返回 200 与链接），真实访问返回 422，不静默降级。
- 签发响应保留 `token`/`id`/`shortPath`，新增 `data.path`：命名分享为 `/share/sub|col/<PathEscape(name)>?token=<token>[&target=...][&format=...]`，别名短链为 `/share/s/<alias>/<token>[?target=...][&format=...]`；均为同源相对路径，不含管理密钥或 Backend 密钥；`shortPath` 仍为不带查询串的基础短链。
- `options.mode=none` 修复为签发不限时、不限次授权；若同时携带任何过期或次数参数（`expiresIn`、`expiresUnit`、`expiresValue`、`count`、`usedCount`、顶层 `count`/`exp`/`options.exp`）返回 400。扁平 `options.count` / `options.exp` 兼容回退，顶层值优先。
- 核销：命名分享与短链每次真实 GET 原子核销一次、更新 `lastUsedAt` 并记录最近访问；静态非法 `target`/`format`、`check`、`auto`+非 `nodes`、`profile` 不支持目标等在核销前拒绝，不增加计数。已知边界：短链在核销前无法获知资源类型，`format=profile` + `clash/mihomo/stash` 对订阅合法，若该短链实际指向无完整模板的订阅或组合，会在核销后导出返回 422（不为此扫描全部授权记录）。
- 旧链接与旧令牌：无 `target`/`format` 的旧分享链接、旧下载地址与既有令牌记录完全保持原行为；旧兼容下载保留旧 UA 推断、`clashmeta`→`clash` 别名与 `v2ray` 规范目标（正文与原 shadowrocket 字节一致）、无 `format` 时模板语义与流式信封，并接受新参数（非法参数返回 422 兼容信封）；`refresh=true` 在分享入口仍被剥离。

### 二维码与工作台隐私

- `/studio/qr.js` 由 `go:embed` 嵌入二进制并随严格 CSP 提供（`script-src 'self'`，无内联脚本/样式、`eval`、外网请求或浏览器存储）；来源为本地裁剪的 `qrcode-generator@1.4.4`（MIT，许可与修改记录见 `internal/studio/QR-NOTICE.md`）。
- `window.StepoutQR.draw(canvas, text)` 在本地 canvas 绘制白底黑块二维码（纠错级别 M、UTF-8 字节模式、最大 2331 字节、4 像素模块、4 模块静区），`clear(canvas)` 清空并归零尺寸；超长/空/非字符串/非法画布在绘制前清空并抛出带 `code` 的错误（`ERR_QR_TOO_LONG`、`ERR_QR_EMPTY`、`ERR_QR_TEXT`、`ERR_QR_CANVAS`、`ERR_QR_ENCODE`）。
- 隐私边界：二维码像素可被任何扫码器还原为含访问令牌的链接，不能用于隐藏敏感令牌；工作台默认以密码框掩码展示专属链接，仅在用户点击「显示」或「二维码」时本地展示，30 秒后自动隐藏并清除二维码，关闭弹窗、切换视图、退出登录、修改授权条件或切换导出选择时立即清空画布与敏感值；不写入 `localStorage`/`sessionStorage`/Cookie，不把明文写入 DOM 属性或 `textContent`，不发起外网请求。

### 工作台操作路径

- 订阅/组合卡片「更多 → 高级导出」或客户端列表底部「高级导出（模板 / 完整配置 / 下载）→ 打开高级导出」打开统一导出弹窗（标题「导出订阅」/「导出组合订阅」）；卡片主体点击或 Enter/空格打开 16 行客户端列表（打开零请求），第35批起卡片快捷按钮不再直接是旧「导出/预览/节点/历史/流量/分享/删除」（详见第35–37批小节）。
- 高级导出弹窗默认「自动识别（按设备 UA）」+「节点列表（nodes）」，打开即执行不核销的 `check=1`；导出客户端下拉覆盖 16 个规范目标，内容类型为「节点列表（nodes）/完整配置（profile）」；授权条件含限时/限次/到期时间/不限、有效时长、最多访问次数、到期时间、设备名称（可选）、短链别名（可选）。按钮：「重新检查兼容性」「预览内容」「下载文件」「生成订阅链接」「完成」；签发结果区有「专属订阅链接（仅显示一次）」及「复制链接」「显示」「二维码」「撤销该链接」；切换客户端/内容类型只更新链接参数不重复签发，修改授权条件后提示需要重新签发（按钮变「重新签发订阅链接」）。
- 兼容检查通过才允许预览/下载/签发；预览与下载均走管理 GET（不经过 `/share`、不核销授权），下载文件名为清理后的 `<资源名>-<规范目标>-<nodes|profile>.<扩展名>`（`clash/mihomo/stash/egern`→`yaml`，`surfboard/surge/surgemac/loon/shadowrocket/quantumultx`→`conf`，`singbox/json`→`json`，其余 `txt`）。旧「多目标导出预览」弹窗保留默认 Clash/无 format，可切目标与内容类型（含新增目标）；旧「分享链接」弹窗选择客户端/内容类型只更新 URL、不重签令牌、不含 `check`；「分享与令牌」页选择 16 客户端/内容类型、`data.path` 专属链接与本地二维码，文件类型禁用并提示。

### 维护测试命令

```bash
go test -race ./internal/profile -run 'TestWriteMode|TestCheckMode|TestExtraTargets'
go test -race ./internal/server -run 'TestExportGrant|TestExportMode32|TestExtraClients36'
go test -race ./internal/manager -run 'TestExportMode|TestCollectionNameEscaped|TestExtraTargets'
go test -race ./internal/studio -run 'TestStudio32|TestStepoutQR|TestStudio35'
```

## 第35–37批 工作台交互、16 客户端目标与个人长期链接

以下行为已按当前源码核对；全部为本地合成数据回归，未替代真实客户端导入。

### 客户端列表与卡片操作（16 行）

- 订阅/组合/文件卡片为紧凑卡片（左标 + 粗体名 + 单行来源副标题 + 右侧 3 个图标工具「更多操作 / 编辑 / 展开快捷操作」）：点「更多操作」在卡片内文档流展开第一层操作（订阅含专属分享授权、复制通用链接、刷新、预览、节点、历史版本、流量查询、高级导出；组合含专属分享授权、复制通用链接、多目标预览、高级导出；文件含分享、预览、历史版本）；点「展开快捷操作」或横向触控滑动（`|dx|>40px` 且 `|dy|<30px`）切换第二层圆形操作「克隆副本 / 导出配置 JSON / 删除」。点击订阅/组合卡片主体或聚焦后按 Enter/空格打开「客户端列表」（`clientDialog`）；文件卡片主体不可点击（无客户端列表）。按 Esc 在无打开弹窗时收起全部卡片操作层，切换视图也会收起。
- 客户端列表固定 16 行（规范小写 `target`）：通用订阅(`auto`)、Stash(`stash`)、Mihomo(`mihomo`)、Clash(`clash`)、Egern(`egern`)、Surfboard(`surfboard`)、Surge(`surge`)、Surge Mac(`surgemac`)、Loon(`loon`)、Shadowrocket(`shadowrocket`)、Quantumult X(`quantumultx`)、sing-box(`singbox`)、V2Ray(`v2ray`)、URI(`uri`)、Base64(`base64`)、JSON(`json`)。每行有「查看 / 复制 / 二维码」。打开列表**不发任何请求**，不批量检查或预签发。
- 「复制」仅在点击时调用一次 `POST /api/v1/personal-links`（订阅 `{type:"sub",resource:"<订阅ID>"}`，组合 `{type:"col",resource:"<组合名>"}`），得到 `{path:"/share/p/..."}` 后同源拼出 `?target=<target>&format=nodes` 并复制；卡片「复制通用链接」固定 `?target=auto&format=nodes`。剪贴板失败（含 Safari 手势过期）显示可见只读兜底输入（全选/手动复制），30 秒、关闭或切换后清除。
- 「查看」仅对当前行发一次管理域 `GET .../export?...&target=<target>&format=nodes&check=1`；成功打开对应客户端预览，不兼容时展示服务端安全中文原因与分类码且不打开预览。
- 「二维码」仅在点击时获取同一路径并用离线 `window.StepoutQR` 本地绘制；再次点击只清理不重发；关闭弹窗、切换视图/行、退出登录或 30 秒后清空画布像素与尺寸；不写浏览器存储，不把明文写进 DOM 属性。
- 列表底部「高级导出（模板 / 完整配置 / 下载）」默认折叠，点「打开高级导出」打开统一导出弹窗（默认「自动识别（按设备 UA）」+「节点列表（nodes）」，打开即执行不核销 `check=1`）。第35批 6 个新增目标只支持纯节点，`format=profile` 返回 422 `profile_unsupported`；`nodes` 不解析也不套用模板；无法表示的协议/字段/加密/重名/节点数返回 422 `field_or_protocol_unsupported`（或 `duplicate_node_name`/`node_count_invalid`）与固定中文提示，不回显节点名、口令或 URL，不静默降级。

### 个人长期只读链接与旧分享/令牌区别

- 管理接口 `POST/DELETE /api/v1/personal-links` 仅主管理员同源；请求严格单 JSON `{type:"sub"|"col",resource:...}`，未知字段/多文档/非法类型/缺失资源固定拒绝，响应 `Cache-Control: no-store`；POST 返回裸 `{path:"/share/p/<22位opaque>/<43位token>"}`，DELETE 返回裸 `{ok:true}`；自动化令牌 403、跨源 403、旧 Backend 密钥 401、旧域管理写入 404。文件不支持个人链接。
- 公开链接 `/share/p/<opaque>/<token>` 仅 GET，旧域与管理域可用、Hub 域 404；路径固定两段，拒绝 RawPath/Opaque/额外段；查询仅允许单值 `target`、`format=nodes`、`includeUnsupportedProxy`、`prettyYaml`/`pretty-yaml`、`noFlow`（缺省 `auto`+`nodes`，选项默认空），拒绝 `check/refresh/noCache/name/url/content/$options`、`format=profile`、重复或未知参数（400）；错误凭据统一 404 且不记录输入；复用订阅导出缓存/flight 与组合聚合/渲染重型额度，不核销任何授权；访问记录允许/拒绝尝试（不含输入）。
- 生命周期：订阅按不可变资源 ID 绑定，组合按持久化稳定身份 `_stepoutIdentity` 绑定（保存在 `collections/groups.json`，不暴露 API；旧组合缺失身份时首次签发才生成并原子写回）。更新配置、恢复历史版本、改名与重启保持同一地址；订阅删除或同名重建（新 ID）、组合删除或同名重建（新身份）、兼容批量替换移除、整站/Gist 恢复移除或恢复前已陈旧绑定均使旧链接 404，重新签发得到新地址；撤销个人链接后旧地址 404，不影响其它资源与旧分享。
- 与独立分享/令牌区别：

| 维度 | 个人长期只读链接 | 旧分享 / 签发令牌 |
|---|---|---|
| 入口 | `POST/DELETE /api/v1/personal-links`；`GET /share/p/<opaque>/<token>` | `POST /api/v1/token`、`/share`；`GET /share/sub\|col\|file/...`、`/share/s/<alias>/<token>` |
| 有效期/次数 | 长期有效只读、不核销次数（无过期/次数参数） | 可限时/限次/到期/不限，每次 GET 原子核销并更新 `lastUsedAt` |
| 权限 | 仅绑定单个订阅或组合；仅 `nodes` + 可选 `target`，永远不能访问文件/管理/自选资源 | 可签发 `sub`/`col`/`file`，可带 `target/format`（含 `profile` 静态组合校验） |
| 撤销 | 同 JSON `DELETE /api/v1/personal-links`（界面先确认）；撤销后旧地址立即 404 | `DELETE /api/v1/tokens/<id>` 或明文入口/旧分享撤销；撤销立即 404 |
| 列表/存储 | 不出现在令牌列表，不占授权次数；密文与独立密钥存 `personal-links/links.json` + `key.bin`（目录 0700、文件 0600、原子写、最多 4096 条、文件 ≤4 MiB，令牌以 AES-256-GCM 加密） | 授权记录与摘要存 `permissions/`，最多 100000 条，列表返回元数据不含明文 |

### 旧分享显式替换与专属分享授权

- 卡片「更多 → 专属分享授权」或客户端列表底部「专属分享授权」打开 `shareDialog`；**打开不发 POST、不重发也不失效既有分享**。
- 已有分享（`shared:true` 或当前会话已有路径）时按钮显示「替换现有分享」；点击先弹确认「确认替换」，取消不发请求且旧分享仍可用；确认后仅替换当前资源，旧链接立即失效。订阅/文件保留旧分享区块（客户端/内容类型只改 URL 查询参数、不重签令牌、不含 `check`），组合隐藏旧分享区块并仅提供个人长期链接或到「分享与令牌」签发令牌。
- 个人长期链接区按钮为「复制个人链接 / 二维码 / 撤销个人链接」；仅点击复制或二维码时 POST 获取，默认掩码，显示/二维码 30 秒自动隐藏并清除；撤销先确认再 DELETE 同 JSON，取消不发请求；切换视图/关闭/退出清空链接、兜底输入、二维码与在途响应，不写浏览器存储。
- 令牌页支持 16 客户端与 nodes/profile 选择（`data.path` 专属链接、本地二维码、文件类型禁用提示）；文件不存在个人链接，仍走旧分享显式确认替换。

### 备份、恢复与升级回滚影响（第35–37批）

- 个人链接凭据存于当前业务根（默认 `/data/manager/substore/personal-links/`，目录 0700、`links.json`/`key.bin` 0600，明文令牌以 AES-256-GCM 加密、独立随机密钥，最多 4096 条、`links.json` ≤4 MiB）；组合稳定身份 `_stepoutIdentity` 写入 `collections/groups.json`；均不进入整站快照/Gist 备份（备份仍只含 manifest 与订阅/文件资源 JSON）。跨卷恢复需同时保留/迁移整个 `/data/manager`（含业务根 `personal-links/` 与 `collections/groups.json`），否则原个人地址失效需重新签发。
- 整站/Gist 恢复移除订阅或发现恢复前已陈旧订阅绑定时会失效对应该订阅的个人链接；保留同一资源 ID 的订阅链接继续有效；组合不在整站备份中，恢复不会改写组合身份。
- 升级不搬迁数据、不改写既有资源/授权/版本/审计；旧组件/旧分享/旧令牌不受影响。回退到第35批前镜像时，`/api/v1/personal-links` 与 `/share/p/...` 不可用（旧分享仍可用），旧组合配置保留未知 JSON 字段但不理解个人链接用途；回滚前先备份整个 `/data/manager`，并预期回退后需继续使用旧分享或重新升级后再用个人链接。部署规格保持纯 Go 单进程、Fly.io `shared-cpu-1x` / 1 CPU / 256 MB、SJC 圣何塞、`GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`、`MAX_CONCURRENT_CONVERSIONS=1`、`MANAGER_CONCURRENCY=1`、`MANAGER_MAX_QUEUE=4`。

## 第40–42批 紧凑卡片、克隆与单资源配置导出、客户端弹窗开关

以下行为已按当前工作树源码核对（`internal/studio/{index.html,studio.js,studio.css}`、`internal/manager/resource_clone.go`、`internal/manager/export_options.go`、`internal/subscription/export_options.go`、`internal/profile/options.go`）。

### 订阅 / 组合 / 文件卡片与键盘操作

- 三种资源统一紧凑卡片：左侧资源图标、粗体名称（超长省略号，保留完整名称的可访问标签）、单行副标题（订阅：本地/远程 + 已分享 + 定时刷新；组合：N 个订阅；文件：本地/远程 + 已分享）、右侧 3 个图标工具「更多操作 / 编辑 / 展开快捷操作」。
- 第一层（更多操作，文档流内展开）：订阅 = 专属分享授权、复制通用链接、刷新、预览、节点、历史版本、流量查询、高级导出；组合 = 专属分享授权、复制通用链接、多目标预览、高级导出；文件 = 分享、预览、历史版本。第二层（展开快捷操作或触控横滑）：克隆副本（蓝）、导出配置 JSON（绿）、删除（红），删除仍走确认弹窗。
- 键盘与触控：订阅/组合卡片主体为 `role="button" tabindex="0"`，Enter/空格打开 `clientDialog`；文件卡片主体不可点击（文件不支持个人长期链接与 16 行客户端列表）；「更多操作」「展开快捷操作」为按钮并维护 `aria-expanded`；无打开弹窗时 Esc 收起全部卡片操作层；切换视图收起全部层；触控横滑阈值 `|dx|>40px` 且 `|dy|<30px` 切换第二层，不误开客户端弹窗。
- 布局保持三档（桌面/平板/手机）零水平溢出与操作按钮不被遮挡；卡片操作层位于文档流内，不使用绝对定位浮层。

### 克隆与单资源配置 JSON 导出 API（仅主管理员同源）

- `POST /api/v1/clone`：仅主管理员同源（主密钥 Bearer 或主角色会话 Cookie）；自动化令牌 403、跨源 403、匿名/旧 Backend 密钥 401、旧域/Hub 域 404；拒绝 RawPath/Opaque/查询串（400）；仅 POST（其他方法 405 + `Allow: POST`）。请求严格单 JSON（`Content-Type: application/json`，未知字段/多文档 400）：`{"type":"sub"|"col"|"file","resource":"<订阅/文件ID 或 组合名称>","name":"<新名称>"}`。成功 201 裸 JSON：`{"type":"sub","name":"新名称","id":"<32位ID>"}`（组合无 `id`），不回显资源正文。错误：未知资源 404、同名已存在 409（持锁原子检查，不覆盖）、非法名称/类型 400、存储额度/数量上限 507。
- 克隆语义：复制 `Spec` 业务定义（name、source、content 或 urls+headers、processing、script、template、templateFileId、refresh）或组合业务字段（name/subscriptions/processing/script/扩展字段）；**不复制** ID、分享摘要、版本历史、SubStore 附加元数据、个人链接身份、授权、审计或管理密钥。订阅/文件生成新 32 位 ID；组合由 `groups.Create` 生成新稳定身份并拒绝同名；订阅新名称不得含 `/`。`templateFileId` 原样复制（仍指向同一文件资源 ID）。并发同名仅 1 个 201、其余 409；克隆不复制旧分享/令牌/版本历史/个人链接。
- `GET /api/v1/config-export`：权限边界同上，仅 GET（其他方法 405 + `Allow: GET`）；查询严格仅单值 `type` 与 `resource`（缺失/重复/未知/非法 400），资源未知 404。响应 `Content-Type: application/json; charset=utf-8`、`Cache-Control: no-store`、`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`Content-Disposition: attachment; filename="<ASCII回退>"; filename*=UTF-8''<百分号编码>`；附件名 `sub-store_<sub|collection|file>_<清理后名称>.json`（控制字符与 `/\:*?"<>|` 替换为 `_`，按 UTF-8 边界截断到 120 字节）。
- 导出文档结构：`{"format":"stepout-config","version":1,"type":"sub","resource":{...}}`；`sub`/`file` 的 `resource` 为完整 `Spec`，`col` 的 `resource` 为组合 JSON（不含 `_stepoutIdentity`）；不含 ID、shareDigest、updatedAt、版本历史、substore 元数据、个人链接/授权/审计/管理密钥。订阅若引用本地模板文件（`templateFileId`），导出时把该本地文件正文展开为内联 `template` 并移除 `templateFileId`，纯内联 `template` 原样保留；引用文件缺失、非本地、嵌套或展开后超过内联模板 1 MiB 上限时明确失败（失效/远程 422，超限 507），错误不回显模板内容或内部 ID，且导出不修改源资源。克隆仍保留站内 `templateFileId` 关联（不展开）。重建方式：把 `resource.name` 改为新名称后 POST 原生 `/api/v1/{subscriptions|files|collections}`；无独立导入端点。
- **下载文件敏感内容提醒**：单资源配置 JSON、各类导出文件、整站快照与备份下载都包含订阅 URL、请求头、脚本/模板、正文或凭据等敏感配置；仅主管理员可调用/下载（备份区已提示包含凭据），下载后须按敏感数据保管，不要提交到仓库、粘贴到公共渠道或分享给不受信设备。克隆/导出不改变既有旧链接、个人链接或授权核销逻辑。

### 客户端弹窗四个开关语义、适用目标与上限

客户端列表（`clientDialog`）顶部 4 个复选项每次打开重置为默认：仅「在网页中预览」开启，其余三项关闭；不写入浏览器存储。前三项作为查询参数按固定顺序追加（`includeUnsupportedProxy=true`、`prettyYaml=true`、`noFlow=true`），默认全部省略；参数为真值语义（存在非空值即启用，如 `noFlow=` 关闭、`noFlow=false` 启用、`pretty-yaml` 为别名；工作台发送 `=true`）。

| 开关（界面标签） | 查询参数 | 语义 | 适用目标 | 上限/边界 |
|---|---|---|---|---|
| 含不支持的协议 | `includeUnsupportedProxy=true` | 显式包含目标无映射但可安全省略提示字段的节点；不伪造协议、不静默丢弃节点、不放宽安全字段校验 | Surfboard、Quantumult X、Surge Mac（省略提示字段后输出节点行）；Clash/Mihomo/Stash/JSON 默认原样保留（启用后逐字节不变）；Surge/Loon/Egern/URI/Base64/Shadowrocket/sing-box/V2Ray 仍返回 422 | 仅省略该目标对该协议既不支持也不输出的提示字段：Surfboard 省略 `packet-encoding`、`client-fingerprint`、`up`（`tfo` 在 Surfboard 的 trojan/anytls 中已支持并默认输出，不得省略）；Quantumult X 可省略 `packet-encoding`、`client-fingerprint`、`up`；Surge Mac 可省略 `packet-encoding`、`up`；`reality-opts`、`grpc-opts`、`ws-opts`、`tls`、`skip-cert-verify`、`flow`、`cipher`、`uuid`、密码等语义/安全字段永不省略；无法表达的目标固定分类 `unsupported_proxy_not_includable`（已知协议字段错误仍 `field_or_protocol_unsupported`），不产出内容 |
| 更易读的 YAML | `prettyYaml=true`（别名 `pretty-yaml`） | YAML 目标由默认 4 空格块缩进改为 2 空格块缩进，键顺序与取值不变、语义等价 | Clash/Mihomo/Stash（nodes 与 profile）与 Egern；JSON/URI/INI 目标不受影响 | 仅影响 YAML 排版；输出缓存键按选项隔离，默认（不勾选）输出逐字节不变 |
| 不查询订阅流量信息 | `noFlow=true` | 不查询流量、不输出 `Subscription-Userinfo`；`/api/v1/sub/flow/<name>` 带真值 `noFlow` 返回 400 `NO_FLOW_INFO` | 全部导出路径（管理导出、`check=1`、组合、个人链接、命名分享、短链、旧兼容下载）；文件资源忽略渲染效果 | 默认关闭；与默认导出缓存隔离；开启后工作台不展示流量/到期头，需要时单独查询流量接口 |
| 在网页中预览 | 非查询参数（仅前端） | 勾选时行「查看」走管理 GET `...&check=1` 并打开预览；取消勾选时行「查看」改为管理 GET 下载当前客户端导出文件，不发 `check=1`、不发个人链接、不核销授权 | 订阅与组合客户端列表 | 默认开启；每次打开重置；仅改变前端动作，不改变服务端契约 |

- 兼容检查失败分类为固定安全集合；`unsupported_proxy_not_includable` 使用固定中文 message（“该目标无法保留不支持的协议或字段，未生成任何输出”），不回显节点名、口令或 URL；不得提示“已自动修复”。
- 个人长期链接查询白名单放行单值 `includeUnsupportedProxy`、`prettyYaml`/`pretty-yaml`、`noFlow`；仍拒绝 `check/refresh/noCache/name/url/content/$options`、`format=profile`、重复值与未知参数（400，不记录输入）；个人链接不核销授权，旧分享/短链每次 GET 仍原子核销 1 次并更新 `lastUsedAt`。旧链接、个人权限逻辑与单机约束保持不变。

### 维护测试命令

```bash
go test -race ./internal/server -run 'TestResourceClone|TestExportOptions40|TestExportOptions41'
go test -race ./internal/manager -run 'TestExportOptions'
go test -race ./internal/subscription -run 'TestExportOptions'
go test -race ./internal/studio -run 'TestCompact40|TestStudio35|TestStudio32|TestStepoutQR'
```

## 通行密钥与版本比较

- 在「我的与系统」注册通行密钥时，主管理员需重新输入管理密钥。登录页可选择浏览器或系统认证器，原密钥仍可用于登录和恢复。生产环境需通过 HTTPS 访问 `STEPOUT_HOST` 指定的域名。通行密钥绑定域名和当前主密钥，换域名或轮换主密钥后需重新注册。撤销通行密钥后，如需让已登录设备下线，请在登录设备列表中撤销相应会话。
- 在订阅或文件的「历史」中点「比较差异」。工作台显示变化字段及去掉相同首尾行后的正文区间大小。中间未变化的行也可能计入区间。恢复前请核对版本，若当前资源已变化，请刷新历史后重试。

## Fly.io 部署

```bash
# 1. 本地质量门禁
./scripts/check-quality.sh

# 2. 首次创建或复用已有 App（以仓库中的 fly.toml / Dockerfile 为准）
fly launch --no-deploy            # 或复用现有 App：fly apps create / fly config validate
fly volumes create stepout_data --size 1 --region sjc   # SJC 圣何塞；挂载到 /data，供 CACHE_DIR 与 MANAGER_DATA_DIR 使用

# 3. 注入密钥
fly secrets set SUBSTORE_BACKEND_KEY=... MANAGER_BACKEND_KEY=... GIST_TOKEN=...

# 4. 部署并验证
fly deploy
fly status
curl -s https://stepout.woyin.me/healthz
```

注意：Fly Volume 无自动复制；单机更新存在短暂停机风险。切换前先备份旧卷与可恢复快照，并在部署环境核对 DNS、TLS 与实际域名归属，不要假设同一域名可同时绑定两个 App。域名与部署配置以下文“旧域名兼容规则”和 `fly.toml` 为准；本 README 中的部署命令需在真实环境执行验证，仓库内测试不能替代 Fly Proxy 上的公网验证。
