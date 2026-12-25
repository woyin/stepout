# QR-NOTICE — internal/studio/qr.js 第三方许可与来源说明

本目录的 `qr.js` 内嵌了浏览器本地二维码矩阵生成核心，供严格 CSP、纯离线的工作台导出窗口使用。文件不访问网络、不依赖外部资源或 Node.js 运行时，也不使用内联样式、内联脚本、`eval` 或 `new Function`。

## 来源

- 项目：`qrcode-generator`（QR Code Generator for JavaScript）
- 版本：1.4.4（npm 包 `qrcode-generator@1.4.4`）
- 作者：Kazuhiko Arase
- 许可：MIT License
- 上游标识：https://github.com/kazuhikoarase/qrcode-generator

## 本地修改（Stepout 第31批）

- 仅保留二维码矩阵生成核心与 UTF-8 字节转换，移除了未使用的 HTML/SVG/GIF/DataURL 渲染辅助函数、SJIS 构建辅助与 UMD 导出封装。
- 移除注释中的外部 URL，改为指向本说明与本地文件。
- 追加 `window.StepoutQR` 接口：`draw(canvas, text)` 以白底黑块和 4 模块静区绘制二维码，`clear(canvas)` 清空画布并归零尺寸；提供 `maxBytes`、`cellSize`、`quietZone` 常量。
- 采用标准 UTF-8 字节编码与版本 40-M 的 2331 字节容量上限；内容过长或无效时抛出带 `code` 的明确错误，并先清空画布。
- 不引入任何网络请求、浏览器存储访问、内联样式或动态代码执行。

## MIT License

Copyright (c) 2009 Kazuhiko Arase

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
