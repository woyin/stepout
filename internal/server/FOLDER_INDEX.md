# internal/server 文件夹索引

## 架构说明
API 层，实现 Stepout 的统一 HTTP 入口：按可信 Host 精确分发管理域（stepout）、Script-Hub 公开转换域（scripthub）、旧 Sub-Store 兼容域（substore）与未知域（404），并为每个请求选择唯一的业务存储根。

认证与工作台能力：持久会话与设备会话（session.go、session_device_store.go）、主管理密钥与旧 Backend 密钥隔离、自动化受限令牌（scoped_auth.go、scoped_tokens.go）、设备健康上报（health_device.go）、通行密钥（passkey.go）、Backend 凭据热轮换（backend.go）与旧空间头拒绝（stepout.go）。

采用 chi 路由器，使用全捕获后手动分发的路由模式（因 URL 含 "://" 会干扰 chi 的模式匹配）；旧路径在 SPA 回退与路径清理之前处理，保留 RawPath/RawQuery/重复参数/尾斜杠/方法/请求体/UA。

## 文件清单

### server.go
- **地位**: HTTP 服务核心结构
- **功能**: `Server` 结构体（chi.Mux + http.Server + Config）、`New(cfg)` 创建服务并初始化唯一管理存储/路由、`Start(addr)` 启动监听、`Shutdown(ctx)` 优雅关闭；磁盘缓存初始化及定期清理
- **依赖**: context, net/http, github.com/go-chi/chi/v5, internal/config
- **被依赖**: main.go（创建并启动服务）

### router.go
- **地位**: URL 路由分发器
- **功能**: `setupRoutes()` 注册全捕获路由、`dispatchHandler()` 按 URL 路径分发到首页 / 健康检查 / 文件处理器、`fileHandler()` 按 type 查询参数分发到重写解析器或规则解析器；URL 解析工具（buildScriptHubURL / extractReqFromURL / extractURLArg）；公开转换 API（GET/POST /api/convert）与 /formats、/version

### handler.go
- **地位**: HTTP 请求处理器集合
- **功能**: `scriptHubHandler` 生成前端页面、`rewriteParserHandler` 协调重写解析、`ruleParserHandler` 协调规则解析；`writeResponse` 统一响应写出（含 script.hub URL 替换）；`inferTargetFromUA` 从 User-Agent 推断目标平台；`baseURLFromRequest` 从 Host header 推导服务地址；结构化缓存键、同键并发合并与 GET/POST 强制刷新

### hostroute.go
- **地位**: 可信 Host 精确分发
- **功能**: `classifyHost` 区分管理域/Hub/旧域/未知；管理域根与 /studio 307 到 /studio/；旧域仅开放公开分享与旧密钥兼容 API/download；Hub 仅公开转换并拒绝 /manage、/share、/studio、/api/v1 与密钥前缀；/healthz 全局可用

### store_layout.go
- **地位**: 唯一业务存储根解析
- **功能**: `resolveBusinessRoot` 按 substore → main → root 选择含业务数据的唯一目录，默认 substore；业务检测覆盖资源文档（含活动代际）、授权/审计/设备/通知/扩展记录与嵌套 collections/versions/backups；两个及以上业务根时拒绝启动；根层认证文件（sessions/api-tokens/passkeys/spaces）不计入业务数据

### backend.go
- **地位**: 独立 Backend 凭据与公开分享源
- **功能**: `GET/PUT /api/v1/backend`（仅主管理员同源）、`{host,key,enabled,publicOrigin}` 裸 JSON、`{rotate:true}` 或 `{key}/{host}/{publicOrigin}` 校验、`stepout-spaces.json` 0600 原子持久化、热更新内存不重建存储；`publicOrigin` 仅允许空回退或与管理域精确同源

### stepout.go / session.go / session_device_store.go
- **地位**: 统一路由接入、登录会话与设备管理
- **功能**: `configureStore` 单次 `manager.New`；`rejectSpaceHeader` 对 `/api/v1/*` 的 `X-Stepout-Space` 返回 400；`handleAuthRoute` 登录/退出；`loginRole` 仅主管理密钥可登录；`dispatchPrivate` 仅主角色；持久会话文件 `stepout-sessions.json` 过滤旧 substore 角色

### scoped_auth.go / scoped_tokens.go / health_device.go / passkey.go
- **地位**: 受限凭据、设备上报与 WebAuthn
- **功能**: 自动化令牌仅精确 `/api/v1/<kind>/<resourceId>`（GET 或带 If-Match 的条件 PUT）；设备令牌仅 `/api/v1/health-report`；Passkey 仅主密钥且固定 RP/严格 Origin；旧 Backend 密钥不获得上述权限

### unified_contract_test.go / unified_isolation_test.go / spaces_test.go / stepout_test.go
- **地位**: 统一架构、布局与权限回归
- **功能**: 单存储 8/5/7 默认复用、旧域与工作台双向可见、旧分享跨域核销、Host 边界、旧密钥隔离矩阵、Backend API 与公开源校验、空间头拒绝与重启一致性

---
⚠️ **自指声明**: 当本文件夹内容变化时（新增/删除/重命名文件），请更新此索引

### stream.go / stream_test.go
- GET/POST 文件流式发送；GET 地址替换支持跨缓冲区匹配。测试固定内存缓冲及边界。

`flight.go` 为共享文件结果保留等待方引用。规则转换并发上限由配置控制。

### refresh_jobs.go / refresh_jobs_test.go
- 单任务后台调度，启动及到期检查真实缓存，失败退避，脱敏状态原子持久化，服务关闭取消。仅由配置文件控制，不新增管理接口。

### refresh_limit.go / refresh_limit_test.go
- 公开强刷同键冷却与全局频率限制，GET/POST 共享，HTTP 429 携带 Retry-After。

### flight_test.go
- 验证等待同键工作的请求可取消，并正确释放共享文件引用。

## 私有管理接入

- `server.go` 根据主管理密钥初始化唯一 `internal/manager` 与业务根，注入 SSRF 受控下载和磁盘缓存；配置、冲突或存储错误时拒绝启动。
- `router.go` 仅在启用管理时注册 `/manage/*`、`/share/*` 与 `/<主 Backend Key>/*`；旧域兼容由 hostroute/manager 的 `ServeLegacyBackend` 安全转交，不改变公开转换入口。
- `manager_test.go` 验证默认关闭、错误配置拒绝启动、私有管理路由及真实下载 SSRF 拦截。
- `backend_alias` 相关回归：`TestLegacyAliasPreservesEncodedPathAndQuery`、`TestLegacyKeyIsolationMatrix`、`TestHostRoutingBoundaries`、`TestStoreLayout*`、`TestUnifiedArchitectureContract`。
- `personal_links_http_test.go`：第36批个人长期只读链接真实 HTTP 集成回归（管理域/旧域/Hub 路由、主密钥与旧 Backend/自动化令牌/跨源权限隔离、并发与重启稳定、组合删除同名重建不继承、旧限次分享互不影响、公开参数与路径严格拒绝、DELETE 撤销）。
- `extra_client_http_test.go`：第35批 16 客户端目标在订阅与真实组合名上的管理导出/个人链接逐字节对照、无 format 等价 nodes、check/1 与 profile 拒绝、旧兼容 v2ray 别名与 Base64 解码回归（使用本地合成节点与真实 HTTP 路由）。
- `resource_clone_test.go`：第40–41批 `POST /api/v1/clone` 与 `GET /api/v1/config-export` 真实 HTTP 回归（订阅/文件/组合往返、特殊名、权限/方法/查询校验、同名 409、跨类型隔离、并发原子性与额度上限，导出文档不含 ID/授权/`_stepoutIdentity`；订阅本地模板引用展开为内联 `template` 并可在另一隔离实例重建，失效/远程 422、超限 507）。
- `export_options_test.go`：第40–41批 `includeUnsupportedProxy`/`prettyYaml`/`noFlow` 真实 HTTP 端到端回归（默认逐字节不变、选项生效与缓存隔离、个人链接白名单与授权核销、组合与旧兼容下载、Surfboard/Quantumult X/Surge Mac 可省略提示字段与不可省略安全字段 422）。
