# Fly.io 部署指南（1× CPU / 256 MB）

本文档说明如何将 Stepout 部署到 Fly.io 单台 `shared-cpu-1x`（1× CPU、256 MB 内存）Machine，并保留现有 `scripthub.woyin.me`、`substore.woyin.me` 全部兼容地址以及新的 `stepout.woyin.me` 管理工作台。

## 1. 资源与架构约束

- **机器规格**：`shared-cpu-1x`、`cpus = 1`、`memory_mb = 256`、单台常驻（`auto_stop_machines = false`，`min_machines_running = 1`）。
- **内存与并发控制**：
  - `GOMAXPROCS=1`、`GOMEMLIMIT=144MiB`（Go 运行时软内存目标，留足系统与页缓存余量）。
  - `MAX_CONCURRENT_CONVERSIONS=1`、`MANAGER_CONCURRENCY=1`、`MANAGER_MAX_QUEUE=4`（全局共享单一冷转换额度，超限早拒绝返回 503 + `Retry-After`）。
- **存储卷**：挂载 1 个持久化 `/data` 卷，分别存放 `/data/cache`（可重建缓存）与 `/data/manager`（私有订阅、组合、令牌、快照等持久数据）。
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
> `SUBSTORE_BACKEND_KEY` 为 Sub-Store 独立命名空间密钥，除通过 Fly Secrets 预设外，也可登录 `/studio/` 在「我的与系统」中在线修改或一键热轮换；配置持久化到 `/data/manager/stepout-spaces.json`，立即生效无需重启，并可在工作台顶部直接切换管理两个命名空间。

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
# 1. 健康检查
curl -fsS https://stepout.woyin.me/healthz

# 2. 工作台静态入口
curl -fsS -o /dev/null -w '%{http_code}\n' https://stepout.woyin.me/studio/

# 3. Script-Hub 公开格式接口
curl -fsS https://scripthub.woyin.me/formats

# 4. Sub-Store 兼容接口（应返回 JSON）
curl -fsS "https://substore.woyin.me/<SUB_KEY>/api/subs"

# 5. 跨域名密钥隔离（应返回 404）
curl -s -o /dev/null -w '%{http_code}\n' "https://substore.woyin.me/<HUB_KEY>/api/subs"
```

## 7. 管理工作台 `/studio/`

- `/studio/` 已整合原 `/manage/#profile` 全部能力：系统状态、快照备份恢复、Gist 同步、兼容 Backend URL 复制；并支持组合订阅、限次令牌与规则转换。
- Sub-Store 使用独立命名空间密钥 `SUBSTORE_BACKEND_KEY`：可通过 Fly Secrets 预设，也可登录 `/studio/` 在「我的与系统」里在线修改或一键热轮换，持久化到 `/data/manager/stepout-spaces.json`，立即生效无需重启。
- 工作台顶部可直接切换管理两个命名空间。

查看运行日志与内存水位：

```bash
fly logs --app stepout
fly status --app stepout
```
