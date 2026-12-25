# internal/manager 文件夹索引

私有订阅与文件管理模块。默认关闭，通过 Backend URL 验证管理员；资源分享使用独立摘要 token。

- `source.go`：同源下载合并、磁盘源缓存、HTTP 条件更新、失败冷却及凭据隔离。
- `scheduler.go` / `runtime.go`：按到期时间与变更唤醒、前台额度保留、后台刷新退避及持久状态、聚合指标。
- `hotpath.go` / `preparation.go`：元数据鉴权、独立有界缓存读取、活跃转换临时共享节点。
- `backup_check.go`：配置/权限数据指纹及持久化检查时间，跳过重复自动快照。
- `hotpath_test.go` / `deadline_test.go`：热点路径、取消与背压、调度优先级、备份去重及列表基准。
- `backup.go` / `admin.go`：有界快照、原子代次恢复及鉴权管理接口。
- `optimization_test.go`：源复用、304、回退、版本冲突、调度恢复、快照校验及读取保护。
- `store.go`：资源模型、轻量元数据索引、验证、原子 JSON 持久化、永久数据预算、分享轮换与撤销。
- `handler.go`：管理/分享路由、来源读取、私有磁盘导出缓存、并发合并与超时。
- `handler.go` 的 `redirectLegacyPage`：旧 `/manage/<key>/` 书签在合法密钥校验后固定同源 307 重定向到 `/studio/`，不传递密钥与查询串，也不再内嵌第二套管理页面与专属资产。
- `UI-NOTICE.md`：界面与素材来源、上游版本及 GPL-3.0 许可说明。
- `manager_test.go`：权限、资源隔离、重启、缓存撤销、远程失败、并发合并和目录校验。

数据目录必须与 cache 目录隔离；不保存分享 token 明文；不记录原始来源或凭据。

- `subscription_compat_test.go`：混合 URI 订阅经公开分享接口输出 Egern 的首次转换、缓存命中和 UDP 映射回归测试。
- `backend_alias.go`：旧 Backend 密钥内部安全别名，仅允许旧域 `/<legacyKey>/api/*` 与 `/<legacyKey>/download/*` 转交主存储，保留 RawPath/查询/请求体并拒绝根路径与 `/manage`。
- `unified_store_test.go`：旧 `/manage/<key>/` 固定同源 307 到 `/studio/`、旧兼容写入与工作台/原生版本/审计/授权共用同一存储的回归。
- `store.go` / `compat.go` / `studio.go`：统一架构下原生、Sub-Store 兼容与 `/api/v1/*` 共用唯一资源存储；组合、授权、扩展与审计目录位于唯一业务根下。


- `compat.go`：原版发布 API 路由、响应包装、JSON 请求与原文下载；完整兼容入口独立于原生同名文件列表接口。
- `compat_model.go`：原版扁平文档与原生资源映射、按名称或 ID 查找、原子合并更新及描述元数据保留。
- `compat_store.go`：完整订阅/文件集合的验证、安全快照和原子替换，复用快照恢复的数据代切换。
- `compat_test.go`：发布契约、冲突、编码名称、元数据持久化、并发、远程请求头及批量替换回归测试。
- `personal_link.go` / `personal_http.go` / `personal_lifecycle.go`：第36批个人长期只读链接。管理接口 `POST/DELETE /api/v1/personal-links` 严格单 JSON `{type:"sub"|"col",resource}` 返回裸 `{path:"/share/p/<22位opaque>/<43位token>"}` / `{ok:true}`；公开 `GET /share/p/{opaque}/{token}` 仅允许单值 `target` 与 `format=nodes`、拒绝 `check/refresh/profile` 与额外参数、不核销授权并复用订阅导出缓存/flight 与组合渲染重型额度。凭据存业务根 `personal-links/links.json` + 独立 AES-256-GCM `key.bin`（0700/0600、原子写、最多 4096 条、文件 ≤4 MiB），明文令牌不落盘；订阅绑定不可变 ID、组合绑定 `collections/groups.json` 的 `_stepoutIdentity`；删除/同名重建/兼容批量替换/整站与 Gist 恢复失效对应链接，更新/改名/版本恢复/重启保持。
- `personal_link_test.go` / `personal_links_lifecycle_test.go`：个人链接签发/撤销/重启/并发/路径与查询拒绝/加解密/上限/生命周期与恢复失效回归。
- `extra_targets_test.go`：第35批新增 6 个纯节点目标（surfboard/quantumultx/singbox/json/surgemac/v2ray）的目标解析、旧别名、UA、签发、缓存隔离、兼容下载/分享与脱敏错误矩阵回归；`export_mode.go` / `export_grant.go` / `hotpath.go` / `render.go` 同步 16 客户端与扩展名辅助函数，`backup.go` / `compat*.go` / `gist.go` / `admin.go` 接入个人链接失效钩子。
