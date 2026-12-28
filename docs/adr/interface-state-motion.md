# 界面状态动效的边界

- 状态：已采纳

## 背景

窗口以 React、Base UI、React Router 8 和 CSS 实现，Toast、弹窗、标签指示器和开关已有动效。页内条件渲染与语义状态切换已由 Motion for React 处理。在统一桌面页面结构后，为页面切换补齐克制的视觉连续性，同时必须保证顶栏稳定、不拖慢高频导航，并兼顾 macOS WKWebView 与 Chromium 表现。

## 决定

### 页内状态变化

页内低频语义状态变化（首页状态、新增账号卡片、更新浮窗阶段说明）由呈现层使用 Motion for React 的声明式组件和退出管理触发；共享进入缓动为 `cubic-bezier(0.23, 1, 0.32, 1)`，动画透明度与变换，时长不超过 200ms。设置的自定义监听地址和自定义出站代理改用紧凑版 Base UI Popover 浮层（复用统一浮层进退动效），减少动态效果时移除位移和缩放，缩短为 100ms 淡入。

### 桌面页面切换

桌面页面切换采用浏览器原生 Same-Document View Transitions（`document.startViewTransition`），通过 React Router 8 内置 `<Link viewTransition>`、`navigate(..., { viewTransition: true })`、`useViewTransitionState` 与 `react-router/dom` 的 `RouterProvider` 配合纯 CSS `::view-transition-*` 规则实现，不引入额外依赖：

- 页面转场期间通过 `:root[data-view-transition]` 将 `:root` 设为 `view-transition-name: none`，并将 `<main>` 设为 `view-transition-name: page-content`。顶栏不进入快照，静止且不闪烁。所有 `::view-transition-*` 伪元素设 `pointer-events: none` 不阻断交互。
- 顶层同级切换使用 140ms 纯透明度淡入淡出，沿用 `cubic-bezier(0.23, 1, 0.32, 1)`。订阅和 API 来源详情使用 `useCardMorph`，由所选记录的标识定位可见卡片，衔接卡面、图标和标题。转场结束或组件卸载时清理标记。
- 不支持 `document.startViewTransition` 时直接切换页面或打开弹窗。减少动态效果时页面切换使用 80ms 淡入淡出，详情弹窗跳过卡片变形。

## 备选与取舍

- 使用 Motion `AnimatePresence` 包裹整个路由出口：需手动维持旧路由子树挂载、处理滚动容器与共享图标坐标计算，且容易在快速切页时与查询状态互相干扰，不采用。
- 直接对默认 `root` 快照执行转场会将顶栏和弹窗层一并截入快照，容易造成顶栏轻微闪烁或遮挡交互，因此只在转场期间隔离主内容或当前卡片。
- 使用 View Transition Types API（`startViewTransition({ update, types })`）：React Router 8 内置调用传回调函数而非对象配置，且 `:root[data-view-transition]` 属性在 Chromium 与 Safari/WKWebView 18+ 上兼容性一致、可直接配合纯 CSS 规则控制，因此采用根节点数据属性标记转场类型。
- 设置的自定义监听地址和出站代理采用紧凑版 Popover 浮层，不推挤下方设置行，与「新建 API key」保持同一套浮层交互语言。

状态判断和转场标记只属于渲染层，不进入配置或后端。验证需同时覆盖 Chromium 与 WebKit、快速连续点击切换、后台刷新、键盘焦点、不支持 `startViewTransition` 的降级路径以及系统减少动态效果偏好（含运行中切换）。
