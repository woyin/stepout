# 管理界面来源与许可

早期内嵌的第二套管理页面（`index.html`、`management.css`、`management.js`、`icons.svg`）已在统一管理架构中移除；唯一管理前端是 `internal/studio` 通过 `go:embed` 编译进二进制的工作台。旧 `/manage/<key>/` 书签在合法密钥校验后只做固定同源重定向到 `/studio/`，不返回页面、不携带密钥。

下列历史素材曾在被移除的旧页面中使用，许可与来源记录保留如下：

- 管理界面的导航、响应式容器、卡片、配色与编辑表单样式曾改编自 [Sub-Store Front-End](https://github.com/sub-store-org/Sub-Store-Front-End)，遵循 GNU GPL v3.0；仓库根目录的 `LICENSE` 提供许可全文。
- 参考版本：`8dc19320894a9dbb3569e8bf3e41057491e39b90`（2026-10-19 获取）。
- 工具图标曾来自 [Font Awesome Free 6.7.2](https://github.com/FortAwesome/Font-Awesome/tree/6.7.2/svgs/solid)，图标遵循 [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)。
