# ICONS-NOTICE — internal/studio/icons.svg 图标来源与许可说明

本目录的 `icons.svg` 是 Stepout 工作台自绘的本地 SVG 图标雪碧图，通过 `go:embed` 编译进二进制，并由同源精确路由 `/studio/icons.svg` 以 `image/svg+xml; charset=utf-8` 提供。文件不访问网络、不引用外部资源、不包含脚本、内联样式、事件处理器或外部字体，可直接用于严格 CSP 工作台。

## 来源与许可

- 全部功能图标与客户端图标（含 `brand` 交织标识、`client-loon` 热气球、`client-shadowrocket` 火箭等）均为 Stepout 第40批原创绘制，使用基础几何图元与路径构成。
- 未复制、嵌入或再分发任何第三方商标、品牌素材、字体或图标库文件；客户端图标仅以简洁轮廓表达各客户端的常见形态特征，不代表与相应项目存在官方关联。
- 原创内容随 Stepout 项目仓库一同分发，适用项目仓库既有许可；如后续替换为有明确开源许可的官方资产，须在本文件记录上游项目、版本、许可与本地修改。

## 技术约定

- 每个 `<symbol>` 均声明 `viewBox="0 0 24 24"`，通过 `<use href="/studio/icons.svg#ID">` 同源引用。
- 所有图形仅使用 `currentColor`（`fill` / `stroke`），不写死颜色，自动适配亮暗主题；可通过宿主元素 `color` 设置品牌粉色等强调色。
- 文件仅包含 `<svg>` 根、`<symbol>`、`<g>`、几何图元与路径，无 `<script>`、`<image>`、`<text>`、`style=` 或 `on*` 属性。
