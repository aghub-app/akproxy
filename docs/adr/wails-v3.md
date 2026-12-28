# 迁移到固定版本 Wails v3

状态：已接受

## 背景与决定

Wails 官方应用内更新能力位于 v3，用户已接受框架迁移并要求优先独立提交。固定 Go 模块与 CLI 为 `v3.2.0`，前端 runtime 为 `3.2.0`。

使用 v3 application、service 生命周期及生成的 TypeScript 绑定，替换 v2 context runtime 和 `window.go`。保留 `internal/desktop` 的业务边界与数据路径。`App` 只显式导出渲染层需要的操作，以私有字段持有 `Runtime`，避免嵌入后自动暴露其他方法。变更接口后运行 `wails3 task bindings`，重复生成应无差异。前端事件改用 v3 runtime，取消订阅使用注册时返回的清理函数。

构建采用精简 Taskfile 与现有 DMG 打包脚本，macOS `.app` 保持 `com.wails.akproxy` 标识。最低系统版本按 v3 官方构建模板设为 macOS 12，编译与 plist 使用同一目标。本地开发打包仅使用 ad-hoc 签名；独立 Developer ID 材料与正式发布由后续更新功能处理。

## 取舍

保留 v2 无法直接采用 v3 官方更新服务。Go 模块、CLI 和前端 runtime 使用同一个稳定版本，避免生成的绑定与实际运行时不匹配。升级时重新生成绑定，并验证原有服务、窗口、托盘和构建。

## 验证

运行 `go test -mod=readonly ./...`、`pnpm --dir frontend run build` 和 `wails3 task package`。在 macOS 验证主窗口关闭后仍常驻托盘，主动退出时停止代理。
