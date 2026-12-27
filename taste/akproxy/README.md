# akproxy 桌面 Taste

保留整个目录，直接用浏览器打开 `index.html`。按 `1` 看全图，按 `0` 回到原大，拖动空白处平移。画布使用虚构数据，所有交互都在本页完成。

- `?solo=provider` 单看 Application 样本。Meridian 的只读详情展示上游地址、脱敏 Key 与更新时间。用 Tab 聚焦模型数，按 Enter 或空格展开、收起模型清单。按 Esc 关闭，再次打开时清单默认收起。
- `?solo=subscription` 单看原来的 Atlas 订阅详情，在这里可以试用固定到侧栏、刷新额度和账号菜单。

## 新页面

先读 [桌面规范](../../docs/spec.md) 和 [渲染层决策](../../docs/adr/coss-renderer.md)。普通页从 `PageHeader` 开始，详情传入 `navigation`，空页单独使用 `Empty`。目录用 `directory-item`，只有内容和操作需要成组时才用 `Card`。字段、按钮和弹窗从 `components/ui` 引入。页面只负责排列与内容，不覆盖这些组件的字号、圆角和高度。

在仓库根目录运行以下命令。修改共用样式时编辑 `frontend/src/taste.css` 并同步内嵌副本。新增特殊布局时，在 `frontend/tests/desktop.mjs` 加入对应场景。

```sh
pnpm --dir frontend install --frozen-lockfile
node frontend/tests/taste.mjs --sync
pnpm --dir frontend run build
PLAYWRIGHT_SKIP_BROWSER_GC=1 pnpm --dir frontend exec playwright install chromium webkit
pnpm --dir frontend run test:taste
```

构建检查页面约束、字体文件和画布样式。浏览器测试用内存构建替换桌面桥，拦截网络，在 1120 × 760 检查两种语言和外观。它不启动代理，也不读写系统剪贴板。

## 样本来源

参照 `2703feb` 的桌面渲染，按相同窗口和演示数据与 `a74b1e5` 对照。旧版空态中心比内容区中心高 32 px，账号名 16/22，接入标题 14/20。统一后的标题尺度、颜色和卡片几何见画布。旧版没有 API 供应商详情，画布把上述规则用于[现有详情的字段与交互](../../frontend/src/features/source-details.tsx)。

画布运行时取自 [extract-taste](https://github.com/ibelick/skills/tree/301548b627b2415413756e85203f1cd1d47b77b4/skills/extract-taste)，保留 [MIT 许可](LICENSE)。离线副本来自应用依赖，分别遵循 [Inter OFL](Inter-OFL.txt) 与 [Geist OFL](Geist-OFL.txt)。不随仓库分发页面截图。
