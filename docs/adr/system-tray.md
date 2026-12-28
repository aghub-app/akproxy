# ADR: 系统状态栏图标与附着悬浮面板

## 背景

`akproxy` 作为本地 AI 代理常驻后台，主窗口为固定 `1120×760` 的管理界面。用户希望通过系统状态栏快速启停代理并查看各订阅账号的实时用量，同时关闭主窗口时保持代理运行。

## 决策

1. **采用 Wails v3 `SystemTray` + 附着无边框 WebView 窗口（`AttachWindow`）**：
   - 在 `main.go` 创建第二个隐藏的无边框、不可缩放窗口（`name: "tray"`，`URL: "/#/tray"`，`Width: 328`，`HideOnFocusLost: true`，`HideOnEscape: true`，`BackgroundTypeTransparent` + `MacBackdropTransparent` 透明底窗配 macOS `16pt` 圆角与 `CanJoinAllSpaces | FullScreenAuxiliary`），前端 `/#/tray` 根元素透明、由 `.tray-shell` 的 `16px` 圆角面板完整定义轮廓与阴影，避免不透明直角底窗露边。通过 `systray.AttachWindow(trayWindow)` 挂载到系统状态栏。
   - 面板与主窗口共用同一套前端构建与 coss UI 样式、品牌图标、国际化、直播打码及 `RefreshButton` 组件；`UpdateDialog` 移入主窗口布局 `AppLayout`，避免在 328px 托盘窗口中弹出更新对话框。
   - 面板内容变化时通过 `ResizeTrayWindow(height)` 按实际内容高度在 `[160, 520]` 范围内动态贴合并重新贴齐状态栏下方，避免空洞留白。
2. **原生单色模板图标与运行态区分**：
   - 基于仓库矢量图标 [akproxy.icon](file:///Users/akrc/Developer/akproxy/build/akproxy.icon/Assets/generated_01a0ca0d-1774-75ee-b4cf-be3628266335.svg.svg) 生成 `44×44`（`@2x`，留出光学边距匹配 22pt 菜单栏高度）的单色模板 PNG，使用 `SetTemplateIcon` 自动适配浅色与深色菜单栏。
   - 运行时以不透明黑色像素渲染（由 macOS 模板着色），停止时以约 42% alpha 模板图标呈现轻微降淡态；监听代理运行态变化自动切换图标。
   - macOS Dock 使用独立的彩色图标。`dock_icon.go` 用 `golang.org/x/image/draw` 的 `BiLinear.Scale` 将原图缩放到 1024×1024 透明画布内，四边各留 100 像素，处理失败时沿用原图。缩小时采用库的采样权重，边距和画布尺寸保持不变，图案内部像素与旧插值器有差异。
3. **关闭主窗口隐藏到状态栏**：
   - `MacOptions.ApplicationShouldTerminateAfterLastWindowClosed` 改为 `false`。
   - 通过 `mainWindow.RegisterHook(events.Common.WindowClosing, ...)` 在非主动退出时隐藏主窗口并取消关闭；主动退出（托盘「退出」或 `⌘Q`）跳过拦截直接退出并触发 `ServiceShutdown` 停止代理。
   - 监听 `events.Mac.ApplicationShouldHandleReopen`，确保点击 Dock 图标时隐藏 `tray` 窗口并仅拉起 `main` 窗口（覆盖 Wails 默认把所有隐藏窗口一并显示的逻辑）。
   - `SetPresentation` 同步更新 `main` 与 `tray` 两个窗口的背景色，并通过 `presentation:changed` 事件让托盘窗口即时同步语言、明暗与偏好改动。

## 备选方案

- **纯原生 `NSMenu` 下拉菜单**：零额外 WebView 内存占用，但无法绘制进度条、品牌图标或原地刷新交互，视觉体验与主应用割裂，故不采用。
- **点击主窗口红叉仍直接退出应用**：违背常驻状态栏代理工具的直觉，容易误关正在服务的本地代理端口，故改为隐藏到后台。

## 权衡与边界

- 常驻一个轻量隐藏 WebView 会增加少量内存占用（约数十 MB），但换取了与主应用完全一致的视觉质感、零延迟弹出和真实额度进度条。
- 托盘窗口只在可见时或用户主动点刷新时拉取用量，避免双窗口同时在后台重复高频轮询厂商接口。
