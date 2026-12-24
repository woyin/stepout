# Stepout 隔离压测（D10，第15批）

本目录提供可复跑的隔离压测客户端与启动脚本，只使用 Go 标准库，不改主模块依赖与基线。

## 运行

```bash
# 完整模式：100/500/1000/3000 节点，10 并发冷/热，20 轮持续循环
scripts/stress/run.sh --full

# 短模式：100/500 节点，缩减循环，用于快速复测
scripts/stress/run.sh --short

# 长模式：额外运行 ≥120 秒刷新/导出/快照并发重叠，每秒采样并校验错误响应与恢复一致性
scripts/stress/run.sh --long
# 可自定义最短时长（秒）
scripts/stress/run.sh --long --long-min 120
```

脚本执行流程：

1. `CGO_ENABLED=0 GOOS=linux GOARCH=arm64` 交叉编译当前服务二进制到 `.pi-batch/stress15/build/`。
2. 在 `scripts/stress` 独立 `go.mod` 下编译仅标准库的 `stressdriver`。
3. 用临时 rootfs 与 `docker import` 生成本次唯一标签的本地镜像（等价 `FROM scratch`，不拉取外部镜像）。
4. 以唯一容器名运行，参数固定为 `--network none --cpus 1 --memory 256m --memory-swap 256m`；服务环境固定 `GOMAXPROCS=1 GOMEMLIMIT=144MiB MAX_CONCURRENT_CONVERSIONS=1 MANAGER_CONCURRENCY=1 MANAGER_MAX_QUEUE=4`。
5. 退出时仅清理本次容器、本次镜像标签与临时 rootfs，不触碰已有容器或宿主数据。

## 容器内结构

- 驱动进程 `stressdriver` 作为容器 PID 1，启动 `/stepout` 子进程。
- 服务监听 `127.0.0.1:9100`，数据写入容器内 `/data`（不挂载宿主目录）。
- 驱动在 `127.0.0.1` 启动小型合成 mock 源，仅用于验证远程抓取与刷新；因此本次测试容器显式设置 `SSRF_BLOCK_PRIVATE=false`。容器为 `--network none`，不存在外网出口；生产默认 `true` 未改变。
- `/reports` 挂载到 `.pi-batch/stress15/`，仅用于写出报告、摘要与日志。

## 覆盖范围

- 100/500/1000/3000 节点本地订阅真实导出（clash/uri，1000 节点追加 surge）。
- 组合订阅聚合导出。
- JS `operator` 脚本执行与重命名。
- 大规则集 `POST /api/convert`（5000 条，短模式 1000 条）。
- 10 并发冷导出（不同资源，验证 1 并发 + 4 队列下 503 + `Retry-After` 早拒绝，并按 `Retry-After` 退避后重试成功）与 10 并发热导出（全部 200 且 `X-ScriptHub-Cache: HIT`）；报告中冷/热分相分别展示状态码分布、缓存命中与退避头取值。
- 错误响应：未鉴权 401、未知资源 404、方法不允许 405、错误内容类型 415、非法 JSON 400；长模式追加 503 拥塞与退避重试。
- 本地刷新、回环远程源刷新（源内容递增以证明刷新生效）、刷新后导出。
- 备份创建、列表、下载 tar.gz 校验（manifest 与资源条目数）及恢复后导出。
- 持续循环导出/组合/JS/刷新。
- 长模式（`--long`）：2 个导出协程 + 1 个刷新协程 + 1 个快照协程并发重叠运行 ≥120 秒；每秒采样 `/sys/fs/cgroup/memory.current`、服务 `VmRSS`、`/data` 逻辑字节与文件数，报告峰值与增长；末尾校验错误响应与恢复前后导出 sha256 一致。
- 全程记录状态码分布、耗时、`/sys/fs/cgroup` 的 `memory.peak`、`memory.current`、`memory.events`、`memory.swap.max`、`cpu.max`、OOM 计数、`/data` 磁盘增量。

## 输出

- `.pi-batch/stress15/report.json`：机器可读完整报告（含 `cold`/`hot` 分相与 `longRun` 采样）。
- `.pi-batch/stress15/summary.md`：中文摘要与场景表。
- `.pi-batch/stress15/service.log`：服务进程日志。
- `.pi-batch/stress15/run.log`：启动脚本与驱动进度日志。

## 指标口径与缺口

- `memory.peak` 是整容器峰值，包含服务、负载驱动与页缓存；服务独立内存另记 `/proc/<pid>/status` 的 `VmHWM`（整进程 RSS 峰值，不是 Go 堆指标）。驱动内存单独记录 `VmHWM`，用于区分负载开销。
- 长模式采样间隔 1 秒，峰值取采样点最大值而非瞬时精确峰值；磁盘增长为 `/data` 逻辑字节差值，不是块级写入量。
- 503 仅按合规早拒绝核验（状态码与 `Retry-After`），不计为成功；任何非预期状态码、节点数不符或空正文都会判失败。
- 未覆盖真实外网源、Gist、WebAuthn、设备健康上报、10000 节点上限、备份超限拒绝与人工 OOM 场景。
- `SSRF_BLOCK_PRIVATE=false` 仅用于隔离容器内回环 mock 源；生产默认配置的 SSRF 拦截未在本次压测中验证。
