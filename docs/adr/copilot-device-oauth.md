# 在桌面端适配 GitHub Copilot 设备码授权

状态：已接受（2026-12-19）

## 背景

`CLIProxyAPI/v8 v8.1.31` 已内置 GitHub Copilot 账号文件、模型目录发现、代理执行器，以及公开的设备码辅助函数 `sdk/auth/copilot.StartDeviceFlow` 和 `sdk/auth.CompleteCopilotDeviceLogin`。但 SDK 默认的 `CopilotAuthenticator.Login` 会将验证码打印到 stdout 并尝试自动打开浏览器，不符合桌面端先在弹窗展示设备码、由用户主动打开浏览器的交互契约。

## 决定

- 在 `internal/desktop/copilot_auth.go` 中实现 `copilotAuthenticator`，直接复用上游公开函数 `sdk/auth/copilot.StartDeviceFlow` 启动设备码流程、校验返回字段及 `github.com` 验证链接域名，并通过 Wails 事件 `login:copilot-code` 仅向前端推送 `UserCode` 与 `VerificationURI`，再调用 `sdk/auth.CompleteCopilotDeviceLogin` 完成轮询、用户信息读取与 Copilot 令牌交换。
- 不读取 SDK `internal/` 包，不拦截进程 stdout，不自动打开浏览器，不运行 CLI 子进程。
- 在 `internal/desktop/runtime_login.go` 中为 `copilot` 与 `meta` 共享 15 分钟登录超时与 `cancelCheckStore`（保存前检查上下文是否已取消），确保取消、超时、拒绝或交换失败均不落盘；重新授权继续经过 `sameAccountStore` 同账号校验（按 `copilot-<accountID>.json` 与 provider 匹配）。
- 在 `internal/desktop/runtime_accounts.go` 中将 `copilot` 映射到 `/copilot` 页，并扩展 `accountLabel` 在无 `email` 时回退读取 `metadata["username"]`，使落盘后重新加载的 Copilot 账号仍显示 GitHub 用户名。
- 前端在 `frontend/src/features/accounts.tsx` 中将原 Meta 设备码弹窗泛化为按 provider 配置的共享设备码弹窗（自动复制、手动复制、打开浏览器链接、关闭即取消），同时服务 Meta 与 GitHub Copilot。
- 上游 `sdk/auth/copilot` 在 v8.1.31 中未暴露稳定的套餐或额度查询 API（`AutoMetadata.accountPlan` 为未导出字段，亦无额度窗口定义），因此不在 `internal/desktop/limits.go` 接入私有抓取逻辑，保持 `supportsSessionLimit("copilot") == false`；待上游提供公开稳定接口后再行接入。

## 备选与后果

- 直接注册上游 `auth.CopilotAuthenticator` 无法把设备码推送到桌面弹窗，也会在未展示验证码前自动拉起浏览器；不采用。
- 在应用内重写 GitHub 设备码和 Copilot 令牌交换协议会复制上游已公开的 `StartDeviceFlow` 与 `CompleteCopilotDeviceLogin`，增加漂移风险；复用公开 SDK 函数可将维护面降到最低。
- 自行调用未公开的 `/copilot_internal/user` 端点读取套餐或额度会引入未受 SDK 契约保护的脆弱依赖；先在文档中明确限制，等上游 SDK 暴露稳定能力后再接入。

## 验证

- 通过自定义 `http.RoundTripper` 拦截上游 `StartDeviceFlow` 与 `CompleteCopilotDeviceLogin` 发出的请求，在本地 `httptest.Server` 上验证设备码事件推送、授权成功落盘与用户名展示、取消/超时/拒绝/交换失败不落盘，以及重新授权防串号与同账号更新。
- 运行 `go build ./...`、`go vet ./...`、`go test -count=1 ./...` 与 `pnpm --dir frontend run build` 确认无回归。
