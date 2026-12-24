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
| `stepout.woyin.me` | `/`、`/studio` 等管理入口 | 新界面与管理 API，默认拒绝其他域名访问管理 API；`/studio/` 已整合原 `/manage/#profile` 全部能力（系统状态、快照备份恢复、Gist 同步、兼容 Backend URL 复制）及组合订阅、限次令牌、规则转换 |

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
| `MAX_CONCURRENT_CONVERSIONS` | `2` | 冷转换并发上限 |
| `MANAGER_CONCURRENCY` / `MANAGER_MAX_QUEUE` | `2` / `0` | 管理端并发与排队上限（超限拒绝并带 `Retry-After`） |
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
| `/api/tokens` | GET | 列出令牌授权（不返回明文） |
| `/api/token` | POST | 签发令牌，明文仅返回一次 |
| `/api/token/:token` | DELETE | 撤销令牌 |
| `/api/artifacts` | GET / POST / PUT | 列出 / 创建 / 全量替换扩展产物 |
| `/api/artifact/:name` | GET / PATCH / DELETE | 读取 / 局部合并 / 删除产物 |
| `/api/sync/artifacts` | GET / POST | 产物同步（禁止自动探测、预取与无条件重试） |
| `/api/settings` | GET / PATCH | 读取 / 局部更新扩展设置 |
| `/api/archives` | GET / POST | 列出 / 创建归档记录 |
| `/api/storage` | GET | 查询扩展存储用量与限额 |
| `/api/utils/backup` | GET / POST | 下载 / 恢复整站备份（先校验后原子替换） |

**`process` 数组支持范围**：`disabled:true` 跳过；支持 `Regex Filter`（`args.regex` + `args.keep`）、`Regex Rename Operator`、`Regex Delete Operator`、`Sort Operator`、`Script Filter` / `Script Operator`（仅 `args.mode` 为空或 `script` 且 `args.content` 非空，否则 422）；其他已启用操作、`mode=link`、未知顶层字段与非 `text` 文件返回 422 `UNSUPPORTED_FEATURE`。完整契约与错误码见 [AGENTS.md](AGENTS.md)。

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
