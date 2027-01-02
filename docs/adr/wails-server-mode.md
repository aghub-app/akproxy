# 使用 Wails Server Mode 托管管理界面与远程登录

状态：已接受（2026-12-29）

## 背景与决定

继续使用锁定的 Wails v3.2.0、同一份 React 渲染器、生成绑定和进程内代理。用 `server` 构建标签分离启动和原生操作，默认桌面发版不变。构建信息声明运行模式。Server 不初始化窗口、托盘、更新器和 CLI 安装器，通用偏好仍写 app.json。Wails 接收 SIGINT/SIGTERM、关闭 HTTP 并调用服务关闭钩子，钩子取消登录和代理。有参数时分发 CLI。远程命令在同一管理端口复用宿主控制面与登录流程，见 [CLI 架构](cli-architecture.md)。

单独使用 `CGO_ENABLED=0 go build -mod=readonly -tags server .` 能关闭 CGO，但 Wails 3.2.0 的 Linux WebKit 探测仍经 purego 引用动态加载器。镜像和构建任务使用 `CGO_ENABLED=0` 与 `-tags server,gtk3` 同时排除此探测和 CGO 路径，无需安装 GTK。升级 Wails 后须用 `file` 检查 Linux ELF 并在精简镜像启动验证。构建复用仓库内的 TS 绑定，生成绑定时仍使用默认桌面标签，涵盖桌面和远程登录两种调用。

Scarf 在 Linux 的无 CGO 路径经 purego 使用 glibc 动态加载器。运行层选用 Debian slim，默认镜像不含引擎，plugins 目标按相同架构构建并加入共享库。两者都以非 root 账户运行，HOME 和 XDG_CONFIG_HOME 指向 /data。容器通过 AKPROXY_HOST 初始化代理监听，已有 YAML 优先，避免覆盖用户后来选择的监听范围。Compose 仅将两端口发布到宿主回环。健康检查只反映管理 HTTP 存活。

## 代理对外地址

管理页和代理独立部署，浏览器只能得知管理页的域名和端口。默认仅在监听全部接口时用管理页主机名替换回环占位，保留代理的协议和实际端口。独立域名、端口映射、TLS 终止或路径前缀由部署者通过 `AKPROXY_PUBLIC_URL` 声明，不根据管理页 Origin 或转发头推测。

Server 启动时校验一次，将对外根地址单独提供给首页和 OpenAPI 的服务器列表。文档相对当前路径加载 schema，反代负责剥离前缀。对外地址会出现在公开文档中，禁止放入凭据。该值不写入配置，不改变监听、鉴权、OAuth、出站代理或后端模型查询。部署者需自行保证外部路由可达。

## 信任边界

启动前按实际管理监听地址检查口令。AssetOptions.Middleware 在资源与 /wails/runtime 之前校验 Basic 密码，用户名任意。保留 Wails 对 Host、Origin 和 POST 的限制，AKPROXY_WEB_ORIGINS 只增加显式信任的来源。禁止将口令当作代理密钥。

v3.2.0 在资源链外单独注册 /health、/wails/custom.js、/wails/events 和 /wails/stream/ws。Basic 不覆盖事件 WebSocket，Origin 检查也无法认证非浏览器客户端。应用只广播无载荷的失效通知，错误详情、账号、验证码、链接和登录状态通过管理绑定读取。反代应在整站（含 WebSocket 升级）做访问控制和 TLS，保留 Host，禁止直接访问后端端口。应用没有注册流处理器。勿记录请求体和 Authorization。

## 远程登录

- 复用 Adapter、Registry、原站点选择、SDK Manager 和同账号写入检查。远程流程独立于桌面自动回调，不向浏览器发送令牌或 PKCE verifier。单登录槽绑定随机会话 ID，短请求查询进度和提交回调，避免把最长 15 分钟的等待压在默认 30 秒 HTTP 写超时上。终态清空敏感数据。回调仅接受本次的回环地址、端口、路径、唯一 code 和匹配的 state，只解析不访问。拒绝重放。取消与保存共享取消检查。
- 通过 SDK 的 BeginBrowserLogin 和 CompleteBrowserLogin 生成链接和换取凭据。Meta 和 Copilot 复用设备适配器，Kimi 复用 SDK 的设备授权与完成接口。v8.1.31 的 Codex 设备流仅向 stdout 输出验证码，Grok 的完整设备登录与账号命名同样封装在认证器中。两者以同一程序的短命隔离进程执行 SDK NoBrowser，私有管道传递提示与登录结果，主进程负责验证和保存。禁止重定向整个应用的 stdout 或复制上游 OAuth 协议。Codex 取码前失败或等待 20 秒仍未取得提示时改用回调，已展示设备码后的拒绝或取消不触发另一种授权。代价是升级 SDK 时须复核提示格式、取消、凭据字段及 Codex 回退。其余授权和所有代理请求在主进程内运行。
- 复用原提供商和账号 ID 校验，拒绝将新凭据写到不同的账号文件。v8.1.31 为 Kimi 使用时间戳文件名，缺少可核验的稳定身份时不能原地覆盖，保留旧文件并提示单独添加。不可仅凭站点相同或设备 ID 相同放行。
- 桌面剪贴板优先走原生接口。网页及原生失败使用浏览器剪贴板，受限环境尝试临时文本框复制。浏览器外链由点击直接打开，隔离 opener 和 referrer。

## 验证与回退

验证无 CGO 的 Linux 构建、两种模式的竞态测试、绑定重复生成、管理口令矩阵、匿名事件、设备码与回调的模拟成功和失败、浏览器及数据卷重建。服务端升级替换镜像，回退前备份数据卷。不会改变桌面包或迁移桌面数据。
