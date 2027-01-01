# CLI 通过统一控制面访问运行中的宿主

状态：已接受

## 背景与选择

桌面与 Server 已持有配置、订阅、登录槽和运行中的代理。命令自己读写文件会绕过内存状态和已有校验，要求用户理解两套可用性规则。两个宿主在初始化前按根目录持有 OS 独占锁 `.akproxy.lock`，退出时先关闭控制面与运行时再释放锁。锁限定同机文件系统，不支持跨机共享数据卷。Server 先分发内部设备登录工作进程，再分发有参数的 CLI，只有无参数时启动宿主。

- 一套 `control.Handler` 和 `control.Client` 传输 JSON，复用 Runtime 的配置投影、账号、配额和登录操作。接口仅显式注册支持的操作，不暴露任意 Wails 方法。失败传递 AppError，清除底层敏感诊断。Go 嵌入与前端共用的双语词典，Wails 枚举继续穷尽检查。
- 本机用 HTTP over IPC，无控制面 TCP 端口、发现令牌或环境代理。Unix 用 `<root>/control.sock`（0600），路径超过 100 字节改用临时目录下的 `akproxy-<hash>.sock`。Windows 用 go-winio 的 `\\.\pipe\akproxy-<appName>-<hash>` 和 `D:P(A;;GA;;;OW)`。hash 为根目录 SHA-256 的前 12 位十六进制。发现文件以属主权限原子替换，退出仅清理本实例记录。CLI 发现失败不修复文件、不重试写操作。
- Server 在 SPA 之前独立处理 `/api/v1/*`，校验 Basic 密码并拒绝浏览器跨站请求。页面免登录开关不能开放控制 API。远端非回环默认强制 HTTPS，客户端不跟随重定向。管理口令与数据面密钥分离。远程启动优先使用公开代理地址，缺省时与 Server 接入页一致，仅在通配监听时用管理主机名替换回环占位，保留代理协议和端口。远程接入地址同样检查 HTTPS。本机使用实际绑定地址，通配监听改为回环。模型由宿主向代理请求，客户端不读取代理配置。
- 短请求启动、查询、提交、取消 Server 现有登录会话，校验和保存仍在宿主。桌面沿用原生登录能力。终端仅保存自己的模型选择，负责本机工具发现和启动。输出结构直接采用领域结果，不维护第二套数据模型。
- 配置更新先校验，按原有文件边界提交。跨文件和保存后监听失败无法保证整体回滚，报错后应重新查询状态。CLI 需要与宿主同时可用，旧版不支持协议时须更新宿主。现有数据无需迁移。

## 容器外连接与宿主权限

Compose 默认只在 `127.0.0.1` 发布管理端口 8080。Server 与外部 CLI 从各自的安全环境读取同一个 `AKPROXY_WEB_TOKEN`，用 `akproxy --server http://127.0.0.1:8080 status` 检查连接。也可用 `AKPROXY_SERVER` 设置地址，或通过 `--token-stdin` 提供口令。跨机使用 HTTPS 或 SSH 回环转发，不挂载共享配置到客户端。Docker 内 `docker compose exec akproxy akproxy status` 走属主 IPC。

`GET /api/v1/plugins` 在本机 IPC 和带管理口令的 Server HTTP 上均可查询。直接返回安装顺序的 JSON 数组，元素仅含 `package`、`version`（字符串）与 `enabled`、`loaded`（布尔值）。无安装返回 `[]`。代理已停止仍可查询，`loaded` 表示宿主已加载插件，和代理监听状态无关。插件服务尚未初始化时只读保存的状态，`loaded` 为 `false`。状态不可读或插件服务初始化失败返回 `503 PLUGIN_ERROR`。不刷新目录、不启动引擎、不返回选项或凭据。

已安装插件的状态变更只接受来自宿主本机 IPC 监听器的 POST。`/api/v1/plugins/enable` 需要 `package` 和布尔值 `enabled`，`/api/v1/plugins/configure` 需要 `package`、JSON 对象字符串 `options`（空字符串清除）和布尔值 `auto`。成功返回 `true`。参数错误返回 `CLI_USAGE`，插件服务错误返回 `PLUGIN_ERROR`。远程 HTTP 通过鉴权后仍返回 `404 NOT_FOUND`。不开放远程插件管理、安装、本地路径或凭据。插件状态由宿主已有的插件服务提交并发布快照。

## 验证

验证双实例争用、真实 IPC 权限与清理、无宿主零写入、远程鉴权和登录状态、CRUD 不变量、四种工具的参数与秘密隔离、双语错误、前端绑定、竞态及跨平台构建。容器仍由 wget 请求管理端健康检查。
