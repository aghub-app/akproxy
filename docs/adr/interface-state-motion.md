# 界面状态动效的边界

- 状态：已采纳

## 背景

窗口以 React、Base UI、React Router 8 和 CSS 实现，Toast、弹窗、标签指示器和开关已有动效。页内条件渲染与语义状态切换已由 Motion for React 处理。在统一桌面页面结构后，为页面切换补齐克制的视觉连续性，同时必须保证顶栏与侧栏稳定、不拖慢高频导航，并兼顾 macOS WKWebView 与 Chromium 表现。

## 决定

### 页内状态变化

页内低频语义状态变化（首页状态、新增账号卡片、两项条件设置字段、更新对话框阶段说明）由呈现层使用 Motion for React 的声明式组件和退出管理触发；共享进入缓动为 `cubic-bezier(0.23, 1, 0.32, 1)`，只动画透明度与变换，时长不超过 200ms。设置条件字段在退出开始即禁用交互与聚焦；减少动态效果时移除位移和缩放，缩短为 100ms 淡入。

### 桌面页面切换

桌面页面切换采用浏览器原生 Same-Document View Transitions（`document.startViewTransition`），通过 React Router 8 内置 `<Link viewTransition>`、`navigate(..., { viewTransition: true })`、`useViewTransitionState` 与 `react-router/dom` 的 `RouterProvider` 配合纯 CSS `::view-transition-*` 规则实现，不引入额外依赖：

- **仅主内容区参与转场**：仅在转场活跃期间通过 `:root[data-view-transition]` 将 `:root` 设为 `view-transition-name: none`，并将 `<main>` 设为 `view-transition-name: page-content`（配合 `::view-transition-group(page-content) { overflow: clip; }` 防止 10px 水平位移越过侧栏边界），顶栏与侧栏完全不进入快照，静止且不闪烁；所有 `::view-transition-*` 伪元素设 `pointer-events: none` 不阻断交互。
- **分级时长与缓动**：统一沿用 `cubic-bezier(0.23, 1, 0.32, 1)`。顶层同级切换（`fade`）使用 140ms 纯透明度淡入淡出，无位移；订阅总览与已绑定订阅详情进出（`enter` / `back`）使用 140ms 退场 / 170ms 进场与 10px 水平轻移（进入左移、返回右移），并以 `useViewTransitionState("/subscriptions") && useViewTransitionState("/<id>")` 仅在本次进出的目标订阅品牌图标上激活 `view-transition-name: subscription-icon`，未固定到侧栏（两端显示同一服务名）时同步在紧凑贴合文字宽度的名称节点上激活 `view-transition-name: subscription-title`，确保任意时刻至多一个图标与名称声明对应名称，既无命名冲突，也不会在固定订阅互切或标题文本不同时错误变形。
- **无感降级与减少动态效果**：不支持 `document.startViewTransition` 时 React Router 自动即时提交路由更新；`@media (prefers-reduced-motion: reduce)` 以纯 CSS 即时响应系统偏好变化（含运行中切换），将 `.vt-subscription-icon` 与 `.vt-subscription-title` 置为 `view-transition-name: none`，取消组几何动画，并将所有页面切换统一为 80ms 纯淡入淡出。

## 备选与取舍

- 使用 Motion `AnimatePresence` 包裹整个路由出口：需手动维持旧路由子树挂载、处理滚动容器与共享图标坐标计算，且容易在快速切页时与查询状态互相干扰，不采用。
- 直接对默认 `root` 快照执行转场：会将顶栏、侧栏和弹窗层一并截入快照，容易造成顶栏/侧栏轻微闪烁或遮挡交互，不采用；仅在转场期间隔离 `page-content` 与单一 `subscription-icon` 更干净，平时也不留多余层叠上下文。
- 使用 View Transition Types API（`startViewTransition({ update, types })`）：React Router 8 内置调用传回调函数而非对象配置，且 `:root[data-view-transition]` 属性在 Chromium 与 Safari/WKWebView 18+ 上兼容性一致、可直接配合纯 CSS 规则控制，因此采用根节点数据属性标记转场类型。
- 手写关键帧与退出计时器处理页内条件字段：设置条件字段退出及快速反向切换需要统一生命周期，保留 Motion 减少重复状态代码。

状态判断和转场标记只属于渲染层，不进入配置或后端。验证需同时覆盖 Chromium 与 WebKit、快速连续点击切换、后台刷新、键盘焦点、不支持 `startViewTransition` 的降级路径以及系统减少动态效果偏好（含运行中切换）。
