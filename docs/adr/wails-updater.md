# 迁移 Wails v3 并复用官方更新器

状态：已接受

## 背景

Wails v3 迁移已独立提交，见 `wails-v3.md`。现有 CI 仅将 DMG 上传为 Actions artifact；本变更接入官方更新器和三平台草稿 Release。用户指定优先采用官方默认更新流程。

## 决定

- 延续固定版本 Wails v3.2.0，保留 React/coss UI 和进程内代理 SDK。
- 使用官方 `app.Updater`、GitHub provider、无窗口模式及 helper 替换/重启机制，不自行实现下载器或二进制替换。
- GitHub Release 是更新来源；客户端自身不保存或请求用户额外配置 GitHub 凭据。当本机已安装并登录 GitHub CLI（`gh`）时，仅对 GitHub API 主机自动通过 `gh auth token --hostname github.com` 附加鉴权（短时缓存、不透传至重定向后的资产 CDN、收到 401 时失效缓存并匿名重试一次），以避开共享代理出口 IP 的匿名 60 次/小时配额。若 REST API 仍触发限流（HTTP 403/429），生产环境自动降级至 `github.com/aghub-app/akproxy` 的网页跳转（正式版 `/releases/latest`）或发布源（RC `/releases.atom`）并拉取对应版本的 `SHA256SUMS`，沿用同样的 SemVer 规则与 SHA-256 校验；降级亦不可用时返回结构化 `GITHUB_RATE_LIMIT` 错误（含恢复时间与前往服务设置动作）。桌面和 CLI 保留标签去掉 v 后的完整版本。macOS 短版本使用三段数字，构建号使用纯数字版本或 CI 构建序号，避免把 RC 后缀传给公证工具。
- 两个 GitHub provider 共用资产与校验规则，按线程安全的通道选择。正式版走 latest。RC 走包含预发布的列表。Wails 3.2.0 只请求前 10 条且取首个非草稿项。RC 列表传输将每页改为 100 条，按 GitHub 的 `Link` 中的 `rel="next"` 在原地址递增页码，沿用一次检查的 30 秒总时限。跨页过滤草稿、标签与发布类型不符的记录和非 RC 预发布，按 SemVer 保留最高版本。后续页失败则整次检查失败，避免用不完整的列表选版。保留 Wails 的当前版本比较、资产匹配、下载与校验，避免单纯过滤首项漏掉被 alpha 遮住的正式版或 RC。
- Windows 桌面端检查已安装 CLI 版本和调用 GitHub CLI 查询授权时以 `CREATE_NO_WINDOW` 启动子进程，保留标准输出管道和原超时。该行为仅限后台探测，不用于交互式 Agent。
- 两个通道的版本查询、校验文件和更新包下载均经过桌面应用的出站客户端。RC 仅在客户端副本上包装原有传输以筛选列表响应，保留每次请求的代理选择、超时和重定向策略。
- 更新资产按平台/架构精确匹配。要求 SHA256SUMS 中有匹配项，不接受缺失校验元数据的资产。SHA-256 证明下载完整性，信任边界仍是 HTTPS 和仓库发布权限；它不等同于独立发布签名。
- macOS 更新 ZIP 包含 arm64/amd64 通用的完整签名、公证并 stapled 的 `.app`；DMG 用于首次安装。Windows ZIP、Linux tar.gz 更新包只含一个 amd64 桌面可执行文件，满足 Wails 单个顶层条目的限制。首装另发 Windows Setup、Linux deb 和 Linux 完整包。deb 不初始化应用内更新器，见[桌面安装决策](desktop-installers.md)。旧版更新器仍按原文件名取包，应用内升级只更新桌面程序及其内嵌的插件引擎，见 [单库嵌入](magpie-runtime.md)。
- akproxy 使用新建的专用 Developer ID Application 证书、私钥和导出密码，以及仓库独立的公证凭据和 Secrets。不同应用不复用这些材料；Developer ID 本身仍为 Apple 团队级身份，并非单一 App 的权限边界。
- 用户确认重启时，在配置目录单独原子写入 `.update-restart.json`，记录本次可执行文件路径、目标版本和五分钟有效期。macOS helper 经 `open -n` 重启，不能依赖继承环境变量。仅同一路径的目标版本消费标记后跳过一次代理自启。写入失败保留就绪包并允许重试，helper 启动失败清除标记，回滚及过期不阻止正常启动。
- 由主窗口右下角浮窗呈现操作与进度，后台自动下载只在就绪或下载失败后提示。调度与通道切换的约束见 `update-prefs.md`。
- 开发构建不自动更新自身。生产构建才启用启动及每日检查。
- 常规本地构建版本为 `dev`，只有注入正式或 RC 版本号的包启用更新。测试可在构建时注入本地 GitHub API 模拟地址；发布流程固定使用 GitHub 默认地址，没有运行时切换源入口。

## 备选与后果

保留 v2 并另接更新库需要独立维护平台安装和窗口；自定义窗口需要更多状态同步。复用 Wails 官方三平台安装链路，固定 CLI、Go 模块和前端 runtime 的版本以保持兼容。

## 边界与验证

helper 只替换应用安装文件。一次性重启标记单独存放，不改用户配置文件或账号。用户决定何时重启；正常退出路径停止代理。macOS 必须在可写安装位置运行，不能直接从只读 DMG 更新。Windows/Linux 的原生运行验收不在这台 Mac 上进行。

后台检查失败只在关于页记录；主动检查、下载、校验、暂存与重启失败在浮窗重试。不维护官方窗口模板，也不分叉更新器。

验证版本选择、资产匹配、缺失/错误校验和下载后等待重启；构建前端与桌面包，并在 macOS 验证真实窗口和安装重启。公证凭据未配置时发布任务应失败，不能静默生成未签名正式包。

参考：https://v3.wails.io/tutorials/04-self-update-a-wails-app/
