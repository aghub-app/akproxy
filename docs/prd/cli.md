# 命令行

状态：Final v3 已收敛定稿。本 PRD 定义完整的命令行产品需求与兼容契约，并按阶段分批交付。**P0a、P0b、P1a 已交付，当前 PR（`feat/cli-p1b`）交付 P1b**，其余阶段（P2 / P3）均为规划阶段。各章节与验收项均显式标注阶段归属，确保文档与当前实现一致。

## 分阶段交付总览

| 阶段 | 状态 | 交付范围 |
| :--- | :--- | :--- |
| **P0a** | 已交付 | 流分离与退出码、`desktop.AppName()`/`DefaultPort()` 开发隔离、裸 `--version`/`-v` 与长参数 `--verbose`、启动器根参数预拆分与子进程环境清理、`--client-key`、终端转义净化、双语结构化错误与诚实 `outcome`、纯只读 `source_store` 与 `usage` 偏好/直播打码、`model [get\|set\|clear]`、Windows 可回滚原子 CLI 安装、Server 二进制 CLI 分发 |
| **P0b** | 已交付 | 统一 `Backend` 与解耦 CLI `--json` DTO、`models`、`agent [list\|inspect]` / `agents`、`status`、`doctor`（无宿主依赖 / `--offline`）、`connect`、安全 `env`、`healthcheck`、`setting validate`、`version`、`completion` |
| **P1a** | 已交付 | 宿主生命周期独占锁 `.akproxy.lock` 与 `profile.json` 所有权协议（`ownershipProtocol: 1`）、`init [--host <ip>] [--migrate-lock] [--json]`、最小不可变 `runtime.json` 与 Tier 1 本机回环控制面 `/_akproxy/v1/*`、`localIPCBackend` 接入统一 `Backend`、`serve`、`start`/`stop`/`restart`/`port-fix`、`log`/`logs`、全局 `-y`/`--yes` 生效 |
| **P1b** | **已交付（当前 PR）** | 离线 Tier 2 写门禁（`CLI_MIGRATION_REQUIRED` / 默认目录校验后自动初始化 / 自定义目录 `CONFIG_NOT_INITIALIZED`）与 Tier 1 CRUD 控制面路由、共享 9 键 `settings_schema.go` 与多键 `setting [list\|get\|set\|reset\|validate]`（`settings`/`config`）、`key [list\|add\|label\|rotate\|rm]`/`keys`、`source [list\|show\|templates\|add\|refresh\|rm]`/`sources`、`login` 与 `account [list\|show\|login\|reauth\|refresh\|rm]`/`accounts` |
| **P2** | 规划中（依赖 PR `#54`/`#55`） | 仅本机 Tier 1 IPC 的 `plugin`/`plugins` 生命周期与审批门禁、统一插件账号与额度（本机实时 / 远程仅缓存）、加固远程 Tier 3 `/api/v1/*`（无口令 `403`、默认 HTTPS、远程插件二次解析拦截）与远程登录对齐 |
| **P3** | 规划中（依赖 PR `#45` 重构） | 仅本机两步式 `import [scan\|apply]`，以及按需延后项（`log -f`、`plugin move\|prefer\|update --all`、桌面纯 UI 偏好、`app open\|quit`、`usage wait`） |

## 问题与用户

- **本机桌面用户**：希望在终端通过一条命令直接把 Claude Code、Codex、OpenCode、Pi 指向本机代理并注入全量模型，无需手动导出变量或改写工具原配置；同时能快速查看额度、管理默认模型与排查状态。
- **无桌面与容器部署者**：希望在 Docker 或无界面主机上直接通过同一可执行文件执行健康检查、状态诊断、登录与代理运维，并可在可信 HTTPS 边界下通过 `--server` 管理远程实例。
- **自动化脚本与 Agent 调用方**：要求严格的输出流分离、稳定可预测的退出码、结构化 `--json` 输出、不泄露明文凭据以及带诚实副作用声明的错误信封。

所有本机命令与桌面或无头宿主共用同一套单人应用数据目录（`config.yaml`、`sources.json`、`auths/`、`app.json`、`client_keys.json`、`cli.json`）。

## 产品原则与非目标

- **非破坏性透传启动**：`claude`、`codex`、`opencode`、`pi` 仅通过本次进程的临时参数或环境变量注入代理地址与模型列表，绝不改动 `~/.claude`、`~/.codex`、`~/.pi` 或 OpenCode 原有配置；本机缺少对应程序时只报错，不自动安装。
- **不隐式拉起代理或后台守护进程**：代理不可达或无运行中宿主时直接报错并给出明确操作提示，绝不偷偷拉起桌面窗口或派生隐藏后台进程。
- **透明用户密钥，弃用隐藏 CLI 密钥**：正式放弃早期「创建界面不可见的隐藏客户端密钥」构想。模型读取与启动器统一使用用户管理的客户端密钥（默认第一把，支持 `--client-key` / `AKPROXY_CLIENT_KEY` 选择）；后续破坏性密钥操作强制采用稳定 `sha256` 前缀或唯一标签，并推荐 `key add` → 切换 → `key rm` 两步零停机轮换。
- **严格克制的命令边界（非目标）**：
  - 不提供多用户、多租户、计费账本、预算上限、云端同步、MCP 库或会话检索。
  - 不为 Grok、Gemini、Kimi、Devin、Meta 等订阅提供顶层品牌子命令（订阅管理统一归入 `usage` 及后续 `login` / `account`）。
  - 安装 CLI 不弹出管理员权限提示，设置页不提供命令行开关或独立「命令行」标签。
  - 不在远程 `--server` 暴露插件变更，不在远程 `usage` 隐式执行插件 JS，不提供 `AKPROXY_API_NO_AUTH=1` 或 `--force-offline` 绕过开关，不自动下载外部运行时。

## 全局交互契约与安全边界

### 1. 实例名与开发隔离 `[P0a/P0b]`

- 命令行与桌面构建共享构建期应用实例名（正式版 `akproxy`，开发隔离构建 `akproxy-dev`）及默认端口（`8317` / `18317`）。
- 命令用法与帮助示例、错误提示文案、用户配置根目录、容器默认数据根（`/data/<实例名>`）、自动安装命令名（`~/.local/bin/<实例名>`）及补全脚本名称均由此动态派生。

### 2. 输出流分离、终端安全与 `--json` `[P0a/P0b]`

- `stdout` 仅输出命令结果数据（普通文本、单值或合法 UTF-8 JSON）；`stderr` 仅输出错误信息、交互提问与人类模式告警。
- `--json` 模式下禁止交互提问与散文告警，输出 2 空格缩进且不转义 HTML 字符的 JSON。
- `usage [服务] --json` 严格保持既有顶层 JSON 数组（`[]SubscriptionUsageEntry`）向后兼容；其他命令的 `--json` 成功输出使用独立于前端 Wails 绑定的 CLI 数据结构（`[P0a]` 覆盖 `model` 子命令，`[P0b]` 覆盖全部只读发现、连接与诊断命令，`[P1a]` 覆盖 `init`、`start`、`stop`、`restart`、`port-fix`、`log`，`[P1b]` 覆盖 `setting`、`key`/`keys`、`source`/`sources`、`login`、`account`/`accounts`，`[P2+]` 覆盖后续新增命令）。对于完成检测但返回负向结果的诊断/探测命令（`doctor`、`healthcheck`、`setting validate`，退出码 `1`），`--json` 将其结构化报告 DTO（`DoctorDTO` / `HealthcheckDTO` / `SettingsValidateDTO`）写入 `stdout` 且 `stderr` 为空。
- 所有来自外部账号、厂商套餐、上游诊断、插件描述或日志的不可信文本在写入终端前剥离 C0/C1 控制字符及 ANSI/CSI/OSC 等转义序列，防止剪贴板注入（OSC 52）与终端伪造。

### 3. 版本、详细日志与快路径 `[P0a/P0b]`

- 根命令 `--version` 与 `-v` 严格输出裸 `<Version>\n`（桌面端启动时逐字比对 stdout 决定是否重装）；完整构建元数据由独立的 `version [--json]` 命令提供。
- `--verbose` 仅保留长参数，不占用 `-v`；在人类错误输出下展开脱敏后的底层诊断细节。
- 子命令不得注册 `--version`（后续插件版本参数使用 `--plugin-version`）。
- `-h`/`--help`、`-v`/`--version`、`version`、`completion`（含别名 `completions`）以及显式指定目标（`--url`、`--port` 或 `--admin`）的 `healthcheck` 在解析用户配置目录前即时响应，不依赖 `HOME`/`XDG_CONFIG_HOME` 且零磁盘写入。

### 4. 结构化错误、双语本地化与诚实 `outcome` `[P0a/P0b]`

- 命令行错误使用结构化错误码（复用应用错误模型并定义 CLI 专属 `CLI_*` 错误码）。
- 语言按 `--lang` > `AKPROXY_LANG` > `app.json` > 系统语言 > `zh-CN` 解析；人类与 `--json` 错误的 `message` 与 `hint` 严格依据 `(code, params, fix, lang)` 渲染，英文模式下绝不透出未翻译的中文回退文本。命令名、参数名、错误码与 JSON 键保持英文/ASCII；服务名、厂商原始套餐名与外部诊断不随语言改写。
- 严格区分**已完成检测的负向诊断/探测报告**与**命令调用/预检/运行时失败**：
  - 当 `doctor`（发现异常项）、`healthcheck`（目标不健康或 `--wait` 超时）或 `setting validate`（存在无效或缺失必需文件）完成检测并返回退出码 `1` 时，`--json` 将命令自身的结构化报告 DTO（`DoctorDTO` / `HealthcheckDTO` / `SettingsValidateDTO`）写入 `stdout` 并保持 `stderr` 为空；
  - 其余所有 `--json` 失败（含用法/参数错误、退出码 `2` 的预检或无法检测错误、退出码 `130` 中断以及非诊断命令的运行时错误）均保持 `stdout` 为空，`stderr` 输出单条 JSON 错误信封：`{"error":{"code","message","detail?","params?","fix?","hint?","outcome"}}`。
- **`outcome` 诚实反映副作用状态**，仅允许五个取值：
  - `unchanged`：证实未修改任何磁盘文件或运行态（人类模式附加 `未做任何更改` / `: nothing was changed`）。
  - `persisted`：配置已落盘，但运行中宿主重启或热重载失败/尚未生效。
  - `applied`：运行态已生效但伴随次级非致命错误。
  - `partial`：多步写入部分成功，提示检查当前状态后修复。
  - `unknown`：发起变更请求后超时或断连，提示先确认状态再重试。

### 5. 退出码 `[P0a/P0b]`

| 退出码 | 语义 |
| :--- | :--- |
| `0` | 执行成功或目标健康（含 `doctor` 无故障项） |
| `1` | 运行时、领域或网络错误（含 `doctor` 发现异常、`healthcheck` 不健康或超时、`setting validate` 存在无效或缺失必需配置） |
| `2` | 用法错误、未知/冲突参数、缺少 `--yes` 或审批绑定、非交互受限、远程不支持、需已初始化配置的操作命令遇到未初始化自定义目录（`status`/`doctor`/`setting validate` 等显式检查/校验命令直接检查未初始化目录），以及 `doctor`/`setting validate` 无法解析目录或无法检测 |
| `130` | 用户中断（`SIGINT` / `Ctrl+C`） |
| 子进程退出码 | Coding Agent 透传启动器原样透传子进程退出码 |

### 6. 全局参数与环境变量

| 全局参数 | 环境变量 | 阶段 | 语义 |
| :--- | :--- | :--- | :--- |
| `--json` | — | `[P0a]` | 结构化 JSON 输出（启动器动词前传入时被拒绝，退出码 `2`） |
| `--lang <zh-CN\|en\|system>` | `AKPROXY_LANG` | `[P0a]` | 覆盖输出语言 |
| `--no-color` | `NO_COLOR` | `[P0a]` | 禁用终端着色（非 TTY 或 `TERM=dumb` 自动禁用） |
| `--config-dir <path>` | `AKPROXY_CONFIG_DIR` | `[P0a]` | 覆盖配置根目录（按需延迟解析） |
| `--port <1-65535>` | `AKPROXY_PORT` | `[P0a/P1a]` | 覆盖本进程目标代理端口（或 `[P1a]` `serve` 监听端口），不改写配置文件 |
| `--client-key <ref>` | `AKPROXY_CLIENT_KEY` | `[P0a]` | 选择客户端密钥（1 起始序号、`sha256` 前缀或唯一标签，默认 `1`） |
| `--verbose` | — | `[P0a]` | 人类错误输出展示脱敏诊断细节（仅长参数） |
| `-h`, `--help` | — | `[P0a]` | 快路径帮助（零磁盘/网络副作用） |
| `-v`, `--version` | — | `[P0a]` | 输出裸 `<Version>\n` |
| `-y`, `--yes` | — | `[P1a/P1b]` | 非交互环境确认破坏性或停机操作（`[P1a]` 用于 `stop`，`[P1b]` 扩展至 `key rm`/`key rotate`、`source rm` 与 `account rm`，`[P2]` 插件授权还须绑定审阅产物） |
| `--server <url>` | `AKPROXY_SERVER` | `[P2]` | 指定远程 Server 管理端地址（非回环默认要求 HTTPS） |
| `--allow-insecure-http` | — | `[P2]` | 显式允许非回环 `--server` 使用明文 HTTP |
| `--token-env <VAR>` / `--token-stdin` | `AKPROXY_WEB_TOKEN` | `[P2]` | 远程管理端 Basic 口令来源（不提供明文 `--token` 命令行参数） |
| `--proxy-url <url>` | `AKPROXY_PROXY_URL` | `[P2]` | 反代场景下覆盖启动器连接的外部代理根地址 |

### 7. 敏感输入、只读边界与初始化规则

- **纯只读零写入 `[P0a/P0b]`**：所有只读路径绝不创建缺失配置目录，绝不隐式把遗留 v1 `sources.json` 写回磁盘（仅内存解码为 v2 视图）；未知参数或参数校验失败一律零磁盘写入。
- **区分无宿主依赖与纯网络离线 `[P0a/P0b/P1a/P1b]`**：`usage`、`doctor` 默认不依赖运行中宿主但会联网查询；`model get`（不带 `--effective`）、`model clear`、`agent list`/`agents`、`doctor --offline`、`setting validate`、`log`/`logs`、`version`、`completion` 严格不访问网络；`setting list`/`setting get`、`key list`/`keys`、`source list`/`sources`、`source show`、`account show`、`connect` 与 `env` **零外部/上游网络请求**（`source show` 与 `account show` 绝不触发上游探测或额度刷新；存在运行中本机宿主时查询本机回环 Tier 1 `/_akproxy/v1/*`，否则纯离线读取本地配置）。
- **凭据输入与脱敏 `[P0a/P0b/P1a/P1b]`**：启动器启动子进程前清理环境中的 `AKPROXY_WEB_TOKEN` 等管理与控制面凭据（`[P0a]`）；`usage` 遵循 `app.json` 的 `livestream` 直播打码偏好并支持 `--unredacted`（`[P0a]`）；`doctor`、`agent inspect`、`connect`、`key list`/`keys`、`source list`/`sources`、`account list`/`accounts`、`setting list`/`setting get` 默认脱敏敏感信息（`[P0b/P1b]`）；`env` 未传 `--reveal` 时只输出 `*_BASE_URL` 并在 `stderr` 提示，绝不输出伪造遮罩占位密钥（`[P0b]`）；`log`/`logs` 输出经 `termsafe` 净化剥离控制字符（`[P1a]`）；一切导入密钥/口令的写命令提供 `--*-stdin`、`--*-env` 或隐藏 TTY 输入，不强制明文放进命令行参数（`[P1b]`）。
- **Day-1 初始化与离线写门禁 `[P1a/P1b]`**：以有效配置状态（`config.yaml` 存在且可读）而非空目录存在与否判定初始化（适配 Docker 空挂载卷）；默认配置目录在参数校验通过后允许自动初始化（`[P1b]` 覆盖 `setting set`/`reset`、`key add`、`source add`、`login` 等离线写操作）；需已初始化配置的操作命令（如不带 `--init` 的 `serve` 及各 P1b 离线写命令）遇到未初始化的自定义 `--config-dir` 时以 `CONFIG_NOT_INITIALIZED`（退出码 `2`、`outcome: "unchanged"`）快速失败，需显式运行 `init` 或 `serve --init`（`status`、`doctor`、`setting validate` 等显式检查/校验命令则直接检查未初始化自定义目录）；离线写命令遇到已初始化但缺少 `ownershipProtocol >= 1` 的遗留无锁配置时以 `CLI_MIGRATION_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）拒绝写入；已存在但损坏或不完整的配置拒绝静默覆盖（`CONFIG_READ_FAILED`）。

## 已交付能力（P0a）

### 1. 桌面自动安装与 Windows 可回滚原子替换

- 桌面安装包随附独立控制台命令行二进制（`akproxy-cli` / `akproxy-cli.exe`），启动时自动自检并安装至 `~/.local/bin/<实例名>`（不请求管理员权限，设置页无开关，兼容保留旧版 `app.json` 中的 `cliEnabled` 字段）。
- 正式版比对已安装命令的 `--version` 输出，一致则保留并补齐 PATH，不一致或缺失则替换；开发版（`dev`）每次启动都覆盖安装。安装失败不阻断启动，通过 toast 报错。
- 维持 `~/.local/bin/.<实例名>-cli` 纯文本安装标记格式，保证跨版本卸载兼容且不删除用户自有同名文件。
- Windows 替换通过安装目录锁文件串行化，先写入并刷盘唯一暂存文件，再将可能正被运行中子进程占用的目标可执行文件重命名为 `.old` 后提升新文件；提升失败立即将 `.old` 回滚还原，残留 `.old` 在后续启动时自动清理。

### 2. Server 二进制 CLI 分发

- Server 模式二进制优先保留内部 `--device-login` 工作进程分支；无参数启动时运行 Wails Server 模式；传入其余参数时直接进入命令行入口执行并返回对应退出码，使容器内 `docker exec akproxy akproxy ...` 开箱可用，无需额外打包第二份命令行二进制。

### 3. 非破坏性 Coding Agent 透传启动器

- `claude`、`codex`、`opencode`、`pi` 启动前实时请求代理 `/v1/models`，将全量可用模型非破坏性注入各自原生模型列表：
  - **Claude**：临时 `--settings` 写入 `modelPicker`（`replaceBuiltInOptions: true`）与本机代理 `env`，清除冲突的 `ANTHROPIC_API_KEY`。
  - **Codex**：临时 `-c model_catalog_json=...` 叠加全量目录与 provider 配置，密钥经环境变量传递而不进入参数，不复制也不改动 `~/.codex`。
  - **OpenCode**：通过进程环境变量 `OPENCODE_CONFIG_CONTENT` 注入全量 `models`，不写临时文件。
  - **Pi**：通过临时 `PI_CODING_AGENT_DIR` 写入全量 `models.json` 并继承用户扩展、会话与非模型偏好（优先软链，Windows 免开发者模式时目录建 NTFS Junction、单文件优先硬链，极端不可链接时经 `--session-dir` 直指原会话目录并防环复制其余内容），退出自动清理。
- **根参数预拆分**：仅在启动器动词**之前**解析全局根参数（如 `--config-dir`、`--port`、`--client-key`、`--lang`、`--verbose`），遇到 `--` 终止解析且不把参数值（如 `--config-dir claude`）误判为启动器；动词之后全部参数原样透传给子进程（`<实例名> claude --help` 透传给 `claude`，`<实例名> -h claude` 与 `<实例名> help claude` 展示自身帮助）；在动词前传入 `--json` 等不兼容全局参数时直接报错（退出码 `2`，`outcome: "unchanged"`）。
- **模型选择与密钥**：不再要求先运行 `model`。默认模型优先级为：命令行显式 `--model`/`-m` > `cli.json` 中仍可用的已保存模型 > 按工具智能选首项（Claude 优先 `claude-*`，Codex 优先 `codex`/`gpt-*`，其余取首项）。客户端密钥默认第一把，可通过 `--client-key` / `AKPROXY_CLIENT_KEY` 切换。启动子进程前清理管理口令与控制面敏感环境变量。代理不可达、模型为空或找不到目标程序时报错，不自动启动代理或安装程序。

### 4. 默认模型管理（`model`）

- `akproxy model`（无参数）：在交互终端下读取 `/v1/models`，通过 `gum filter` 实时模糊搜索并写入 `cli.json`（取消不改动原值）；在非交互终端返回 `CLI_NON_INTERACTIVE`（退出码 `2`）；传入未识别位置参数（如 `akproxy model extra`）返回 `CLI_USAGE_ERROR`（退出码 `2`）。
- `akproxy model get [--effective] [--agent <name>] [--json]`：默认纯离线读取 `cli.json` 中已保存的默认模型；加 `--effective` 结合实时 `/v1/models` 输出对应代理工具（默认按工具规则或指定 `--agent`）实际生效的启动模型与来源。
- `akproxy model set <id> [--force] [--json]`：非交互写入默认模型；默认校验 `<id>` 存在于实时 `/v1/models`，传入 `--force` 可离线强制写入。
- `akproxy model clear [--json]`：纯离线清除 `cli.json` 中保存的默认模型。

### 5. 订阅实时额度查询（`usage`）

- `akproxy usage [服务] [--json] [--unredacted]`：直接读取应用目录中的已保存订阅凭据（不要求代理运行，纯只读解码 `sources.json` 绝不写盘），并发查询全部十家订阅账号的实时套餐、窗口百分比、重置时间与额外积分；支持忽略大小写与首尾空白的服务筛选。
- `--json` 原样输出顶层 `[]SubscriptionUsageEntry` 数组，不暴露明文 API Key 或令牌。
- 人类可读输出遵循 `app.json` 中的百分比模式（剩余/已用）、重置时间模式（倒计时/具体时间）以及 `livestream` 直播打码偏好（传 `--unredacted` 可临时展示完整标识）；显式执行 `usage` 不受桌面后台轮询开关关闭影响；输出文本经终端控制字符净化。

## 已交付能力（P0b）

### 1. 统一 `Backend` 能力抽象与解耦 CLI `--json` DTO

- 引入统一的 `Backend` 接口与 `capabilities` 能力描述承载所有 P0b 命令（P0b 提供本机只读/实时探测实现，P1a 已接入本机回环控制面 Tier 1 `localIPCBackend`，P2 将接入远程控制面 Tier 3）而无需重写命令层。
- 全部 P0b 命令的 `--json` 输出均采用 CLI 自有、独立于前端 Wails 绑定的版本化 DTO 结构（同时严格保持 `usage --json` 顶层数组向后兼容）。

### 2. 实时模型目录（`models`）

- `models [--filter <glob>] [--json]`：使用解析后的本机代理客户端（遵循 `--port`/`AKPROXY_PORT`/`config.yaml` 与 `--client-key`/`AKPROXY_CLIENT_KEY`，回环直连不经系统代理）实时拉取 `/v1/models`。
- `--filter <glob>` 针对完整模型 ID 字符串执行大小写不敏感子串或 glob 匹配（将 `openai/gpt-4o` 等带提供商前缀 ID 中的 `/` 视为普通字符而非路径分隔符）；非法 glob 语法在发起网络请求前即返回 `CLI_USAGE_ERROR`（退出码 `2`，`outcome: "unchanged"`）。人类输出经终端转义净化。

### 3. Coding Agent 发现与零泄漏启动预览（`agent` / `agents`）

- `agent` / `agent list` / `agents`（`[--json]`）：纯只读、纯离线检测本机已安装的 Coding Agent（`claude`、`codex`、`opencode`、`pi`），展示安装状态与可执行文件路径，不触发网络请求且零磁盘写入。
- `agent inspect <agent> [--model <id>] [--reveal] [--json]`：零泄漏只读预演指定 Agent 的单次启动过程，完整说明启动解析链：
  - 生效模型及其来源（`--model` 显式指定 / `cli.json` 已保存 / 工具启发式 / 首个可用）；
  - 代理地址及其来源（`--port` / `AKPROXY_PORT` / `config.yaml`）；
  - 客户端密钥引用与脱敏标识（默认遮罩，仅传 `--reveal` 时展示明文密钥）；
  - 可执行文件路径、将注入的环境变量与临时虚拟配置摘要。
- `inspect` 绝不修改用户原生工具配置，也不会在磁盘残留临时目录。

### 4. 实例与代理状态总览（`status`）

- `status [--json]`：纯只读零写入（面对未初始化目录或遗留 v1 `sources.json` 均不创建目录、不落盘）汇总应用实例名、版本、配置目录、初始化状态（`initialized`，按有效配置状态而非空目录判定）、后端连接模式（`backendMode`）与能力集（`capabilities`）、实时代理连通状态（回环直连探测 `/healthz`）、已绑定/已保存/对外公开地址（设置 `AKPROXY_PUBLIC_URL` 时经统一规则校验解析）、监听模式、出站代理模式、路由策略，以及客户端密钥、API 来源与账号计数。

### 5. 零修改健康诊断（`doctor`）

- `doctor [--json] [--unredacted|--accounts] [--offline]`：纯只读零写入执行多项诊断检查（未初始化目录安全返回 `initialized: false`，遗留 v1 `sources.json` 仅内存解码）：
  - 配置与档案完整性：`config.yaml`（与内嵌 SDK 一致的多文档与语义校验）、`sources.json`（纯只读 v1/v2 解码）、`app.json`、`client_keys.json`、`cli.json` 与至少一把客户端密钥不变量；
  - 出站代理配置（`system` 与 `custom` 协议校验，默认遮罩地址中的凭据）；
  - 实时代理可达性与 `/v1/models` 鉴权检查（传 `--offline` 时跳过且严格零网络请求）；
  - CLI PATH 安装状态（`~/.local/bin/<实例名>` 与 `PATH`）及本机 Coding Agent 检测。
- 默认开启隐私脱敏：对密钥、账号标识、出站代理凭据及路径中的宿主用户名进行遮罩；仅传入 `--unredacted`（或 `--accounts`）时展示完整标识。
- 退出码严格区分：`0`（全部通过或仅告警）、`1`（发现异常项；`--json` 下向 `stdout` 输出结构化 `DoctorDTO` 报告且 `stderr` 为空）、`2`（无法检测或用法错误；`--json` 下向 `stderr` 输出错误信封且 `stdout` 为空）。

### 6. 接入信息与安全环境变量导出（`connect`、`env`）

- `connect [--client-key <ref>] [--reveal] [--curl] [--json]`：纯只读离线输出带 `/v1` 的代理 Base URL、OpenAPI `/docs` 地址与所选客户端密钥（默认遮罩，仅 `--reveal` 展示明文），可选 `--curl` 输出可直接参考的请求示例；设置 `AKPROXY_PUBLIC_URL` 时优先使用经校验的对外公开地址。
- `env [--client-key <ref>] [--reveal] [--shell <sh|fish|pwsh|dotenv>] [--format <openai|anthropic|all>] [--json]`：纯只读离线生成环境变量导出或赋值文本（同样优先使用 `AKPROXY_PUBLIC_URL`）：
  - `sh`、`fish`、`pwsh` 输出可由对应 Shell 直接 `eval`/求值的导出语句；`dotenv` 输出 `.env` 格式的 `KEY=VALUE` 赋值（双引号值按 `\\`、`\"`、`\$`、`` \` ``、`\n`、`\r` 转义）；包含原始控制字符的密钥将被直接拒绝，绝不未转义输出或静默篡改。
  - **绝不输出遮罩占位密钥**：未传 `--reveal` 时，`stdout` 仅输出非敏感的 `*_BASE_URL` 变量（`OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL`），人类模式在 `stderr` 给出提示说明需传 `--reveal` 才导出 `*_API_KEY`；`--json` 模式下未传 `--reveal` 时省略明文密钥并在 JSON 中携带结构化提示，绝不向 `stderr` 输出散文告警。

### 7. 容器存活探针（`healthcheck`）

- `healthcheck [--wait] [--timeout <dur>] [--admin] [--url <u|host:port>] [--json]`：面向容器与自动化脚本的零外部依赖存活探针，默认探测代理 `/healthz`，传入 `--admin` 时探测管理端 `/health`（与 `--port` 同时使用时以 `--port` 覆盖被探测的管理端口，否则默认探测 `WAILS_SERVER_HOST` 或 `127.0.0.1` 上的 `WAILS_SERVER_PORT` 或 `8080`）。
- 显式传入 `--url`、`--port` 或 `--admin` 时走快路径，不调用 `UserConfigDir` 且零磁盘访问；回环请求直连（禁用环境代理）且不跟随重定向。
- `--wait` 在 `--timeout` 时间内轮询直至健康或超时，并响应中断信号（`Ctrl+C` 退出码 `130`）；未显式指定 `--url`/`--port`/`--admin` 时，每轮重试在剩余超时预算内重新解析动态目标（覆盖冷启动宿主稍后写入 `runtime.json` 的场景，派生控制面探测超时回退继续等待而不误报 `130`）。退出码为 `0`（健康；人类模式静默 `stdout`，`--json` 输出结构化 `HealthcheckDTO`）、`1`（不健康或超时；`--json` 下仍向 `stdout` 输出结构化 `HealthcheckDTO` 且 `stderr` 为空）、`2`（用法错误、非法目标地址或非法超时；`--json` 下向 `stderr` 输出错误信封且 `stdout` 为空）。

### 8. 只读配置校验（`setting validate`）

- `setting validate [--json]`（支持 `settings` / `config` 别名）：纯只读零写入校验 `config.yaml`（多文档与语义校验）、`sources.json`（纯只读 v1/v2 解码）、`app.json`、`client_keys.json` 与 `cli.json` 的完整性及核心不变量，逐文件报告校验结果。面对未初始化的自定义 `--config-dir`，`setting validate` 直接执行检查并在校验报告中标明缺失 `config.yaml`（退出码 `1`，而非 `CONFIG_NOT_INITIALIZED`）；全部有效返回退出码 `0`，存在无效或缺失必需文件返回退出码 `1`（`--json` 下向 `stdout` 输出结构化 `SettingsValidateDTO` 且 `stderr` 为空），无法解析配置目录或用法/参数错误返回退出码 `2`（`--json` 下向 `stderr` 输出错误信封且 `stdout` 为空）。

### 9. 完整版本元数据与动态补全（`version`、`completion`）

- `version [--json]`：快路径零磁盘、零 `UserConfigDir` 输出完整构建与实例元数据（版本、提交、构建模式、平台架构、Go 版本、实例名与默认端口），与保持裸 `<Version>\n` 的 `-v`/`--version` 职责分离。
- `completion <bash|zsh|fish|powershell>`（别名 `completions`）：快路径零磁盘、零 `UserConfigDir` 按当前构建实例名（`akproxy` 或 `akproxy-dev`）动态生成 Shell 补全脚本；未知 Shell 名称或未知参数返回退出码 `2`。

## 已交付能力（P1a）

### 1. 宿主生命周期独占锁、所有权协议与 `init`

- **独占锁 `.akproxy.lock`**：桌面应用、`akproxy-server` 与无头 `akproxy serve` 在任何目录创建、初始化或配置写入之前获取 OS 级独占锁 `<root>/.akproxy.lock`（Unix `flock` / Windows `LockFileEx`；取锁前允许零写入只读预检，并在持锁后复核状态），并持续持有至优雅退出释放全部资源；取锁失败且 `runtime.json` 不可达时返回 `CLI_DAEMON_CONFLICT`（`outcome: "unchanged"`），绝不降级直写。跨机共享网络文件系统（NFS/SMB）不受支持。
- **所有权协议标记 `profile.json`**：P1a 起所有宿主在持锁期间写入 `<root>/profile.json`（`{"ownershipProtocol": 1}`），作为后续 P1b 离线 CLI 写入判定协议版本的依据。
- **`init [--host <ip>] [--migrate-lock] [--json]`**：
  - 按有效配置状态（而非目录存在与否）判定初始化，适配 Docker 空挂载卷场景；
  - 对已初始化的有效配置幂等返回，对损坏或不完整配置报错（`CONFIG_READ_FAILED`）且拒绝静默覆盖；
  - `--migrate-lock` 在取得独占锁并确认配置有效后，为遗留无锁配置完成一次性所有权协议迁移（写入 `ownershipProtocol: 1`）；`/healthz` 仅作正向冲突提示，绝不用其失败反推无旧版宿主运行，**不提供 `--force-offline`** 绕过开关。

### 2. 最小不可变 `runtime.json` 与 Tier 1 本机回环控制面

- **`runtime.json`**：运行中宿主在 `<root>/runtime.json` 原子创建启动期不可变发现文件，**创建瞬间即施加仅属主可读写权限**（Unix `0600`；Windows 通过 Win32 `CreateFile` 显式属主 DACL 创建，绝不递归改写 `--config-dir` 父目录 ACL）。仅含 `{version, protocolVersion, appName, mode, pid, host, startedAt, controlAddr, controlToken}`（`host` 用于隔离共享卷场景下的容器 PID 1 冲突；退出时通过 `mine()` 校验 `{pid, startedAt, host}` 匹配自身后才删除）。
- **Tier 1 回环控制面 `/_akproxy/v1/*`**：仅监听 `127.0.0.1:0`（临时端口零冲突），强制回环 `Host` 校验、拒绝携带 `Origin`/`Referer`/`Sec-Fetch-*` 头的请求（`403`）、常时比较 256-bit 随机 Bearer token（`401`），并返回 `X-Akproxy-Control-Version: 1`、`X-Akproxy-Version` 与 `Cache-Control: no-store`。首批提供 `GET /_akproxy/v1/status` 以及 `POST /_akproxy/v1/service/{start,stop,restart,port-fix}`；缺失控制版本头或已知端点返回 `404` 时 CLI 报 `CLI_STALE_DAEMON`（退出码 `1`，`outcome: "unchanged"`）。
- **客户端防截获与 `localIPCBackend`**：CLI 客户端强制克隆传输层设 `Proxy: nil` 并禁止重定向，防止环境变量代理截获回环流量或泄露 `controlToken`。经活体校验的 `runtime.json` + `GET /_akproxy/v1/status` 通过 `localIPCBackend` 无缝接入统一 `Backend`，为 `status`、`doctor`、`models`、`agent inspect`、启动器（`claude`/`codex`/`opencode`/`pi`）、`connect` 与 `env` 提供实时 Tier 1 发现（`0.0.0.0`/`::`/空主机改写为 `127.0.0.1`），无运行中宿主时回退本机只读/探测实现。

### 3. 生命周期与运维命令（`serve`、`start`、`stop`、`restart`、`port-fix`、`log`）

- **`serve [--init] [--host <ip>] [--port <p>] [--public-url <url>] [--drain <dur>]`**：
  - 启动前台无头代理与 Tier 1 本机回环控制面（不内嵌前端 Web 资源，不提供 `--web`）；持有 `.akproxy.lock`、写入 `profile.json` 与 `runtime.json`。
  - 默认根目录通过参数校验后允许自动初始化；自定义 `--config-dir` 未初始化须显式传 `--init`，否则返回 `CONFIG_NOT_INITIALIZED`（退出码 `2`）。
  - `--public-url` 复用非构建标签隔离的 `desktop.ParsePublicURL` 校验（仅 HTTP(S)、剥离末尾 `/v1`、禁凭据/查询/片段、错误不回显原始输入）。
  - 收到 `SIGTERM` 时立即将自有 `/healthz` 切为 `503 Service Unavailable`（`{"status":"draining"}`），并按确定性 `--drain` / `AKPROXY_DRAIN`（默认 `7s`，无 Kubernetes 等隐藏环境推断魔法）排空在途请求后退出；Wails Server Mode 的 `:8080/health` 由 Wails v3.2.0 接管，不伪造 503 预切。退出码 `0` / `1` / `2` / `130`。
- **`start [--wait] [--timeout <dur>] [--json]`**：经 Tier 1 控制面启动运行中宿主内的内嵌代理；无运行中宿主时立即返回 `SERVICE_NOT_RUNNING` 并提示打开桌面应用或执行 `<实例名> serve`，绝不隐式拉起桌面或派生后台守护进程。
- **`stop [--yes] [--json]`**：经 Tier 1 控制面停止运行中宿主内的内嵌代理；交互终端列出影响并确认 `[y/N]`，非交互终端缺少全局 `-y`/`--yes` 时返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`，`outcome: "unchanged"`）。
- **`restart [--wait] [--timeout <dur>] [--json]`**：经 Tier 1 控制面重启运行中宿主内的内嵌代理。
- **`port-fix [--json]`**：经 Tier 1 控制面调用宿主 `SwitchToAvailablePort()` 切换至可用端口以解决 `PORT_IN_USE`。
- **`log [--path] [-n <lines>]`**（薄复数快捷命令 `logs`）：纯本机离线只读查看运行日志文件路径（`--path`）或经 `termsafe` 净化的最近 `N` 行日志（日志文件缺失时安全处理；实时跟踪 `-f` 延后至 P3）。

## 已交付能力（P1b，当前 PR）

### 1. 离线 Tier 2 写入门禁与 Tier 1 控制面 CRUD 路由

- **运行中宿主路由**：存在经活体校验的本机宿主时，P1b 所有设置、密钥、API 来源与账号变更均通过 Tier 1 本机回环控制面 `/_akproxy/v1/*` 执行（复用同一回环 `Host`、`Origin`/`Referer`/`Sec-Fetch-*` 拒绝、常时 256-bit Bearer token 校验与 `Proxy: nil` 禁重定向规则）：
  - 设置：`GET /_akproxy/v1/settings`、`POST /_akproxy/v1/settings/{apply,reset}`
  - 客户端密钥：`GET /_akproxy/v1/keys`（默认脱敏，仅 `?reveal=1` 返回明文）、`POST /_akproxy/v1/keys/{add,label,rotate,delete}`
  - API 来源：`GET /_akproxy/v1/sources`、`GET /_akproxy/v1/sources/{show,templates}`、`POST /_akproxy/v1/sources/{add,refresh,delete}`
  - 账号与订阅：`GET /_akproxy/v1/accounts`、`GET /_akproxy/v1/accounts/show`、`POST /_akproxy/v1/accounts/{login,reauth,refresh,delete}`
  - 错误响应除 `AppError` 字段外显式携带诚实 `outcome`。
- **离线 Tier 2 写门禁**：无运行中宿主时，所有 P1b 写命令在参数校验通过后获取独占 `.akproxy.lock`：
  - 遇损坏配置返回 `CONFIG_READ_FAILED`（零写入）；
  - 遇未初始化自定义 `--config-dir` 返回 `CONFIG_NOT_INITIALIZED`（退出码 `2`、`outcome: "unchanged"`，须先运行 `init` 或 `serve --init`）；
  - 遇未初始化默认配置目录，在参数校验通过后执行自动初始化；
  - 遇已初始化但缺少 `ownershipProtocol >= 1` 的遗留无锁配置，返回 `CLI_MIGRATION_REQUIRED`（退出码 `2`、`outcome: "unchanged"`），要求启动一次 P1a+ 宿主或关闭旧宿主后运行 `init --migrate-lock`。
  - 取锁失败且控制面不可达时返回 `CLI_DAEMON_CONFLICT`（`outcome: "unchanged"`），绝不降级直写。

### 2. 规范 9 键核心设置（`setting` / `settings` / `config`）

- 共享单一事实来源 `internal/desktop/settings_schema.go`，覆盖以下 9 项核心点分键（桌面纯 UI 偏好 `theme`/`sound`/`pacing`/`update.*` 仍延后至 P3）：

| 规范键 | 存储文件 | 允许值 / 类型 | 默认值 | 运行中宿主副作用 |
| :--- | :--- | :--- | :--- | :--- |
| `service.listen` | `config.yaml` | `local` \| `all` \| `<ip-or-host>` | `local`（`127.0.0.1`） | 平滑监听重启 |
| `service.port` | `config.yaml` | `1..65535` 整数 | `desktop.DefaultPort()`（`8317` / `18317`） | 平滑监听重启 |
| `service.proxy-url` | `config.yaml` | `system` \| `""` \| `http\|https\|socks5\|socks5h://...` | `system`（`""`） | 零重启热重载（`get`/`list` 脱敏 userinfo） |
| `service.routing-strategy` | `config.yaml` | `round-robin` \| `weighted-round-robin` \| `fill-first` | `round-robin` | 零重启热重载 |
| `service.debug` | `config.yaml` | `on` \| `off`（兼容 `true`\|`false`） | `off` | 零重启热重载 |
| `app.language` | `app.json` | `system` \| `zh-CN` \| `en` | `system` | 立即生效 |
| `app.livestream` | `app.json` | `on` \| `off`（兼容 `true`\|`false`） | `off` | 立即生效 |
| `app.usage-percent-mode` | `app.json` | `left` \| `used` | `left` | 立即生效 |
| `app.usage-reset-mode` | `app.json` | `countdown` \| `exact` | `countdown` | 立即生效 |

- 子命令：`setting [list|get <key>|set <k=v>...|set <k> <v>|reset <key>|validate] [--json]`（别名 `settings`、`config`；`validate` 为 P0b 已交付纯只读校验）。未知键提供拼写纠错建议（`did you mean`）并返回退出码 `2`、`outcome: "unchanged"`。
- **多键联合写入不变量**：`set k1=v1 k2=v2` 在任何落盘前统一校验全部键与值（任一非法即零写入并返回 `outcome: "unchanged"`）；每个底层存储文件（`config.yaml` / `app.json`）至多写入一次，运行中宿主至多触发一次监听重启；若 `config.yaml` 已落盘但监听重启失败（如 `PORT_IN_USE`）诚实报告 `outcome: "persisted"`，若 `config.yaml` 成功而 `app.json` 失败诚实报告 `outcome: "partial"`。

### 3. 客户端密钥管理（`key` / `keys`）

- 提供 `key [list|add|label|rotate|rm]` 与薄复数快捷命令 `keys`（等价 `key list`）。
- **脱敏与输入**：`list` 默认脱敏显示（`index`、8 位 `sha256` 前缀 `id`、`label`、`keyMask`、`createdAt`），仅传 `--reveal` 时展示明文；`add` 支持 `--label <name>`、`--value-stdin` 与 `--value-env <VAR>`，省略值时自动生成 `sk-<48hex>` 并仅在本次返回中打印完整新密钥。
- **稳定引用与不变量**：`label <stable-ref> <name|--clear>`、`rotate <stable-ref>` 与 `rm <stable-ref>` **强制使用稳定标识**——至少 6 位十六进制 `sha256` 前缀（可选 `sha256:` 前缀，存在歧义时拒绝）或唯一标签，**禁止使用会随增删漂移的数字序号**。
- **至少一把密钥与零停机轮换**：删除最后一把密钥以 `NO_CLIENT_KEYS` 拒绝；`rotate` 生成新密钥并保留原标签与 `>=1` 不变量，面向生产零停机场景推荐两步式 `key add` → 迁移客户端 → `key rm`。
- **确认门禁**：非交互环境下执行 `rm` 或 `rotate` 缺少全局 `-y`/`--yes` 时返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）。

### 4. API 来源管理（`source` / `sources`）

- 提供 `source [list|show|templates|add|refresh|rm]` 与薄复数快捷命令 `sources`（等价 `source list`），统一管理 `APISources("custom")`（不含订阅 Key 计划）。
- `list [--search <q>] [--json] [--unredacted]` 使用纯只读解码器读取 `sources.json` 并默认脱敏密钥（来源 `baseUrl` 保留合法 HTTP(S) 路径如 `/v1`/`/…`，同时遮蔽 `userinfo` 并剥离查询与片段）；`show <id> [--json]` 为**严格纯只读快照**，绝不触发上游探测；`templates [--refresh] [--search <q>] [--json]` 浏览或刷新 `models.dev` 可反代模板。
- `add` 支持 `<template-id>` 或 `--url <base-url>`，凭据输入支持 `--api-key-stdin`、`--api-key-env <VAR>` 或交互终端隐藏输入（不强制明文放进命令行参数），提交前完成上游探测并在不破坏 `config.yaml` 注释的前提下写入 `sources.json`；`refresh <id>` 重新探测并热重载。
- `rm <id>` 在非交互环境下缺少 `-y`/`--yes` 时返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）；损坏的 `sources.json` 返回 `CONFIG_READ_FAILED` 且绝不按空列表覆写。

### 5. 账号与订阅登录（`login` / `account` / `accounts`）

- 提供顶层快捷命令 `login <service>` 与 `account [list|show|login|reauth|refresh|rm]`、薄复数快捷命令 `accounts [service]`（等价 `account list [service]`），覆盖全部十家内置订阅（浏览器 OAuth、设备码与 Key 计划）。
- `login <service>` / `account login <service>` 支持 `--site kimi|kimi-ai`、`--no-open`、`--timeout <dur>` 以及 Key 计划的 `--api-key-stdin`/`--api-key-env <VAR>`；交互式设备码登录（`copilot`/`meta`）及设备码账号重授权拒绝 `--json`（`CLI_NON_INTERACTIVE`，退出码 `2`、`outcome: "unchanged"`）以维护 `--json` 输出流纯净。
- `account show <id> [--json] [--unredacted]` 为**严格纯只读快照**，绝不触发上游探测或额度查询。
- `account reauth <id>` 强制执行 `sameAccountStore` 同账号同站点重授权校验（登录到不同账号时不写入，拒绝缺少稳定身份标识的旧版时间戳 Kimi 凭据文件）；`account refresh <id>` 刷新 Key 计划模型目录；`account rm <id>` 删除 OAuth 凭据或 Key 计划记录并在非交互环境下要求 `-y`/`--yes`（否则 `CLI_CONFIRM_REQUIRED`，退出码 `2`、`outcome: "unchanged"`）。

## 规划阶段能力（P2 – P3）

> 以下章节记录 Final v3 已确认但**尚未在当前 P1b PR 中交付**的后续阶段需求，待对应阶段实现时同步提升稳定契约至 `docs/spec.md`。

### P2：插件生命周期与加固远程控制面 `[规划中，依赖 PR #54/#55]`

- **插件命令**：`plugin [list|search|info|review|install|enable|disable|config|update <name>|remove|forget]`（复数 `plugins`）。所有涉及插件 VM 的写操作仅通过本机 Tier 1 IPC 执行；`review` 自动刷新冷目录并输出审批产物；非交互 `install --yes` 必须提供 `--approval-file` 或 `--plugin-version`+`--integrity`+(`--host`|`--no-hosts`)；`config --host` 与 `update <name>` 扩大主机白名单时执行同一审批门禁；P2 CLI 拒绝 `RequiresLocalService == true` 插件；`remove` 保留已登录凭据，`forget` 永久删除。
- **统一插件服务与额度**：插件账号统一纳入 `account`（`plugin:<pkg>/<provider-id>` 与逐操作 `capabilities`）、`login`（`--plugin`、`--input`、`--input-env`、`--code`）与 `usage`（本机实时查询，远程仅返回带新鲜度元数据的缓存快照）。
- **加固远程控制面（Tier 3）**：Server 模式 `/api/v1/*` 在 `AKPROXY_WEB_TOKEN` 为空时一律返回 `403 REMOTE_API_DISABLED` JSON；非回环 `--server` 默认强制 HTTPS（`--allow-insecure-http` 显式放行）；服务端拦截 `/api/v1/plugins/*` 并在解析实体后拒绝所有间接插件变更（`403 CLI_REMOTE_UNSUPPORTED`）；容器内可通过 `docker exec` 经本机 Tier 1 回环管理 `--target plugins` 镜像插件；支持远程回调/设备码登录与 `AKPROXY_PUBLIC_URL` 接入地址对齐。

### P3：本机导入与按需延后项 `[规划中，依赖 PR #45 重构]`

- 仅本机两步式 `import [scan|apply]`（凭据仅在内存中暂存，扫描结果仅输出脱敏标识，绝不覆盖已有身份，远程 `--server` 拒绝）。
- 按需延后：`log -f`、`plugin move|prefer|update --all`、桌面纯 UI 偏好（`theme`/`sound`/`pacing`/`update.*`）、`app open|quit`、`usage wait`。

## 验收

### P0a 验收（已交付回归门禁）

1. **自动安装与 Windows 原子升级**：应用每次启动自动自检并同步 `<实例名>` 至用户 PATH（正式版版本一致保留，不一致或开发版覆盖），设置页无开关，保存其他偏好不改变旧版 `app.json` 的 `cliEnabled` 原值，安装失败弹出错误 toast。保留 `~/.local/bin/.<实例名>-cli` 纯文本标记兼容卸载。Windows 在运行中 `akproxy.exe` 占用目标文件时仍可完成替换，且提升失败时自动从 `.old` 回滚恢复原命令。
2. **裸版本输出与快路径**：`<实例名> --version` 与 `-v` 严格输出裸 `<Version>\n`；`-h`/`--help`、`-v`/`--version` 在缺少 `HOME`/`XDG_CONFIG_HOME` 时仍成功返回且零磁盘写入；`--verbose` 不占用 `-v`。
3. **流分离、退出码与双语错误信封**：标志解析错误、提示与报错仅写 `stderr`，绝不污染 `stdout`；全命令树传入未知参数均返回退出码 `2`、输出本地化未改动提示且零磁盘写入；`--json` 失败时 `stdout` 为空、`stderr` 为合法 JSON 错误信封且携带诚实 `outcome`；`--lang en` 下渲染的 `message`/`hint` 不含未翻译中文字符；输出中外部不可信文本的 ANSI/OSC 等控制序列被剥离。
4. **启动器预拆分与环境清理**：`claude`、`codex`、`opencode`、`pi` 无需 `cli.json` 即可实时拉取模型并按既有方式非破坏性注入原生模型列表；动词前支持合法根参数（含 `--config-dir`、`--port`、`--client-key`、`--lang`、`--verbose`），拒绝 `--json claude`（退出码 `2`、`outcome: "unchanged"`），`--config-dir claude ...` 不误判为启动器；`claude --help` 透传给子进程，`-h claude` 与 `help claude` 显示 akproxy 帮助；启动子进程前清除 `AKPROXY_WEB_TOKEN` 等管理令牌。
5. **`model` 交互与脚本化管理**：无参数 `model` 在 TTY 下使用 `gum filter` 模糊搜索并更新 `cli.json`（取消不改），非 TTY 返回 `CLI_NON_INTERACTIVE`（退出码 `2`），多余未知位置参数返回 `CLI_USAGE_ERROR`（退出码 `2`）；`model get` 离线读取已保存模型，`model get --effective` 实时解析生效模型；`model set <id>` 校验实时列表（`--force` 允许离线写入）；`model clear` 离线清除；均支持 `--json`。
6. **`usage` 纯只读与偏好对齐**：对含遗留 v1 `sources.json` 的只读目录运行 `usage [服务] [--json] [--unredacted]` 产生零磁盘写入；`--json` 保持顶层 `[]SubscriptionUsageEntry` 数组向后兼容；人类输出遵循 `app.json` 的百分比、重置时间与 `livestream` 直播打码偏好（`--unredacted` 可覆盖），且不受桌面后台轮询关闭影响。
7. **实例隔离与 Server 二进制分发**：以 `akproxy-dev` 实例名构建时，帮助文本、命令名、安装路径与默认端口（`18317`）全部同步隔离；Server 二进制保持 `--device-login` 优先分发，无参数运行 Server 模式，带其他 CLI 参数直接执行并返回对应退出码。

### P0b 验收（已交付回归门禁）

1. **只读零写入与未初始化容错**：对未初始化目录与含遗留 v1 `sources.json` 的只读目录运行 `status`、`doctor`、`setting validate`、`agent list`/`agents`、`connect`、`env` 均产生零磁盘写入；全命令树（覆盖全部 P0b 新增命令及别名）传入未知参数或非法参数值均返回退出码 `2`、输出本地化未改动提示且零磁盘写入。
2. **`models` 与 `agent [list|inspect]` / `agents`**：`models [--filter <glob>] [--json]` 实时拉取 `/v1/models`，按完整模型 ID 字符串匹配（将 `openai/gpt-4o` 中的 `/` 视为普通字符）并在发起网络请求前拒绝非法 glob（退出码 `2`）；`agent`/`agent list`/`agents` 纯离线检测四个 Coding Agent；`agent inspect <agent> [--model] [--reveal] [--json]` 完整展示模型/代理/密钥解析来源与虚拟配置摘要，默认脱敏密钥、仅 `--reveal` 暴露明文，且绝不改写用户原生配置或残留临时目录。
3. **`status` 与 `doctor` 诊断语义**：`status [--json]` 准确报告 `initialized`、`backendMode`、`capabilities`、已绑定/已保存/对外公开地址及实体计数；`doctor [--json] [--unredacted|--accounts] [--offline]` 默认脱敏账号、密钥、出站代理凭据与路径用户名，`--offline` 零网络请求，退出码严格区分 `0`（通过或仅告警）、`1`（发现异常项；`--json` 下向 `stdout` 输出 `DoctorDTO` 且 `stderr` 为空）、`2`（无法检测或用法错误；`--json` 下向 `stderr` 输出错误信封且 `stdout` 为空）。
4. **`connect` 与安全 `env` 导出**：`connect [--client-key] [--reveal] [--curl] [--json]` 与 `env [--client-key] [--reveal] [--shell sh|fish|pwsh|dotenv] [--format openai|anthropic|all] [--json]` 离线工作并遵循 `AKPROXY_PUBLIC_URL`；`env` 中 `sh`/`fish`/`pwsh` 输出可求值导出语句，`dotenv` 输出 `.env` 格式 `KEY=VALUE` 赋值（正确转义 `\\`、`\"`、`\$`、`` \` ``、`\n`、`\r`），拒绝含原始控制字符的密钥，且未传 `--reveal` 时 `stdout` 仅输出 `*_BASE_URL` 变量，绝不输出任何遮罩占位密钥（人类模式经 `stderr` 提示，`--json` 模式省略明文密钥且不向 `stderr` 输出散文告警）。
5. **`healthcheck` 与快路径隔离**：`healthcheck` 显式提供 `--url`、`--port` 或 `--admin` 时不调用 `UserConfigDir` 且零磁盘访问；默认探测 `/healthz`，`--admin` 探测 `/health`（与 `--port` 组合时以 `--port` 覆盖管理端口，否则采用 `WAILS_SERVER_HOST`/`127.0.0.1` 与 `WAILS_SERVER_PORT`/`8080`）；`--wait --timeout` 按期轮询并响应中断（`130`）；回环直连禁代理禁重定向；退出码严格区分 `0`/`1`/`2`（`--json` 下退出码 `1` 输出 `HealthcheckDTO` 至 `stdout` 且 `stderr` 为空，退出码 `2` 或 `130` 输出错误信封至 `stderr` 且 `stdout` 为空）。
6. **`setting validate`、`version`、`completion` 与实例/双语门禁**：`setting validate [--json]`（`settings`/`config` 别名）纯只读校验全部配置文件，对未初始化自定义 `--config-dir` 直接在报告中指出缺失 `config.yaml` 并返回退出码 `1`（`--json` 下输出 `SettingsValidateDTO` 至 `stdout` 且 `stderr` 为空；无法解析配置目录或用法错误返回退出码 `2` 且向 `stderr` 输出错误信封）；`version [--json]` 与 `completion <bash|zsh|fish|powershell>`（`completions` 别名）走快路径不依赖 `HOME`/`XDG_CONFIG_HOME` 且零磁盘写入；`-v`/`--version` 维持裸 `<Version>\n`；以 `akproxy-dev` 构建时 `version`、`status`、`completion` 与文案同步隔离至 `akproxy-dev` 与默认端口 `18317`；`--lang en` 零未翻译中文泄漏，新增代码全部通过 `internal/cli` AST 守卫。

### P1a 验收（已交付回归门禁）

1. **宿主独占锁与 `profile.json` 迁移**：桌面、`akproxy-server` 与 `akproxy serve` 在初始化前取得 `.akproxy.lock` 并持续持有至退出，写入 `profile.json`（`{"ownershipProtocol": 1}`）；并发取锁失败且 `runtime.json` 不可达时返回 `CLI_DAEMON_CONFLICT`（`outcome: "unchanged"`）不降级直写。
2. **`init` 与有效配置判定**：空目录（如 Docker 空挂载卷）判定为未初始化，`init [--host <ip>] [--json]` 显式创建有效配置并写入 `ownershipProtocol: 1`；对已初始化有效配置幂等，对损坏配置返回 `CONFIG_READ_FAILED` 拒绝覆写；`init --migrate-lock` 为遗留无锁有效配置完成一次性迁移且不提供 `--force-offline`。
3. **`runtime.json` 与 Tier 1 控制面安全边界**：`runtime.json` 仅含不可变元数据，创建瞬间具备仅属主可读写权限（Unix `0600` / Windows `CreateFile` 显式属主 DACL，不递归修改父目录 ACL），退出时经 `mine()` 校验 `{pid, startedAt, host}` 后才删除；`/_akproxy/v1/*` 仅监听 `127.0.0.1:0`，校验回环 `Host`，拒绝 `Origin`/`Referer`/`Sec-Fetch-*` 头（`403`），常时校验 Bearer token（`401`），携带 `X-Akproxy-Control-Version: 1`（缺失或 `404` 报 `CLI_STALE_DAEMON`）；CLI 客户端强制 `Proxy: nil` 与禁止重定向。
4. **`localIPCBackend` 无缝发现**：运行中宿主存在时，`status`、`doctor`、`models`、`agent inspect`、启动器、`connect` 与 `env` 自动经 `localIPCBackend` 获取 Tier 1 实时地址与状态（通配监听地址改写为 `127.0.0.1`），无运行中宿主时安全回退本机只读/探测实现。
5. **`serve` 排空与生命周期命令**：`serve [--init] [--host] [--port] [--public-url] [--drain <dur>]` 在自定义未初始化目录且无 `--init` 时以 `CONFIG_NOT_INITIALIZED`（退出码 `2`）拒绝；`--public-url` 复用 `desktop.ParsePublicURL` 且错误不回显原始输入；收到 `SIGTERM` 立即将 `/healthz` 切为 `503` 并按 `--drain`/`AKPROXY_DRAIN`（默认 `7s`，无隐藏环境推断）排空退出。`start [--wait --timeout]` 在无宿主时报 `SERVICE_NOT_RUNNING`；`stop` 在非交互缺少 `-y`/`--yes` 时报 `CLI_CONFIRM_REQUIRED`（退出码 `2`，`outcome: "unchanged"`）；`restart [--wait --timeout]` 与 `port-fix` 经 Tier 1 生效；`log [--path] [-n <lines>]`（复数 `logs`）纯离线读取并经 `termsafe` 净化。

### P1b 验收（当前 PR 门禁）

1. **离线写门禁与 Tier 1 路由**：未迁移旧配置（`ownershipProtocol < 1`）执行任意 P1b 离线写操作均返回 `CLI_MIGRATION_REQUIRED`（退出码 `2`、`outcome: "unchanged"`、零写入）；未初始化自定义 `--config-dir` 返回 `CONFIG_NOT_INITIALIZED`（退出码 `2`、`outcome: "unchanged"`）；默认目录仅在参数校验通过后自动初始化；运行中宿主存在时全部 P1b CRUD 与设置变更经 Tier 1 `/_akproxy/v1/*` 执行并携带诚实 `outcome`。
2. **规范 9 键设置与多键写入**：`setting`/`settings`/`config` 的 `list`/`get`/`set`/`reset`/`validate` 准确覆盖全部 9 个规范键并脱敏 `service.proxy-url` 凭据；多键 `set k1=v1 k2=v2` 先联合校验（非法键/值零写入、`outcome: "unchanged"`），每存储文件至多一写、运行中宿主至多一次监听重启，并在重启失败或部分成功时诚实返回 `persisted`/`partial`。
3. **`key` / `keys` 稳定引用与零停机轮换**：`key list`/`keys` 默认脱敏（仅 `--reveal` 输出明文）；`key add` 支持 `--value-stdin`/`--value-env` 与 `--label`；`label`/`rotate`/`rm` 强制要求稳定 `sha256` 前缀（`>=6` 位十六进制）或唯一标签并拒绝歧义或易变序号；守住至少一把客户端密钥不变量；非交互 `rm`/`rotate` 缺 `-y`/`--yes` 返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）；写入保留 `config.yaml` 注释。
4. **`source` / `sources`**：`source` 仅管理 `APISources("custom")`；`source show` 纯只读零探测；`source add` 支持 `--api-key-stdin`/`--api-key-env`/隐藏 TTY 并保留 `config.yaml` 注释；损坏 `sources.json` 拒覆写；非交互 `rm` 缺 `-y`/`--yes` 返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）。
5. **`login` / `account` / `accounts`**：覆盖十家内置订阅的浏览器 OAuth、设备码与 Key 计划，支持 `--site kimi|kimi-ai`、`--no-open`、`--timeout` 与 `--api-key-stdin`/`--api-key-env`；`account show` 纯只读零探测；`reauth` 执行 `sameAccountStore` 校验并拒绝缺少稳定 ID 的旧版时间戳 Kimi 文件；非交互 `rm` 缺 `-y`/`--yes` 返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）。

### P2 – P3 验收（规划阶段门禁）

- **`[P2]` 插件审批与远程边界**：`plugin review` 冷目录自动刷新；非交互 `plugin install --yes` 未绑定审阅产物或扩展权限未重新确认均被拒绝；P2 拒绝 `RequiresLocalService` 插件；Server 无 `AKPROXY_WEB_TOKEN` 时 `/api/v1/*` 返回 `403 REMOTE_API_DISABLED` JSON；非回环 `--server` 默认拒绝明文 HTTP；远程拒绝直接及间接插件变更且远程 `usage` 仅返回插件缓存快照；`--target plugins` 容器内 `docker exec` 走本机 Tier 1 回环成功。
- **`[P3]` 本机导入**：`import scan` 仅输出脱敏标识，跳过 Gemini CLI，不覆盖已有凭据，远程 `--server` 拒绝。
