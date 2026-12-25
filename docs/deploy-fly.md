# Fly.io 部署指南（1× CPU / 256 MB）

本文档说明如何将 Stepout 部署到 Fly.io 单台 `shared-cpu-1x`（1× CPU、256 MB 内存）Machine，并保留现有 `scripthub.woyin.me`、`substore.woyin.me` 全部兼容地址以及新的 `stepout.woyin.me` 管理工作台。

## 1. 资源与架构约束

- **机器规格**：`shared-cpu-1x`、`cpus = 1`、`memory_mb = 256`、单台常驻（`auto_stop_machines = false`，`min_machines_running = 1`）。
- **内存与并发控制**：
  - `GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`（Go 运行时软内存目标，留足系统与页缓存余量）。
  - `MAX_CONCURRENT_CONVERSIONS=1`、`MANAGER_CONCURRENCY=1`、`MANAGER_MAX_QUEUE=4`（全局共享单一冷转换额度，超限早拒绝返回 503 + `Retry-After`）。
- **存储卷**：挂载 1 个持久化 `/data` 卷，分别存放 `/data/cache`（可重建缓存）与 `/data/manager`（唯一业务存储根与根层认证文件）。统一架构只有一个业务数据根：默认原地复用 `/data/manager/substore`（v8 线上 8 订阅/5 文件/7 授权/版本/审计/扩展），或按 `substore` → `main` → 根目录顺序选择唯一有业务数据的目录；根层 `stepout-sessions.json`、`stepout-api-tokens.json`、`stepout-passkeys.json`、`stepout-spaces.json` 始终留在 `/data/manager`，不随业务根移动。第35批起业务根按需新增 `personal-links/`（0700 目录，`links.json`/`key.bin` 0600，个人长期只读链接密文与独立密钥，最多 4096 条、文件 ≤4 MiB），组合稳定身份以 `_stepoutIdentity` 写入 `collections/groups.json`；两者均不进入整站快照/Gist 备份。
- **单机限制与进程约束**：保持纯 Go 单进程，不引入 Node.js/外部转换服务/额外数据库进程或 swap；Fly Volume 与 Machine 为一对一绑定且不自动复制，因此首期采用单台常驻 Machine，建议定期通过内置快照或 Gist 备份做好卷外容灾，并额外保留整个 `/data/manager`（含 `personal-links/` 与 `collections/groups.json`）的卷级备份/迁移。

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

# 6. 第35–37批：16 客户端目标、个人长期链接与旧分享显式替换（替换 <订阅ID> 为合成或现有订阅 ID）
# 管理导出兼容检查（singbox 仅节点，成功 200 裸 JSON 含 ok/target/format）
curl -fsS -H "Authorization: Bearer <HUB_KEY>" "https://stepout.woyin.me/api/v1/subscriptions/<订阅ID>/export?target=singbox&format=nodes&check=1"
# 签发或复用个人长期链接：响应为裸 {"path":"/share/p/<22位opaque>/<43位token>"}；响应路径含令牌，勿写入日志/仓库
curl -fsS -X POST -H "Authorization: Bearer <HUB_KEY>" -H "Content-Type: application/json" \
  -d '{"type":"sub","resource":"<订阅ID>"}' https://stepout.woyin.me/api/v1/personal-links
# 用返回的 /share/p/... 路径验证：公开 GET（可加 ?target=json&format=nodes）应 200 且不核销旧分享；
# check=1 / refresh=1 / format=profile 应 400；DELETE 相同 JSON 请求体应返回裸 {"ok":true}，随后旧路径 404。
# 旧分享与新个人链接互不影响：打开专属分享授权不会自动重发，替换必须确认；旧限次分享仍按 access-log/令牌列表核销。
```
> 若部署了 `SUBSTORE_BACKEND_KEY` 且未设置 `SUBSTORE_HOST` 或与 `STEPOUT_HOST`/`SCRIPTHUB_HOST` 冲突，旧域兼容入口不会启用，启动校验也会拒绝冲突配置。

## 7. 管理工作台 `/studio/` 与旧管理页

- 管理域 `/`、`/studio` 与合法 `/manage/<key>/` 均固定同源 307 到 `/studio/`（不携带密钥或查询串，其他方法 405）；旧内嵌管理页已移除。`/studio/` 整合系统状态、快照备份恢复、Gist 同步、Backend 独立 API 域/凭据、公开分享源、组合订阅、限次令牌、规则转换与配置静态检查（`POST /api/v1/config-check`）。
- 第35批工作台交互：订阅卡片快捷按钮「复制通用链接 / 编辑 / 刷新 / 更多」，组合卡片「复制通用链接 / 编辑 / 更多」；点击卡片主体或聚焦 Enter/空格打开 16 行「客户端列表」（通用订阅 auto、Stash、Mihomo、Clash、Egern、Surfboard、Surge、Surge Mac、Loon、Shadowrocket、Quantumult X、sing-box、V2Ray、URI、Base64、JSON），每行「查看 / 复制 / 二维码」，打开零请求；仅点击复制/二维码才 `POST /api/v1/personal-links`，查看只对当前行做一次不核销 `check=1`；高级导出默认折叠，点「打开高级导出」才进入统一导出弹窗。
- 专属分享授权（卡片更多或客户端列表底部）打开不发请求；已有分享时按钮为「替换现有分享」，需确认「确认替换」后才替换，取消不请求且旧分享继续 200；组合隐藏旧分享区块并只提供个人长期链接或令牌页。个人链接默认掩码、30 秒自动隐藏/清除、撤销先确认；剪贴板失败显示只读兜底输入。保持严格 CSP、无浏览器存储、无外网请求。
- 工作台只接受主管理密钥登录（`POST /api/v1/auth/login`），单一视图无空间切换；`/api/v1/spaces*` 已下线 404，任何 `X-Stepout-Space` 头返回 400。
- 旧域 `substore.woyin.me` 仅开放公开分享与旧 Backend 密钥兼容 API/download（同一业务存储）；`scripthub.woyin.me` 仅公开转换，无后台管理。

查看运行日志与内存水位：

```bash
fly logs --app stepout
fly status --app stepout
```

## 8. 升级与回滚（v8 → 统一单存储）

- **升级**：直接部署新镜像即可，不搬迁数据。唯一业务根会原地解析为 `/data/manager/substore`；`main` 下空 `extras` 与 `runtime/backup-state.json` 不被视为业务数据。根层会话/自动化令牌/通行密钥文件保留原位。第35批起仅在业务根按需新增 `personal-links/`，并在 `collections/groups.json` 为组合增加 `_stepoutIdentity`；不搬迁或改写既有资源/授权/版本/审计。启动时若 `substore`、`main`、根目录中有两个及以上包含业务数据，会明确报错 `multiple management roots contain business data; refusing to overwrite` 并拒绝启动，不删除、不合并、不覆盖任何一侧。
- **备份与恢复边界**：整站快照最多 5 份、合计/单包 ≤64 MiB，仅含 manifest 与订阅/文件资源 JSON；不含组合（含 `_stepoutIdentity`）、个人长期链接（`personal-links/links.json` 与 `key.bin`）、分享/自动化令牌、扩展数据、会话、版本历史与运行状态。恢复保留资源 ID 与分享摘要但刷新 updatedAt/ETag，并失效被移除或恢复前已陈旧的订阅个人链接（保留同一 ID 的链接继续有效）；组合不在备份中，恢复不改写组合身份。生产升级前先备份整个 `/data/manager`（含 `personal-links/` 与 `collections/groups.json`）或整站快照；跨卷迁移必须保留整个 `/data/manager`，否则个人链接需重新签发。当前平台卷快照依赖 Fly 侧能力，代码不自动创建。
- **升级后验收**：`/api/v1/subscriptions` 8、`/files` 5、`/tokens` 7，版本目录/审计/扩展数据保留，旧分享路径 200，工作台与旧域写入双向可见，重启后计数与授权核销状态不变；第35批另验收 `POST /api/v1/personal-links` 返回 `{path:"/share/p/..."}`、公开 `/share/p/...` 读取 200 且拒绝 `check=1`/`profile`、`DELETE` 后 404、`/share/p/...` 不核销旧分享，16 客户端管理/个人/check 对照一致。
- **回滚**：`fly releases` 切回 v8 前先备份整个 `/data/manager`（含根层 `stepout-spaces.json`、业务根 `personal-links/` 与 `collections/groups.json`；若曾轮换，确保新密钥已同步到 Fly Secrets 或随备份保留）。统一代码保持 `/data/manager/substore` 目录布局与文件语义不变，v8 可读取同一目录并保留未知 JSON 字段（含 `_stepoutIdentity`）；但旧代码不提供 `/api/v1/personal-links` 与 `/share/p/...`，回退后个人链接不可用（旧分享/令牌仍可用），重新升级后可沿用原 `personal-links/` 目录。回退后主站工作台默认空、旧子站行为恢复属预期。
