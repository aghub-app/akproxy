# ADR: 命令行整体架构、控制面与安全边界

状态：已接受（Final v3，分阶段落地：P0a、P0b、P1a 已交付，P1b 在当前 PR 实施，P2 / P3 依次演进）

## 背景

既有 `akproxy` 命令行（`internal/cli`）仅提供四个 Coding Agent 透传启动器、`model` 交互选择与 `usage` 查询，在向完整单人本地/无头/远程运维 CLI 演进时暴露出若干结构性缺口：

1. **输出流与错误模型不严谨**：`Execute` 将 stderr 绑到 `stdout`，`cmd/akproxy/main.go` 入口无条件调用 `desktop.Resolve()`，CLI 内部仍残留硬编码中文 `errors.New` 且缺少统一退出码与结构化 `--json` 错误信封。
2. **读路径隐式写盘与跨进程并发竞态**：`source_store.go` 在读取遗留 v1 `sources.json` 时会触发 `saveSourcesLocked()` 隐式落盘；直接操作磁盘文件的离线 CLI 与运行中的桌面/Server 宿主（`Ensure()`、`SaveService`、`commitSourcesLocked` 及内存中的 `plugins.Service.disk`）存在写入竞态。
3. **控制面与插件安全边界缺位**：Docker/Server 模式缺少容器内直接执行 CLI 与受控远程 API 的清晰协议；Windows 上覆盖正被运行中子进程占用的 `akproxy.exe` 缺乏可回滚替换机制；插件系统引入原生动态库（`libakplugins.*`）与权限审批后，必须明确本机 IPC、远程拦截与非交互审批边界。

本 ADR 完整记录 Final v3 收敛后的十二项核心架构决策（Q1–Q12）及配套工程方案。

## 决定

### 1. 命令解析框架与 `pflag` 派生透传预拆分器

- 保留既有 **Cobra `v1.10.2`** 作为命令树、参数校验、纠错建议（`SuggestionsMinimumDistance: 2`）与 shell 补全底座，同时引入独立的 **`pflag.FlagSet` 派生预拆分器** 处理 `DisableFlagParsing: true` 的透传启动器（`claude`、`codex`、`opencode`、`pi`）：
  - 预拆分器直接读取 `root.PersistentFlags()` 获取标志名、短标志与参数元数（单一事实来源，不手写重复清单）。
  - 从 `args[0]` 起扫描前置根标志，遇到 `--` 即停止（确保 `akproxy --config-dir claude status` 把 `claude` 视为 `--config-dir` 的值而非启动器）。
  - 当首个命令词为启动器时，拒绝未知前置标志以及 `--json` 等不兼容根标志（退出码 `2`、`outcome: "unchanged"`），解析前置根标志后将启动器动词之后的全部参数原样透传给子进程；保留 `akproxy claude --help` 透传给 `claude`，同时支持 `akproxy -h claude` 与 `akproxy help claude` 展示 `akproxy` 自身帮助。
  - 启动子进程前清理环境变量中的管理口令与控制面敏感令牌（如 `AKPROXY_WEB_TOKEN`）。
- 为所有命令统一设置自定义 `SetFlagErrorFunc`（映射至 `CLI_USAGE_ERROR`、退出码 `2`、`outcome: "unchanged"`）和 `notFlag` 位置参数守卫（允许 `"-"` 与负数）。
- 将路径解析移出 `cmd/akproxy/main.go` 改为按需延迟解析（`--config-dir` > `AKPROXY_CONFIG_DIR` > `desktop.Resolve()`），确保 `-h`/`--help`、`-v`/`--version`、`version`、`completion` 以及显式指定目标（`--url`/`--port`/`--admin`）的 `healthcheck` 走快路径，在缺少 `HOME`/`XDG_CONFIG_HOME` 的精简环境中也可无副作用执行。

### 2. 标志命名、开发隔离与向后兼容约束（Q5、Q7）

- **`-v` 独占版本与 `--verbose` 长参数**：根命令 `-v` / `--version` 严格维持裸 `{{.Version}}\n` 输出（满足 `internal/desktop/cli_install.go` 启动校验契约）；`--verbose` 仅保留长参数；所有子命令禁止注册 `--version`（后续插件版本统一用 `--plugin-version`）。
- **全局 `--client-key` 消除命名冲突**：客户端密钥选择参数命名为 `--client-key <ref>`（环境变量 `AKPROXY_CLIENT_KEY`），与凭据导入参数（`--api-key-stdin`、`--api-key-env`、`--value-stdin`、`--value-env`）彻底隔离。
- **构建期实例与端口隔离**：通过 `desktop.AppName()`（`akproxy` / `akproxy-dev`）与 `desktop.DefaultPort()`（`8317` / `18317`）统一驱动 Cobra 根命令名、帮助与错误提示、安装路径（`~/.local/bin/<AppName>`）、容器配置根（`/data/<AppName>`）和默认端口，消除多处硬编码 `8317` 与 `"akproxy"`。
- **Q5（`model` 语法）**：采用显式子命令 `model get [--effective] [--agent <name>]`、`model set <id> [--force]`、`model clear` 与顶层 `models`，保持无参数 `model` 在 TTY 下启动 `gum filter`、非 TTY 返回 `CLI_NON_INTERACTIVE`（退出码 `2`），拒绝 `model <id>` 位置简写以延续既有未知位置参数报错契约。
- **Q7（透明客户端密钥与稳定引用，P1b 已落地）**：放弃隐藏 CLI 专用客户端密钥。启动器与 `model`/`models`/`connect`/`env` 透明使用用户管理的客户端密钥（默认首把，支持 `--client-key` 按 1 起始序号、`sha256` 前缀或唯一标签解析）。`key rm` / `key rotate` / `key label` 等破坏性或变更命令强制使用稳定标识（至少 6 位十六进制 `sha256` 前缀或唯一标签，禁用会随删改漂移的序号），并推荐 `key add` → 迁移客户端 → `key rm` 两步零停机轮换。

### 3. CLI 本地错误码、双语渲染、终端净化与诚实 `outcome`

- **错误码归属与双语渲染**：复用 `desktop.AppError` 结构体，将壳层/传输专属错误码（`CLI_USAGE_ERROR`、`CLI_NON_INTERACTIVE`、`CLI_CONFIRM_REQUIRED`、`CLI_AGENT_NOT_FOUND`、`CLI_NO_MODELS`、`CLI_REMOTE_UNSUPPORTED`、`REMOTE_API_DISABLED`、`CONFIG_NOT_INITIALIZED`、`CLI_MIGRATION_REQUIRED`、`CLI_DAEMON_CONFLICT`、`CLI_STALE_DAEMON`）定义在 `internal/cli`，避免把 CLI 壳层概念注入 `internal/desktop` 或引起前端 Wails 穷尽 TypeScript 枚举震荡。
- CLI 渲染器按解析语言（`--lang` > `AKPROXY_LANG` > `app.json` > OS locale > `zh-CN`）严格从 `(Code, Params, Fix, Lang)` 查表生成 `message` 与 `hint`，绝不在 `--lang en` 下透出 `desktop.AppError.Message` 的中文回退字符串。同步将 PR `#53` 的 Go AST 守卫扩展至 `internal/cli/`，禁止原始中文 `errors.New`/`fmt.Errorf`。
- **流分离与诚实 `outcome`**：修正 `root.SetErr(stderr)` 与 `cmd/akproxy/main.go` 退出码映射（`0` / `1` / `2` / `130` / 子进程退出码）。由于跨文件修改（如 `config.yaml` + `client_keys.json` 或保存配置后触发监听重启）不存在跨文件原子事务，失败 JSON 信封写往 `stderr` 并以五态 `outcome`（`"unchanged" | "persisted" | "applied" | "partial" | "unknown"`）替代失真的布尔 `changed: false`；仅 `outcome == "unchanged"` 时人类模式追加 `: nothing was changed` / `未做任何更改`。
- **终端转义净化与解耦 JSON DTO**：新增零依赖 `internal/termsafe`（`Text` / `Line`）剥离 C0/C1 控制字符及 ANSI/CSI/OSC/DCS/APC/PM/SOS 序列，防止 OSC 52 剪贴板注入与终端伪造。除 `usage --json` 严格保留既有顶层 `[]SubscriptionUsageEntry` 数组外，其余 CLI `--json` 成功响应使用独立于 Wails 绑定的 CLI DTO，避免前后端与 CLI 契约相互锁死。

### 4. 纯只读 `source_store` 解码与 Day-1 引导协议（Q9）

- **纯只读 `source_store` 解码**：将 `internal/desktop/source_store.go` 中遗留 v1 `sources.json` 的内存解码与 `saveSourcesLocked()` 写迁移解耦。所有只读路径（`usage`、`sources`、`accounts`、`doctor`）仅在内存中构造 v2 视图，实现可验证的零磁盘写入；仅明确写路径执行持久化升级。
- **Q9（Day-1 引导与边界）**：严格区分「无宿主依赖（仍可能联网，如 `usage`、`doctor`）」与「纯网络离线（零落盘零联网，如 `doctor --offline`、`model get`、`version`、`completion`）」。只读命令绝不创建缺失目录或文件。初始化状态以**有效配置状态**而非目录是否存在判定（避免 Docker 空挂载目录误判）：默认根目录（`desktop.Resolve()`）在参数校验通过后允许自动初始化；自定义 `--config-dir` / `AKPROXY_CONFIG_DIR` 缺失或为空时以 `CONFIG_NOT_INITIALIZED`（退出码 `2`、`outcome: "unchanged"`）拒绝，须显式执行 `init` 或 `serve --init`；损坏配置一律报错拒绝静默覆盖。

### 5. 三层 `Backend`、宿主生命周期独占锁与旧配置迁移（Q1、Q2、Q4、Q11）

- **统一 `Backend` 与 `Capabilities` 接口（P0b 起落地，P1a 接入 `localIPCBackend`，P1b 补齐离线锁定 CRUD 与 Tier 1 写路由）**：所有命令面向统一 `Backend` 接口与 `Capabilities` 能力描述编程，P0b 提供本机只读与实时探测实现，P1a 接入 Tier 1 本机回环 IPC（`localIPCBackend`），P1b 补齐 Tier 2 离线锁定写入与核心 CRUD，P2 将平滑补齐 Tier 3 远程 Server HTTP，收口三层传输模式并消除散落在命令里的条件分支。
- **Q1（宿主生命周期独占锁 `.akproxy.lock`，P1a 已落地，P1b 复用）**：Desktop GUI、`akproxy-server` 与 `akproxy serve` 在任何目录创建、初始化或配置写入之前即获取 OS 级独占锁 `<root>/.akproxy.lock`（Unix `flock` / Windows `LockFileEx`；取锁前允许零写入只读预检，并在持锁后复核状态），并持续持有至优雅退出释放全部资源；P1b Tier 2 离线写命令获取同一把锁（`WithOfflineWriteLock`）。若取锁失败且 `runtime.json` 不可达，直接返回 `CLI_DAEMON_CONFLICT`（`outcome: "unchanged"`），绝不降级直写，彻底消除 TOCTOU 竞态。跨机共享网络文件系统（NFS/SMB）明确不受支持。
- **Q11（遗留无锁配置显式迁移协议，P1a 落地协议与 `init --migrate-lock`，P1b 落地写入拦截门禁）**：P1a+ 宿主在持锁期间写入 `<root>/profile.json`（`{"ownershipProtocol": 1}`），用户也可在确认关闭旧版宿主后运行 `akproxy init --migrate-lock` 完成一次性迁移；`init` 按有效配置状态而非空目录存在与否判定初始化（适配 Docker 空挂载卷）。P1b 离线 CLI 写入通过 `WithOfflineWriteLock` 强制校验协议版本：自定义 `--config-dir` 未初始化返 `CONFIG_NOT_INITIALIZED`（退出码 `2`），默认目录在参数校验通过后自动初始化，已初始化但缺少 `ownershipProtocol >= 1` 的旧配置以 `CLI_MIGRATION_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）拒绝写入。`/healthz` 探针仅作正向冲突提示，绝不用其失败反推「无旧宿主运行」；不提供 `--force-offline` 绕过参数。
- **Q2（无宿主时 `start` 快速失败，P1a 已落地）**：无运行中宿主时 `start` 立即返回 `SERVICE_NOT_RUNNING` 并提示打开桌面应用或执行 `<AppName> serve`，不隐式拉起桌面或派生后台守护进程。
- **Q4（专用版本化控制面协议，P1a/P1b 落地 Tier 1）**：Tier 1（`/_akproxy/v1/*`，P1a 落地 `status` 及 `service/{start,stop,restart,port-fix}`，P1b 扩展 `settings`、`keys`、`sources`、`accounts` 全量端点）与 Tier 3（`/api/v1/*`，P2 规划）共享 `internal/control` 版本化 JSON 接口，由真实 Wails Server Mode 集成测试覆盖，绝不耦合 Wails v3 未公开的 `/wails/runtime` 内部 RPC。
- **多键核心设置与核心 CRUD 收口（P1b 已落地）**：精简 9 项核心点分键（`service.listen`、`service.port`、`service.proxy-url`、`service.routing-strategy`、`service.debug`、`app.language`、`app.livestream`、`app.usage-percent-mode`、`app.usage-reset-mode`）收口至共享 `internal/desktop/settings_schema.go`，支持 `setting set k1=v1 k2=v2` 联合校验、每文件至多一写、至多一次监听重启与诚实 `outcome`（`unchanged`/`persisted`/`partial`/`applied`）；核心 CRUD（`key`/`keys`、`source`/`sources` 仅 `APISources("custom")`、`login` 与 `account`/`accounts` 含 `sameAccountStore` 重授权与旧时间戳 Kimi 拒绝）均复用 `internal/desktop` 领域层与同一独占锁边界，无需额外增加 `sources.json` 文件系统 watcher。

### 6. 最小不可变 `runtime.json` 与加固本机回环控制面（Q1，P1a/P1b 已落地）

- 运行中宿主启动时在 `<root>/runtime.json` 原子创建发现文件，**在创建瞬间即施加仅属主可读写权限**（Unix `0600`；Windows 通过 `CreateFile` 属主 `SECURITY_ATTRIBUTES` DACL 创建，绝不递归改写用户传入的 `--config-dir` ACL）。
- 文件仅记录启动期不可变元数据：`{version, protocolVersion, appName, mode, pid, host, startedAt, controlAddr, controlToken}`（`host` 用于隔离共享卷场景下的容器 PID 1 冲突；退出时通过 `mine()` 守卫仅在 `{pid, startedAt, host}` 匹配自身时删除）。所有可变状态（`proxyRunning`、`proxyAddr`、`proxyTls`、`savedAddress`、`publicUrl`、`listenMode`、`proxyMode`、`routingStrategy`、`counts`、`capabilities`，以及 P2 将接入的 `pluginEngine`、`cpaPluginsConflict`）实时查询 `GET /_akproxy/v1/status`，避免陈旧快照。
- 控制面监听 `127.0.0.1:0`（临时端口零冲突），强制常时比较 256-bit 每启动随机 Bearer token（`401`），拒绝带 `Origin`/`Referer`/`Sec-Fetch-*` 头（`403`）或非回环 `Host` 的请求，并返回 `Cache-Control: no-store`；CLI 客户端强制独立传输 `Proxy: nil` 与禁止重定向，防止环境变量代理截获回环流量或泄露 `controlToken`；响应携带 `X-Akproxy-Control-Version: 1` / `X-Akproxy-Version` 识别 `CLI_STALE_DAEMON`。P1b 新增的 `/_akproxy/v1/{settings,keys,sources,accounts}*` 端点复用完全相同的认证与来源拦截中间件，`GET` 响应默认不返回明文密钥（仅 `/keys?reveal=1` 例外），错误响应统一携带诚实 `outcome`。
- 代理地址解析优先级：`--server`/`--proxy-url`（P2）或 `--port` > 对应环境变量 > 经活体校验的 `runtime.json` + `status`（`0.0.0.0`/`::`/空主机改写为 `127.0.0.1`） > `config.yaml` 监听配置（默认端口 `desktop.DefaultPort()`）。当 `healthcheck --wait` 未显式指定 `--url`/`--port`/`--admin` 时，每轮重试均在剩余预算内重新求值该解析链以接住冷启动宿主；控制面 `StatusPayload.SavedAddress` 始终取 `config.yaml` 持久化监听地址，而 `ProxyAddr`/`Port` 反映实时绑定或 `AKPROXY_PORT` 生效端口。

### 7. Server 二进制 CLI 分发、无头 `serve`、`log` 与 `ParsePublicURL` 共享（Q8，P1a 已落地）

- **`main_server.go` CLI 分发**：保留 `len(os.Args) == 3 && os.Args[1] == "--device-login"` 最高优先级（维持 Codex/Grok 隔离设备登录工作进程）；当 `len(os.Args) > 1` 时直接调用 `cli.Execute(os.Stdout, os.Stderr, os.Args[1:])` 并按结构化退出码退出；零参数启动维持原有 Wails Server 模式（在 CLI 分发之后才获取 `.akproxy.lock`、写入 `profile.json` 与启动 Tier 1 控制面）。由此 Docker 镜像仅打包单份二进制即可原生支持 `docker exec akproxy akproxy ...`。
- **无头 `serve` 与健康端点分界**：`akproxy serve` 仅运行前台代理与 Tier 1 本机控制面，不内嵌前端 Web 资源（不提供 `--web`）；收到 `SIGTERM` 时立即将自有 `/healthz` 切为 `503`（`{"status":"draining"}`）并按确定性 `--drain` / `AKPROXY_DRAIN`（默认 `7s`，不含环境推断魔法）排空在途请求。Wails Server Mode 的 `:8080/health` 由 Wails v3.2.0 接管于 `AssetOptions.Middleware` 之外，不伪造 503 预切。
- **共享 `ParsePublicURL`**：将 `parsePublicURL` 移出 `//go:build server` 成为非构建标签隔离的 `desktop.ParsePublicURL`，使 Server 模式与无头 `serve --public-url` 共享同一校验规则（仅 HTTP(S)、剥离末尾 `/v1`、禁凭据/查询/片段、错误不回显原始输入）。
- **运维日志读取 `log` / `logs`**：由 `internal/desktop` 提供统一日志文件路径与安全尾部读取（缺失文件安全处理，每行经 `termsafe` 净化），CLI 以纯本机离线只读方式提供 `log [--path] [-n <lines>]`（薄复数快捷命令 `logs`；`-f` 实时跟踪延后至 P3）。

### 8. Tier 3 远程控制面安全边界与插件审批隔离（Q3、Q6、Q10、Q12）

- **Q10（无口令禁用 Tier 3 + 默认 HTTPS）**：Server 模式 `/api/v1/*` 挂载于独立控制边界并拦截浏览器跨域头；只要 `AKPROXY_WEB_TOKEN == ""`（即使监听回环或设置了 `AKPROXY_WEB_NO_AUTH=1`），始终返回确定性 `403` JSON（`REMOTE_API_DISABLED`），绝不落入 Wails SPA HTML，也不提供 `AKPROXY_API_NO_AUTH=1`。CLI 访问非回环 `--server` 默认强制 HTTPS，仅显式传 `--allow-insecure-http` 时允许明文 HTTP。
- **Q6（带 VM 插件变更仅限本机 Tier 1 IPC）**：所有涉及 Rust/Xmas.JS 引擎的插件操作（`review`/`install`/`update`/`enable`/`disable`/`config` 写/`remove`/`forget` 以及插件 `login`/`refresh`）严格经本机 Tier 1 IPC 在宿主内执行，避免竞态破坏 `plugins.Service.disk`、确保 CPA 路由即时同步、避免短命 CLI 重复初始化 Rust VM，并守住 Windows 不从用户可写目录加载 `akplugins.dll` 的安全边界；离线仅允许只读读取 `state.json`/`catalog.json`。
- **Q3（远程插件二次解析拦截与缓存配额）**：远程 `/api/v1/*` 封禁 `/api/v1/plugins/*`，并在解析目标实体后拦截所有间接插件变更（`login`、`account reauth|refresh|rm`）返回 `403 CLI_REMOTE_UNSUPPORTED`；远程账号响应暴露逐操作 `capabilities`；远程 `usage` 仅返回插件配额缓存快照及新鲜度元数据，绝不隐式远程执行插件 JS。同时允许在 `--target plugins` 容器内通过 `docker exec` 走本机 Tier 1 回环管理插件。
- **Q12（插件审批绑定与扩权门禁）**：`plugin review` 自动刷新冷目录并输出可传递给 `--approval-file` 的审阅产物；非交互 `plugin install --yes` 必须提供 `--approval-file` 或 `--plugin-version`+`--integrity`+(`--host`|`--no-hosts`)，宿主独立复核产物完整性；`plugin config --host` 与 `plugin update <name>` 扩大主机权限时复用同一信任审批门禁；P2 CLI 在共享安装路径中默认拒绝 `RequiresLocalService == true` 插件。

### 9. Windows 可回滚原子 CLI 安装

- 保持独立控制台二进制 `akproxy-cli.exe` 安装至 `%USERPROFILE%\.local\bin\<AppName>.exe`，并维持 `~/.local/bin/.<AppName>-cli` 纯文本路径标记（`dest + "\n"`）以 100% 兼容 `removeInstalledCLI`。
- Windows 安装/升级流程通过安装目录锁文件串行化：复制并 `Sync()`/`Close()` 唯一暂存文件 `dest.new-<pid>` → 尽力清理残留 `dest.old` → 将现有 `dest` 重命名为 `dest.old`（Windows 允许重命名正被运行中进程占用的可执行文件）→ 将暂存文件重命名为 `dest`。若最后提升步骤失败，立即将 `dest.old` 回滚重命名为 `dest` 并清理暂存文件，确保用户不会丢失 `akproxy.exe`；`dest.old` 在后续启动时伺机清理。

## 备选方案与取舍

| 备选方案 | 放弃原因 |
| :--- | :--- |
| 零依赖手写 CLI 参数解析器 | 仓库已使用 Cobra `v1.10.2` 且无动态任意字段文法需求；配合 `pflag` 派生预拆分器即可兼顾透传启动器、拼写纠错与 shell 补全。 |
| Unix Domain Socket + Windows Named Pipe（`go-winio`） | 跨平台实现与容器权限维护复杂；`127.0.0.1:0` + 256-bit Bearer token + 属主权限 `runtime.json` + 浏览器头拦截 + `Proxy: nil` 无需额外依赖且语义统一。 |
| 远程 CLI 复用 Wails `/wails/runtime` 内部 RPC | 耦合未公开框架内部协议，难以独立演进安全边界（无口令 403、插件拦截与版本协商）。 |
| Windows 单二进制 + `.com` 控制台垫片 + `AttachConsole` | `akproxy` 已有独立零 WebView2 依赖的 `akproxy-cli.exe`，天然具备干净的 stdio 与 `Ctrl+C` 语义，无需承受 `AttachConsole` 与窗口销毁挂起风险。 |
| 隐藏 CLI 专用客户端密钥（原 `docs/prd/cli.md` 构想） | 对用户不透明，难以审计与轮换；改为透明用户密钥 + `--client-key` + 稳定引用更可控。 |
| `akproxy model <id>` 位置简写 | 破坏既有未知位置参数报错契约且易与子命令混淆；显式 `model set <id>` 更清晰安全。 |
| 以 `/healthz` 失败推断无旧版宿主 + `--force-offline` | 旧宿主可能在停止态、不同 `AKPROXY_PORT` 或 TLS 下运行，否定推断不可靠；显式 `profile.json` 协议版本 + `init --migrate-lock` 无误判风险。 |
| 提供 `AKPROXY_API_NO_AUTH=1` 允许无口令远程控制 API | 扩大远程未授权写配置/凭据攻击面；远程管理 API 必须以 `AKPROXY_WEB_TOKEN` 为硬门槛。 |
| 离线 CLI 直接加载 `libakplugins.*` 写 `plugins/state.json` | 易与宿主内存态冲突、增加启动开销并触犯 Windows DLL 加载边界；所有 VM 写操作统一收口至 Tier 1 IPC。 |
| 布尔 `changed: false` 错误字段 | 无法诚实表达写盘成功但重启失败或跨文件部分写入；五态 `outcome` 与真实原子边界匹配。 |
| `akproxy claude` 等改写用户原生配置文件 | 违背 `akproxy` 非破坏性定位，容易污染用户既有工具环境。 |

## 失败边界

- **未知/冲突参数与未确认操作**：在任何文件写入或外部调用前失败，退出码 `2`，`outcome: "unchanged"`，零磁盘副作用。
- **配置缺失或损坏**：只读路径不建目录、不写盘；自定义目录未初始化报 `CONFIG_NOT_INITIALIZED`；损坏 `config.yaml`/`sources.json` 报 `CONFIG_READ_FAILED` 且绝不按空列表覆写。
- **锁冲突与旧版宿主并存**：无法取得 `.akproxy.lock` 且 `runtime.json` 不可达时报 `CLI_DAEMON_CONFLICT` 不降级直写；未迁移旧配置报 `CLI_MIGRATION_REQUIRED`；过旧宿主报 `CLI_STALE_DAEMON`。
- **远程与插件越界**：无 `AKPROXY_WEB_TOKEN` 时 `/api/v1/*` 恒返 `403 REMOTE_API_DISABLED`；非回环明文 HTTP 默认拒绝；远程插件变更与间接插件变更解析后恒返 `403 CLI_REMOTE_UNSUPPORTED`；缺失插件原生引擎不阻断非插件 CLI 命令。
- **Windows 安装失败与终端污染**：Windows 替换 promote 失败自动从 `.old` 还原，失败仅通过 `CLIStatus` 记错并 toast 不阻断桌面启动；外部非信任字符串一律经 `termsafe` 净化后再输出。

## 验证

- **P0a 验证门禁（已交付）**：`internal/termsafe` 转义净化单测；`desktop.AppName()`/`DefaultPort()`/`ResolveDir()`/`ParsePublicURL()` 单测；遗留 v1 `sources.json` 只读夹具零写入测试；Windows 运行中占用可执行文件替换与 promote 失败回滚测试；`contract_test.go` 覆盖 `pflag` 预拆分全矩阵、全命令树未知参数零写入、双语 `ErrorCode` 无中文泄漏与 `internal/cli` AST 守卫；`usage --json` 与裸 `--version` 兼容测试；macOS/Windows/Linux CI 与 Server 构建检查。
- **P0b 验证门禁（已交付）**：统一 `Backend`/`Capabilities` 与解耦 CLI JSON DTO 单测；`models`、`agent`/`agents`/`agent inspect`、`status`、`doctor`（`0`/`1`/`2` 退出码、默认脱敏、`--offline` 零联网）、`connect`、`env`（无 `--reveal` 不输出占位密钥与多 Shell 转义）、`healthcheck`（显式 `--url`/`--port`/`--admin` 快路径零 `UserConfigDir`、`--admin` 组合 `--port` 覆盖管理端口、`--wait`/`--timeout`）、`setting validate`、`version` 与 `completion` 契约测试；未初始化目录与遗留 v1 `sources.json` 零写入测试；全命令树未知参数零写入、`akproxy-dev` 实例隔离与双语/AST 守卫验证。
- **P1a 验证门禁（已交付）**：`.akproxy.lock` 并发争用与 `CLI_DAEMON_CONFLICT` 测试；`InitializeProfile`（空目录、有效配置幂等、损坏配置拒覆写）与 `init --migrate-lock` 测试；`runtime.json` 属主创建权限（Unix `0600` / Windows `CreateFile` DACL）与 `mine()` 守卫测试；Tier 1 控制面（`Origin`/`Referer`/`Sec-Fetch-*` 拒绝、非回环 `Host` 拒绝、常时 Bearer 校验、`X-Akproxy-Control-Version: 1` 与 `CLI_STALE_DAEMON`、`Proxy: nil` 禁重定向）测试；`localIPCBackend` 无缝发现测试；`serve` `/healthz` `503` 排空与 `start`/`stop`（含 `-y`/`--yes`）/`restart`/`port-fix`/`log`/`logs` 契约测试；`main_server.go` `--device-login`/CLI 分发与宿主锁接线验证。
- **P1b 验证门禁（当前 PR）**：`settings_schema.go` 9 键校验、拼写建议、`proxy-url` 脱敏、多键单次校验/每文件至多一写/至多一次监听重启及诚实 `outcome` 测试；`WithOfflineWriteLock` 与旧配置 `CLI_MIGRATION_REQUIRED` / 自定义未初始化 `CONFIG_NOT_INITIALIZED` / 默认目录校验后自动初始化测试；`key` 稳定 `sha256`（`>=6` hex）/唯一标签解析、歧义与末把密钥拒绝、保留 `config.yaml` 注释及非交互 `-y`/`--yes` 门禁测试；`source` 纯只读 `show`、探测添加/刷新/删除及损坏拒覆写测试；`account` 十家内置订阅列表、纯只读 `show`、Key 计划登录、`sameAccountStore`（含拒绝无稳定 ID 旧 Kimi 文件）与删除确认测试；Tier 1 `/_akproxy/v1/{settings,keys,sources,accounts}*` 往返与脱敏测试；全命令树未知参数零写入、双语/AST 守卫验证。
- **P2–P3 验证门禁（后续阶段）**：真实 Wails Server Mode 集成测试（无口令 `403`、Basic Auth、HTTPS 默认、远程插件二次解析拦截、远程缓存配额、`--target plugins` 容器内 `docker exec`）及冷目录/审批绑定/扩权门禁/导入不泄密测试。
