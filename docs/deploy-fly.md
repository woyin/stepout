# Fly.io 部署指南（1× CPU / 256 MB）

本文档说明如何将 Stepout 部署到 Fly.io 单台 `shared-cpu-1x`（1× CPU、256 MB 内存）Machine，并保留现有 `scripthub.woyin.me`、`substore.woyin.me` 全部兼容地址以及新的 `stepout.woyin.me` 管理工作台。

## 1. 资源与架构约束

- **机器规格**：`shared-cpu-1x`、`cpus = 1`、`memory_mb = 256`、单台常驻（`auto_stop_machines = false`，`min_machines_running = 1`）。
- **内存与并发控制**：
  - `GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`（Go 运行时软内存目标，留足系统与页缓存余量）。
  - `MAX_CONCURRENT_CONVERSIONS=1`、`MANAGER_CONCURRENCY=1`、`MANAGER_MAX_QUEUE=4`（全局共享单一冷转换额度，超限早拒绝返回 503 + `Retry-After`）。
- **存储卷**：挂载 1 个持久化 `/data` 卷，分别存放 `/data/cache`（可重建缓存）与 `/data/manager`（唯一业务存储根与根层认证文件）。统一架构只有一个业务数据根：默认原地复用 `/data/manager/substore`（v8 线上 8 订阅/5 文件/7 授权/版本/审计/扩展），或按 `substore` → `main` → 根目录顺序选择唯一有业务数据的目录；根层 `stepout-sessions.json`、`stepout-api-tokens.json`、`stepout-passkeys.json`、`stepout-spaces.json` 始终留在 `/data/manager`，不随业务根移动。
- **单机限制**：Fly Volume 与 Machine 为一对一绑定且不自动复制，因此首期采用单台常驻 Machine，建议定期通过内置快照或 Gist 备份做好卷外容灾。

## 2. 准备配置文件

复制模板并按需修改 `app` 名称和域名（区域保持 `sjc`，即 SJC 圣何塞）：

```bash
cp fly.toml.example fly.toml
```

如需直接使用 GitHub Actions 发布到 GHCR 的现成镜像（避免本地或远程构建消耗资源），可将 `fly.toml` 中的 `[build]` 段替换为：

```toml
[build]
  image = "ghcr.io/woyin/stepout:latest"
```

## 3. 创建 App、持久化卷与 Secrets

1. 安装并登录 `flyctl`：

```bash
fly auth login
```

2. 创建应用（区域 `sjc`，即 SJC 圣何塞）与 1 GB 数据卷：

```bash
fly apps create stepout
fly volumes create stepout_data --region sjc --size 1 --app stepout
```

3. 生成并注入必需的随机密钥（32–128 位 URL 安全字符，切勿提交到仓库）：

```bash
HUB_KEY=$(openssl rand -base64 36 | tr -dc 'A-Za-z0-9_-' | head -c 48)
SUB_KEY=$(openssl rand -base64 36 | tr -dc 'A-Za-z0-9_-' | head -c 48)

fly secrets set --app stepout \
  MANAGER_BACKEND_KEY="$HUB_KEY" \
  SUBSTORE_BACKEND_KEY="$SUB_KEY"
```

> 如需使用 Gist 备份/成品发布，可追加设置 `GIST_TOKEN`：
> ```bash
> fly secrets set --app stepout GIST_TOKEN="ghp_xxx"
> ```
> 若迁移现有服务，请将 `MANAGER_BACKEND_KEY` 和 `SUBSTORE_BACKEND_KEY` 设为原服务正在使用的密钥，以保证旧订阅和发布链接无需改动。
>
> `SUBSTORE_BACKEND_KEY` 是旧 Backend 兼容密钥（仅旧域 `/api/*` 与 `/download/*`，不能登录或访问 `/api/v1/*`、Passkey、审计或原生 `/manage`）。除 Fly Secrets 预设外，也可登录 `/studio/` 在「我的与系统」通过 `GET/PUT /api/v1/backend` 在线修改或一键热轮换；配置以 0600 原子写入根层 `/data/manager/stepout-spaces.json`（兼容 v8 的 `subStoreKey`/`subStoreHost` 与可选 `publicOrigin`），仅热更新内存，不重建存储、不切换数据目录、无需重启。`host` 不得等于管理域或 Hub 域；`publicOrigin` 仅允许为空（回退当前可信工作台同源）或与管理域精确同源。工作台无空间切换。

## 4. 部署

```bash
fly deploy --app stepout
```

也可以在 GitHub 仓库 `Settings -> Secrets and variables -> Actions` 中添加 `FLY_API_TOKEN`（通过 `fly tokens create deploy -x 999999h` 生成），随后在 GitHub Actions 中手动触发 `Deploy to Fly.io` 工作流。

## 5. 绑定自定义域名与 TLS 证书

将三个域名绑定到同一个 Fly App：

```bash
fly certs add stepout.woyin.me --app stepout
fly certs add scripthub.woyin.me --app stepout
fly certs add substore.woyin.me --app stepout
```

按 `fly certs show <domain> --app stepout` 的指引配置 DNS（`A` / `AAAA` 记录，以及证书校验所需的 `_acme-challenge` CNAME 或 `_fly-ownership` TXT 记录）。

> **平滑迁移建议**：
> - 先在测试域名或 `stepout.fly.dev` 上完成全量接口与客户端导入验证。
> - 切换旧域名 DNS 前，先暂停旧服务上的写入与定时同步，完成数据备份与恢复后再切换流量，避免新旧双写。
> - 切换后保留旧实例与镜像作为回退手段，确认所有客户端正常更新后再下线旧服务。

## 6. 上线验收检查

部署完成后执行以下检查（替换 `<SUB_KEY>` / `<HUB_KEY>` 为实际密钥）：

```bash
# 1. 健康检查与工作台入口（根 / 与 /studio 应 307 到 /studio/）
curl -fsS https://stepout.woyin.me/healthz
curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' https://stepout.woyin.me/
curl -fsS -o /dev/null -w '%{http_code}\n' https://stepout.woyin.me/studio/

# 2. Script-Hub 仅公开转换（/api/v1 与 /share 应 404）
curl -fsS https://scripthub.woyin.me/formats
curl -fsS https://scripthub.woyin.me/api/convert
curl -s -o /dev/null -w '%{http_code}\n' https://scripthub.woyin.me/api/v1/subscriptions

# 3. Sub-Store 旧域兼容接口（应返回 JSON）与旧密钥权限边界
curl -fsS "https://substore.woyin.me/<SUB_KEY>/api/subs"
curl -s -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer <SUB_KEY>" https://stepout.woyin.me/api/v1/subscriptions   # 应 401/非 2xx
curl -s -o /dev/null -w '%{http_code}\n' -X POST -H 'Origin: https://stepout.woyin.me' -H 'Content-Type: application/json' -d '{"key":"<SUB_KEY>"}' https://stepout.woyin.me/api/v1/auth/login   # 应 401
curl -s -o /dev/null -w '%{http_code}\n' -H 'X-Stepout-Space: substore' -H "Authorization: Bearer <HUB_KEY>" https://stepout.woyin.me/api/v1/subscriptions   # 应 400

# 4. 跨域名密钥隔离（应返回 404）
curl -s -o /dev/null -w '%{http_code}\n' "https://substore.woyin.me/<HUB_KEY>/api/subs"
curl -s -o /dev/null -w '%{http_code}\n' "https://scripthub.woyin.me/<HUB_KEY>/api/subs"

# 5. 工作台主密钥可读取唯一业务存储（需要时用 `PUT /api/v1/backend` 验证轮换）
curl -fsS -H "Authorization: Bearer <HUB_KEY>" https://stepout.woyin.me/api/v1/subscriptions
```
> 若部署了 `SUBSTORE_BACKEND_KEY` 且未设置 `SUBSTORE_HOST` 或与 `STEPOUT_HOST`/`SCRIPTHUB_HOST` 冲突，旧域兼容入口不会启用，启动校验也会拒绝冲突配置。

## 7. 管理工作台 `/studio/` 与旧管理页

- 管理域 `/`、`/studio` 与合法 `/manage/<key>/` 均固定同源 307 到 `/studio/`（不携带密钥或查询串，其他方法 405）；旧内嵌管理页已移除。`/studio/` 整合系统状态、快照备份恢复、Gist 同步、Backend 独立 API 域/凭据、公开分享源、组合订阅、限次令牌、规则转换与配置静态检查（`POST /api/v1/config-check`）。
- 工作台只接受主管理密钥登录（`POST /api/v1/auth/login`），单一视图无空间切换；`/api/v1/spaces*` 已下线 404，任何 `X-Stepout-Space` 头返回 400。
- 旧域 `substore.woyin.me` 仅开放公开分享与旧 Backend 密钥兼容 API/download（同一业务存储）；`scripthub.woyin.me` 仅公开转换，无后台管理。

查看运行日志与内存水位：

```bash
fly logs --app stepout
fly status --app stepout
```

## 8. 升级与回滚（v8 → 统一单存储）

- **升级**：直接部署新镜像即可，不搬迁数据。唯一业务根会原地解析为 `/data/manager/substore`；`main` 下空 `extras` 与 `runtime/backup-state.json` 不被视为业务数据。根层会话/自动化令牌/通行密钥文件保留原位。启动时若 `substore`、`main`、根目录中有两个及以上包含业务数据，会明确报错 `multiple management roots contain business data; refusing to overwrite` 并拒绝启动，不删除、不合并、不覆盖任何一侧。
- **升级后验收**：`/api/v1/subscriptions` 8、`/files` 5、`/tokens` 7，版本目录/审计/扩展数据保留，旧分享路径 200，工作台与旧域写入双向可见，重启后计数与授权核销状态不变。生产升级前建议先备份 `/data/manager` 或整站快照；当前平台卷快照依赖 Fly 侧能力，代码不自动创建。
- **回滚**：`fly releases` 切回 v8 前先备份根层 `stepout-spaces.json`（若曾轮换，确保新密钥已同步到 Fly Secrets 或随备份保留）。统一代码保持 `/data/manager/substore` 目录布局与文件语义不变，v8 可读取同一目录；回退后主站工作台默认空、旧子站行为恢复属预期。
