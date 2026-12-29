# akproxy 桌面 Taste

用浏览器打开 [index.html](index.html)。按 `1` 看全图，按 `0` 回到原大，拖动空白处平移。按 `M` 可在本地画布标注。保留整个目录即可离线使用。画布使用虚构服务、演示数据和自绘图标，复制、登录、代理和更新操作只在样本内模拟。

## 从哪里看

- [配色](index.html?solo=palette)、[字体](index.html?solo=fonts)和[字号层级](index.html?solo=scale)给出基础数值。设计规则和避免事项写在 `index.html` 首个样本之前。
- [空态](index.html?solo=empty)里点「从模板添加」，试试搜索、方向键、回车和 Esc。[订阅选择器](index.html?solo=subscription)展示已接入数量，[账号卡](index.html?solo=usage)展示额度与更多操作。
- [主导航与连接信息](index.html?solo=layout)可切换四个页面、显示密钥。[页级标签](index.html?solo=navigation)支持左右键。[命令面板](index.html?solo=guide)可点击复制，展开下方说明可看图标和文字的对齐方式。
- [紧凑浮层](index.html?solo=fields)里留空保存可看错误状态，按 Esc 放弃草稿。[按钮](index.html?solo=buttons)并排展示五种状态。[更新卡](index.html?solo=update)可展开说明、稍后处理或重新预览。
- [卡片动效](index.html?solo=motion)可暂停、手动开合和刷新。开启系统「减少动态效果」会停止自动播放和位移。[Meridian 详情](index.html?solo=provider)用同一套规则设计了窄版应用示例。Tab 聚焦模型数，回车或空格开合，Esc 关闭。

## 取样与边界

本次以 `73a33ec`（v1.0.2）的桌面渲染器和 [共用样式](../../frontend/src/taste.css) 为准。用 [演示桥](../../frontend/tests/fixture.mjs) 在 macOS Chromium 渲染 1120 × 760 中文窗口，读取明暗接入页和浅色订阅、来源、设置、更新等场景的计算样式及像素。原来的 13 个样本保留 ID 和位置，新增 `update`。画布不需要联网或启动 Wails。

主导航高 36 px，接入内容宽 720 px，账号卡 354 × 218 px，设置浮层宽 320 px，收起说明的更新卡 336 × 116 px。样本裁掉外围窗口留白，命令区与模板列表按画幅收窄，订阅列表只列六个示例。动效用局部 CSS 与 Web Animations 演示节奏，不含系统窗口、原生桥或音效。Meridian 是设计延伸，线上详情仍为双栏。

色带取自接入页的终端标签，按整窗像素面积加权。RGB 最大与最小通道相差超过 18 的像素归入彩色，其余按平均亮度匹配最近的中性色。色带最右端用蓝色代表全部彩色像素。色点列出常用颜色，绿色和红色用于状态。浅色卡片和页面都可用白色，深色的背景与面板分开统计。

## 维护

新页面先读 [桌面规范](../../docs/spec.md) 和 [渲染层决策](../../docs/adr/coss-renderer.md)。共用样式改在 `frontend/src/taste.css`，变更后运行 `node frontend/tests/taste.mjs --sync` 同步内嵌副本。独立样本的样式和标记在 `index.html` 的模板里，交互在 `specimens.js`。调整字体依赖时，同时更新本目录的字体和许可。

在仓库根目录单独验证画布。需要安装前端依赖与 Playwright 的 Chromium、WebKit。

```sh
node frontend/tests/taste.mjs
node frontend/tests/desktop.mjs --canvas
```

第一项检查共用样式、字体字节与页面约束。第二项只打开离线画布，在两个引擎中检查样本交互，不运行桌面全站视觉套件。

画布运行时取自 [extract-taste](https://github.com/ibelick/skills/tree/301548b627b2415413756e85203f1cd1d47b77b4/skills/extract-taste)，保留 [MIT 许可](LICENSE)。三款拉丁字体采用应用依赖的 OFL 文件，分别为 [Inter](Inter-OFL.txt)、[JetBrains Mono](JetBrainsMono-OFL.txt) 和 [Bricolage Grotesque](Bricolage-OFL.txt)。中文使用系统字体。
