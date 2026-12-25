# internal/subscription 文件夹索引

节点订阅解析、处理和目标客户端输出。与现有 rule/rewrite 管线独立。

- `subscription.go`：Clash YAML、URI/Base64 输入、节点验证、名称处理、去重及排序。
- `export.go`：Clash、Shadowrocket/Base64 URI、原始 URI、Loon、Egern 输出及兼容能力；已识别的客户端提示按目标规则处理；未知参数和不支持的传输明确拒绝。
- `anytls_test.go`：AnyTLS 原生 Egern/Loon 输出、证书校验默认值、混合订阅和参数别名回归测试。
- `packet_encoding_test.go`：VLESS packetEncoding 参数解析、往返、无效值及目标限制回归测试。
- `subscription_test.go`：输出结构、转义/IPv6、URI 往返、传输和 TLS 限制、未知字段、并发导出。
- `client_json.go`：第35批 JSON 节点输出（Sub-Store 语义两空格缩进数组，保留原始字段、`<>&` 不转义，校验节点数 1–10000/基础字段/重名/无效值，32 MiB 输出上限）。
- `client_singbox.go`：sing-box 纯节点 `{"outbounds":[...],"endpoints":[]}` 渲染（ss/vmess/vless/trojan/http/socks5/hysteria2/tuic/anytls，按官方加密/CIDR/传输规则校验，不可表示字段明确报错）。
- `client_surfboard.go` / `client_quantumult.go` / `client_surgemac.go`：Surfboard、Quantumult X、Surge Mac 纯节点行渲染（各自协议/加密白名单、名称分隔符与控制符校验、8 MiB 输出上限，不含完整配置段落）。
- `client_v2ray.go` / `client_text.go`：V2Ray 带填充标准 Base64 URI 列表（与 legacy shadowrocket 字节一致）及新增目标共同节点校验/输出上限/并发安全辅助；`profile.Write` 对 6 个纯节点目标走专用渲染，`WriteMode` 拒绝其 profile 模式；第40–41批 `WriteExtraNodes(..., ExportOptions)` 透传选项。
- `export_options.go` / `export_options_test.go`：第40–41批导出选项模型与 `includeUnsupportedProxy` 安全提示字段省略（Surfboard 省略 `packet-encoding/client-fingerprint/tfo/up`，Quantumult X 省略 `packet-encoding/client-fingerprint/up`，Surge Mac 省略 `packet-encoding/up`；语义/安全字段永不省略、不修改调用方节点、不可表达目标仍拒绝）。
- `client_*_test.go`：6 个新目标黄金输出、协议覆盖、不可表示字段/非法输入拒绝、不修改输入、错误脱敏、8 MiB/32 MiB 输出上限、并发与离线校验回归。

输出是节点订阅（新增 6 个目标仅支持纯节点，不支持完整配置）；真实客户端导入和连接测试需另行验收。
