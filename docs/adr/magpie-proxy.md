# 插件状态和 CPA 接入

状态：已采纳

## 背景与决定

Magpie 80b2e78 的 store、market、registry、middleware、autoupdate、providers、host.js 与 middleware/run.go、account.go 是行为参考。按包保存开关、选项、顺序、首选与更新授权，卸载保留这些设置。受管数据和包快照原子提交，串行写入，按来源、包、提供商隔离凭据。社区目录只用于发现，npm 只从固定 HTTPS registry 获取并检查 SHA-512、归档路径、类型和大小。禁止安装脚本、外部依赖下载与 Git 安装。与参考宿主不同，默认不信任新版本。仅可信 Go 调用方可授权安装、输入凭据或启用自动更新，不开放 Wails 任意路径调用。

社区清单中的 middleware 也包括仅通知或路由策略的包。运行时要求至少一个改写钩子。双入口允许附属工厂正常返回但不提供 auth，入口抛错仍拒绝。声明 magpie.page.service 且无显式 server 导出或提供商声明的网关包，只载入改写模块。这样不会为页面启动本机服务。

CPA v8.1.31 复用 RequestAccessManager、Gin 中间件、PluginInterceptorHost、core auth manager、GlobalModelRegistry 和配置应用钩子。请求先经同一访问管理器验证，再在选路前改写，选定凭据后的拦截点处理每次尝试（credential 终止范围只跳过本次凭据，不触发冷却），响应层处理客户端协议的完整 JSON 或单个 SSE 帧。插件身份只注册到运行时，服务退出清理。翻译使用 SDK 公开接口。保留既有 models.dev hook 和来源投影。直接包装全部执行器可能遮蔽可选的凭据准备和会话接口。若启动时 YAML 已启用 CPA 自有原生插件，保留原拦截器，此时 Magpie 不接管相应的账号与提供商钩子。

## 取舍与验证

只用配置投影无法运行自定义 fetch，绕过 CPA 会丢失原有鉴权和协议翻译。避免 fork、依赖 internal 或另起转发端口。网关失败放行意味着不能把插件当强制访问控制。用真实 SDK 验证配置重载后仍可选路、移除不留模型、无插件不进 VM。
