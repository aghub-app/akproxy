# Specification

## Product scope

akproxy 提供本机桌面窗口和单用户自部署的 Server 模式。它保管自己的一份 CLIProxyAPI 配置，用表单编辑这份配置，并启动、停止或重启内嵌的 HTTP 服务。应用里没有原始配置编辑器。产品要求见 `docs/prd/local-proxy.md`。

Out of scope until explicitly specified: anything not yet accepted in a PRD.

## Terminology

- **Feature 质问**: the mandatory product-then-technical clarification loop driven by `$feature-dev` before implementation.
- **PRD**: a product requirements document under `docs/prd/` describing problem, users, goals, non-goals, flows, failure behavior, and acceptance criteria.
- **ADR**: an architecture decision record under `docs/adr/` capturing one material technical choice, alternatives, and consequences.
- **Spec**: this file — the single source of truth for shared terminology, observable contracts, and system-wide invariants.
- **服务**: 本应用启动的 HTTP 代理进程内服务。
- **上游**: Codex、Grok、Claude、Gemini、Kimi、Devin、Meta、GitHub Copilot、OpenCode Go、Command Code Goat，以及从模板或手动添加的 API 来源。前十家称为「订阅」，按服务管理账号。
- **客户端密钥**: 调用本服务的调用方凭证。它不是上游账号的密钥。
- **监听配置**: host、端口和 TLS。
- **已绑定的监听**: 当前这次成功启动实际在听的 host、端口和 TLS。
- **热重载**: 服务运行期间，监听配置以外的已保存变更无需重启即可生效。
- **需要重新授权**: 运行中的 SDK 将某账号判为 `unauthorized` 或 `invalid_grant` 的认证错误。
- **界面语言**: 应用自有文案的简体中文或英语呈现，不改变配置值及上游返回内容。
- **应用实例名**: 构建期确定的应用与命令行标识（正式版为 `akproxy`，开发隔离构建为 `akproxy-dev`），统一决定用户配置根目录、容器数据根目录、用户 PATH 中的安装名与默认代理端口（`8317` 或 `18317`）。
- **变更结果（`outcome`）**: 命令行结构化失败信封中声明副作用状态的字段，仅取 `unchanged`、`persisted`、`applied`、`partial` 或 `unknown`。

## Observable contracts

- 应用自有界面文案在简体中文和英语下均有对应文本，包括启动失败、重试和辅助技术标签。两种语言的命名占位符集合一致。服务名、厂商原始套餐名和外部诊断不随界面语言改写。

### 自部署

- 构建信息的 mode 为 `desktop` 或 `server`。下文的本机窗口、托盘、CLI 安装、Agent 检测、桌面登录与更新约定仅适用于桌面；Server 的「接入」首次默认 API，终端只作命令参考，「关于」显示 Server 和版本，外链在用户浏览器新标签页打开。通用偏好和代理数据规则共用。Server 二进制无参数时运行 Server 模式，优先保留内部 `--device-login` 参数分发，传入其余参数时直接进入命令行入口执行并返回对应退出码。
- 管理面默认 localhost:8080，可用 WAILS_SERVER_HOST 和 WAILS_SERVER_PORT 修改，AKPROXY_WEB_ORIGINS 追加逗号分隔的可信来源。非回环监听必须设置 AKPROXY_WEB_TOKEN 或显式 AKPROXY_WEB_NO_AUTH=1。配置口令后始终要求页面和管理调用使用 HTTP Basic 密码，用户名任意。/health 匿名返回 `{"status":"ok"}`。事件广播不含凭据、授权链接或验证码。代理单独使用客户端密钥，容器首次按 AKPROXY_HOST 初始化监听，数据位于 /data 下。
- Server 的接入地址、示例与 API 文档优先使用 `AKPROXY_PUBLIC_URL` 指定的 HTTP(S) 对外根地址（可带路径，末尾 `/v1` 视作版本后缀）。未设置时沿用实际代理地址，监听全部接口时仅替换为管理页主机名。该变量不改变实际监听和内部调用，桌面端忽略它。
- Server 的订阅登录在用户浏览器完成。两家 Key 订阅不变，Meta、Copilot、Grok、Kimi 两站及 Codex 使用设备码，Codex 取码不可用时和 Claude、Gemini、Devin 一样粘贴完整本机回调。误贴可修正，失效可重新生成，取消和过期释放登录槽，重新授权仅可更新原站点的原账号。见 `docs/prd/docker-server-mode.md` 和 `docs/adr/wails-server-mode.md`。

### 订阅标识与顺序

订阅以稳定的服务 ID 分组。多个登录站点或历史提供商标识可以属于同一服务，但重新授权必须回到原站点和原账号。命令行筛选忽略大小写及首尾空白；别名不得跨服务。界面、托盘和命令行的服务顺序一致，额度查询跳过不支持的服务，单项失败不改变其他项的结果或顺序。订阅详情可离线读取，不触发额度或模型刷新。

### 桌面页面布局

- 顶栏已标明当前位置时，正文不重复显示页面名。运行中的首页保留可访问名称。详情弹窗和居中空状态保留各自的标题。
- 订阅和 API 来源的工具栏与卡片左缘对齐。单行页首后的正文起点一致。相同用途的标题、控件和反馈保持一致，长名称不遮挡操作。
- 取消左侧边栏与页内分割线，仅在顶栏下沿保留一道细分割线；顶栏采用左中右对称布局：左 `akproxy`、中居中横排「接入」「订阅」「API 来源」「插件」「设置」五个主导航项（Server 隐藏插件）、右单一服务启停按钮，下方居中展示主内容区，页内依靠留白、对齐与选中底色划分层级。账号按实际数量展示，不以占位卡或统计填充。
- 单一空状态在可用区域水平居中、整体略高于中线。API 来源空状态以「接入 API」引导添加。相同用途的标题、字段和操作跨页面、弹窗及主题保持同一尺度，键盘焦点可辨。

### 界面状态动效

- 首页主要状态、新增账号卡片、两项自定义设置字段，以及更新浮窗的阶段说明可以用短暂动效提示状态变化；相同状态的后台刷新不得重播。
- 顶层页面切换时顶栏保持静止，主内容区短暂淡入淡出。打开和关闭订阅、API 来源或已安装插件的详情弹窗时，衔接所选卡片、图标与标题。快速连续操作不得阻塞交互或残留转场状态，不支持的环境即时切换。
- 动效不延迟操作。隐藏中的设置字段立即不可操作或聚焦。系统要求减少动态效果时（含运行中切换），不移动或缩放内容，也不播放图标位移动效，仅保留简短淡入或即时切换。详见 `docs/prd/interface-state-motion.md` 和 `docs/adr/interface-state-motion.md`。

### Documentation harness

- New product behavior is defined in `docs/prd/` before feature code lands.
- Material technical choices are recorded in `docs/adr/` before or with the code that depends on them.
- Stable, implementation-independent rules merge into this `docs/spec.md`.
- Feature work that changes terminology, contracts, invariants, or failure behavior updates this file in the same change set.
- Agents must not implement feature code during 质问; the accepted PRD/ADR/spec set is the source of truth for implementation.

### 本地代理

- 默认入口为 `/`「接入」。无上游登录账号或非空上游 API key 时展示「添加订阅」和「接入 API」两个入口。存在任意上游凭据且服务运行中时，直接呈现从上到下线性阅读的 API 接入文档（无重复二级分段）；服务随应用普通启动自动运行，更新重启除外，仅在启动中或启动失败时显示对应状态与重试。客户端密钥不算上游凭据。
- 「接入」页（`/`）在服务运行中时采用与「设置」一致的居中标签栏按场景组织为「终端」「API」两个持久化标签（首次默认 `终端`，所有标签选择经 `localStorage` 记忆、切页或重启后自动恢复）：「终端」含「用 Coding Agent 启动」（明示仅对当次启动生效、不改原有配置，自动检测本机已安装的 Claude Code / Codex / OpenCode / Pi：已装 4 个展示完整 2×2 面板，已装 1–3 个仅展示已安装项并在面板底栏轻提示「同样支持 …」与「显示全部」，0 个时提示未检测到已安装的 Coding Agent 并提供「查看命令」展开）与「常用命令」（与上方同构的双列命令面板，包含 `akproxy model` 切换默认模型与 `akproxy usage` 查看各订阅实时额度）；「API」提供带 `/v1` 的 `Base URL`、`API Key`（明示兼容 OpenAI 与 Anthropic 两种格式、多密钥切换、默认八点遮挡并同步联动显隐、复制真实密钥）与 `.env`/`Python`/`Node.js`/`AI SDK`/`xsAI`/`LiteLLM`/`cURL` 代码示例，并在「代码示例」节头右侧提供「API 文档 ↗」在系统浏览器打开本机代理挂载的交互式 OpenAPI 3.1 页面（`/docs` 与 `/openapi.json`）。模型读取失败时使用明确占位符，不自动启动服务。详见 `docs/prd/home.md`。
- 桌面应用的「界面音效」在设置 → 通用中控制，默认关闭，改动立即生效、重启保持；开启后采用原创纯 Web Audio 分层音效体系，复制按钮点击本身不叠音，写入剪贴板成功时播放轻短的专属复制反馈音，并保留可见反馈。
- 主窗口固定为 1120×760，不支持拖动调整大小、最大化或进入全屏；仍可移动、最小化和关闭。关闭主窗口（红叉或 `⌘W`）默认隐藏窗口并常驻系统状态栏后台运行，不中断代理服务；点击 Dock 图标或状态栏「打开主窗口」仅重新显示主窗口；点击状态栏「退出」或 `⌘Q` 才真正停止代理并退出进程。
- 系统状态栏常驻原生单色模板图标（自动适配浅/深色菜单栏，停止时轻微降淡、运行中满明度，不在菜单栏堆叠文字）。点击图标在下方弹出紧凑无边框悬浮面板（失焦、按 Esc 或再次点击图标自动收起），展示当前代理状态/地址与一键启停开关、已接入订阅的实时额度进度条与原地刷新按钮（复用「通用」语言、明暗、直播打码与额度显示偏好），以及底部浅底分隔栏的「打开主窗口」与「退出」。详见 `docs/prd/system-tray.md` 和 `docs/adr/system-tray.md`。
- Windows 桌面端读取系统代理、检查已安装的 CLI 版本和检查更新时不弹出终端窗口。用户在终端主动运行的 CLI 和 Agent 保留交互能力。
- macOS 主窗口的原生标题栏可拖动，保留系统窗口按钮，隐藏标题文字。窗口顶部仅在导航栏左侧显示 akproxy，系统中的窗口名称仍为 akproxy。

- 顶栏下沿带一道细分割线，左侧为 `akproxy`，中间居中横排「接入」「订阅」「API 来源」「插件」「设置」五项（Server 隐藏插件）（无左侧边栏），右侧为单一启停按钮（服务随应用默认自动启动，常态为轻量「停止」按钮，手动停止后切换为「启动」，启动失败时下方提示原因）；不再提供「固定到侧栏」功能。`/subscriptions/add` 打开订阅页的添加弹窗，`/openai` 转到 `/custom`，`/service` 和 `/yaml` 转到 `/settings`。没有原始配置编辑页。
- 桌面端订阅账号、API 来源和已安装插件详情在窗口内垂直居中，双栏高 576 px，紧凑单栏高 368 px。窗口较矮时上下各留 16 px，长内容在弹窗内滚动。
- 「订阅」（`/subscriptions`）取消各品牌二级详情页，直接以两列卡片平铺展示所有已接入的订阅账号（含品牌图标、脱敏账号标识、服务名与套餐、额度窗口与独立操作），未接入任何订阅时展示居中空状态；页首左侧提供「添加订阅」按钮（有额度账号时同栏提供「刷新额度」），通过两步弹窗选择十家支持的订阅服务完成浏览器登录、设备码授权或 API Key 绑定。点击任意订阅卡片打开与 API 来源一致的无嵌套边框左右双栏详情弹窗（左栏账号/套餐/状态/完整额度与快捷操作，右栏可用模型清单与点击复制模型 ID）。顶栏「订阅」在任意订阅账号需重新授权时显示红色提醒，旧品牌路径重定向至 `/subscriptions`。
- 服务随应用启动自动运行，同时可通过顶栏右侧按钮手动停止或启动；修改监听配置后服务自动平滑重启生效，其他已写入配置在运行中热重载。环境变量 `AKPROXY_PORT`（1–65535）优先级高于配置文件端口，仅覆盖当前进程实际绑定和展示的监听端口，不修改已保存的配置文件。
- 设置在可以写入时立即写入。自定义监听地址和出站代理须在紧凑浮层中点击保存或按回车提交，草稿不随其他设置写入。没有整页保存按钮或离开拦截。启动、停止和重启只使用已经写入的配置。
- 出站代理只有跟随系统和自定义。已保存的 `proxy-url` 为空时跟随系统，无代理时直连。非空时使用自定义 HTTP、HTTPS、SOCKS5 或 SOCKS5H 地址。切回跟随系统立即清空并保存。解析到的系统地址不回写用户配置。登录、令牌续期、上游转发、额度、探测、模型目录与应用更新共用此设置，回环调用直连。仅改变出站代理无需重启。
- 成功写入的配置至少包含一把客户端密钥，且账号目录是应用自己的账号目录。违反任一条的写入不改文件，也不改变正在运行的服务。客户端密钥的名称与创建时间按密钥哈希存于应用数据目录的 `client_keys.json`（不向 `config.yaml` 写入扩展字段，也不重复存明文密钥；无历史记录时不伪造时间，删除密钥时清理对应记录）。
- `config.yaml` 管理服务与手写上游，`sources.json` 管理 Key 订阅与 API 来源，`auths/` 管理登录账号。运行配置是临时派生结果。来源操作不改写用户 YAML，已确认的旧来源副本不重复生效。仅有受管来源也算有上游凭据。修改设置、登录或删除账号不得清空其他来源。损坏的来源文件不得按空列表覆盖。
- 写入不得删除该页不编辑的已有配置。Codex、Grok、Claude、Gemini、Kimi、Devin、Meta、GitHub Copilot 没有上游 API key 表单。OpenCode Go、Command Code Goat 与 API 来源页仅管理自身添加的条目，保存设置时保留手写的原生上游密钥、OpenAI 兼容项及其附加字段。
- 监听配置只在启动或重启成功后成为已绑定监听。其他已写入配置在服务运行中热重载。
- 浏览器登录写入应用自己的账号目录。界面不展示令牌。登录或重新授权成功后，主窗口会显示并成为当前窗口，包括它被最小化或挡在其他窗口后面的情况；这次成功会刷新对应页面的账号列表和额度。失败或取消不改变窗口层级。详见 `docs/prd/local-proxy.md` 和 `docs/adr/login-success-window.md`。
- Meta 和 GitHub Copilot 登录与重新授权先在应用弹窗显示验证码并自动复制；弹窗保留手动复制及用户主动打开系统浏览器的链接。取消、超时或失败不保存账号；成功后沿用其他上游的账号和窗口行为。详见 `docs/prd/meta-oauth.md` 和 `docs/prd/copilot-oauth.md`。
- 服务运行时，账号列表按 SDK 实时认证状态为需要重新授权的账号显示红色提醒和对应卡片的重新授权操作。重新授权仅能更新被选中的同一账号；登录到不同账号时不写入。服务未运行时不显示历史提醒。其他 SDK 错误或额度读取失败不等于需要重新授权。详见 `docs/prd/account-reauthorization.md` 和 `docs/adr/account-auth-status.md`。
- 订阅或 API 来源读取失败时显示错误与重试，不能判为空列表。API 来源超过六条时可按名称、模板 ID、域名和脱敏密钥尾号搜索。
- API 来源卡片可打开只读详情，按所选记录展示上游地址、脱敏 Key、最近更新时间及模型清单。打开详情即展示本地快照，只有主动刷新时才探测上游。地址不得暴露凭据或查询参数，文档入口仅指向已校验的官方地址。卡片操作独立，关闭详情后焦点返回原卡片。键盘切换来源和从详情返回时，吸顶工具栏不得遮挡焦点框。
- OpenCode Go 与 Command Code Goat 使用 `https://models.dev/api.json` 的本地缓存与定期/按需更新机制同步模型能力与端点，网络失败时回退本地缓存不阻断启动和代理运行；添加弹窗仅含 API Key 输入框与分步获取指引，提交时校验 Key 可用性。API 来源页提供「从模板添加」与「手动添加」两个入口（空状态上下排列）：「从模板添加」展示从 `models.dev` 过滤后的可反代且不与订阅重复的提供商模板（支持即时搜索与热门置顶），选中模板后只填 API Key，提交与刷新均优先探测 `/v1/models`（401/403 或主机不可达时拒绝），上游不支持 `/models` 时回退 `models.dev` 目录注册；「手动添加」仅含 `API Key` 与 `Base URL`，自动防呆规范化地址并并发探测 OpenAI 与 Anthropic（`/v1/messages`）格式，探测不到模型时拒绝添加，成功后按原模型名注册并热重载生效。三页卡片均不展示明文 Key、无编辑表单，支持刷新或重新探测模型、确认删除。详见 `docs/prd/api-key-sources.md` 和 `docs/adr/models-dev-and-api-sources.md`。
- 已登录 Codex 与 Claude 账号在运行时自动基于 `models.dev` 对应目录（`openai` / `anthropic`）的本地缓存与后台定期/手动刷新，增量补充 CLIProxyAPI 尚未内置的活跃文本对话模型（统一按 `models.dev` 元数据放行：跳过 `status == "deprecated"` 条目，若提供 `outputModalities` 则要求包含 `"text"`，并仅排除 `embedding`、`embed`、`whisper`、`tts`、`transcribe`、`realtime`、`audio`、`image`、`dall-e`、`dalle`、`sora`、`video`、`moderation` 等非对话模态模型，不依赖硬编码前缀或版本号白名单；且不向第三方 Anthropic 兼容 API Key 源注入官方模型）；CLIProxyAPI 已内置的既有模型及其元数据（thinking 等级、套餐分级、上下文与输出上限、cloaking/baseline 规则等）严格保留不被覆盖；网络失败时回退本地缓存，不影响既有模型与代理转发。详见 `docs/adr/codex-models-dev-sync.md`。
- Codex、Claude、Grok、Gemini、Kimi、Devin、Meta、GitHub Copilot、OpenCode Go、Command Code Goat 全部十家订阅账号卡片均显示该账号的套餐名（有数据时）和厂商会话额度百分比窗口：Codex 按 ChatGPT 返回的周期显示 5 小时、每周或每月窗口，Claude 来自 Anthropic 的 5 小时、每周，以及有数据时的每周 Opus 和每周 Sonnet，Grok 来自 xAI 的周窗口，Gemini 来自 Antigravity 的 Gemini 池与非 Gemini 池的 5 小时和每周窗口，Kimi 的中国站和国际站来自 Coding Plan 的 5 小时、每周和有数据时的每月窗口，没有可用窗口时套餐名显示为「免费版」，其下说明没有 5 小时和每周额度，Devin 来自 GetUserStatus 的每日和每周窗口，Meta 来自 Muse 订阅接口的滚动和每周窗口，GitHub Copilot 通过保存的 GitHub OAuth 令牌查询 `api.github.com/copilot_internal/user` 展示套餐名、高级请求 / Chat / 代码补全月度窗口及超额或按量已用积分，OpenCode Go 来自用量接口的 5 小时滚动、每周和每月窗口，Command Code Goat 来自计费与订阅接口的 5 小时、每周窗口、套餐名及明确返回的积分余额。卡片标题空间不足时可省略账号邮箱或用户名，套餐名须完整显示。额度读取用该账号自己的登录令牌或 API Key，凭据不出现在界面上。读取失败只影响这一张卡片。开发构建和生产构建均不注入示例数据。设置 → 通用的「额度显示」开关关闭后停止额度读取与刷新、隐藏「刷新额度」按钮；开关默认开，改动立即生效，重启后保持。详见 `docs/prd/provider-usage.md`、`docs/adr/provider-usage.md`、`docs/adr/gemini-quota.md`、`docs/adr/kimi-quota.md`、`docs/prd/copilot-oauth.md` 和 `docs/prd/api-key-sources.md`。
- 后端所有面向用户的错误在产生点直接构造统一结构化错误码（`AppError`）跨 Wails 边界（含 `Status.errorDetail`、`UpdatePrefsStatus.lastError`、`AccountUsage.errorDetail` 与 `CLIStatus.errorDetail`）传递，前端按生成枚举做编译期穷尽映射并结合界面语言翻译为可读文案，不得依赖后端中文子串匹配或静默透出未翻中文；所有错误展示面（toast、页面状态、顶栏提醒、订阅/托盘额度、更新浮窗与错误兜底页）采用统一渐进式披露：默认仅展示可读文案，存在脱敏后的底层诊断细节时可展开查看并一键复制原始报错（toast 展开期间暂停自动消失）。同一查询连续失败期间只提示一次，成功后再次失败可以重新提示。服务意外退出时用 toast 报告原因。对于可自动修复的错误（如端口占用 `PORT_IN_USE`），toast 与状态提示直接提供一键修复按钮（如「换个可用端口」自动切换端口并启动）；弹窗表单校验错误就地内联显示、不重复弹出 toast。渲染层配置全局 `ErrorBoundary` 与路由错误兜底页，发生未捕获界面异常时可「重新加载」或「返回接入」，避免白屏。详见 `docs/adr/error-types.md`。
- 应用进程结束时，服务不再监听。
- 额度偏好升级时补齐缺失的默认值，保留明确的用户选择。缺失额度数据不得显示为零用量或额度耗尽；无可用窗口时按平台约定显示无窗口或读取失败。
- 账号用量卡片默认显示厂商明确返回的额外额度与重置次数，接近限额时温和提示节奏。缺失附加指标不显示假零值。设置的「通用」页精简为额度显示开关、已用/剩余百分比、倒计时/具体时间三项；关闭额度显示时子选项禁用并保留原值，偏好即时生效、重启保持。详见 `docs/prd/provider-usage.md`。
- 额度显示开启时，有已保存账号的 Codex、Claude、Grok、Gemini、Kimi、Devin、Meta、GitHub Copilot、OpenCode Go、Command Code Goat 额度在应用运行期间独立于页面导航定期读取；切换页面立即显示已读到的结果，首次请求未完成时才显示读取状态。关闭开关后停止后台额度请求。
- 设置页精简为「服务」「密钥」「通用」「关于」四个居中对齐标签（监听与高级合并至「服务」，外观与用量合并至「通用」，移除「命令行」标签）。通用页的语言可选跟随系统、简体中文、英语；外观可选跟随系统、浅色、深色；两项默认跟随系统、立即生效、重启保持。系统语言不受支持时回退简体中文。只翻译应用自有文案。通用页的直播模式默认关闭；打开后账号卡片、API 来源卡片与详情、删除确认中的邮箱显示为固定打码，API 来源的 Key 前后缀也会隐藏，不改账号数据。同一页的「界面音效」默认关闭，开启后播放分层交互与复制成功反馈音。详情见 `docs/prd/language-appearance.md`。

### 命令行

- 命令行程序与桌面构建共享构建期应用实例名与默认端口（正式版 `akproxy` / `8317`，开发隔离构建 `akproxy-dev` / `18317`）；命令名、帮助与错误提示、补全脚本名称、用户配置根目录（含独立配置、账号和插件）、容器数据根目录（`/data/<实例名>`）以及用户 PATH 中的安装名（`~/.local/bin/<实例名>`，Windows 带 `.exe`）均由此派生。
- 随附的命令行程序作为基础能力始终默认装进当前用户的 PATH，不请求管理员权限，设置页不提供开关。桌面应用每次启动比对已安装命令的 `--version` 输出与当前应用版本；一致则保留，对不上就替换，开发版本每次启动都覆盖安装。安装标记文件（`~/.local/bin/.<实例名>-cli`）维持纯文本目标路径格式以兼容卸载。Windows 替换经安装锁、同目录唯一暂存与 `.old` 原子轮换执行，支持运行中升级并在提升失败时自动回滚恢复原命令；安装失败时 toast 报错。详见 `docs/prd/cli.md`、`docs/adr/cli-path-install.md` 和 `docs/adr/cli-architecture.md`。
- 命令行严格分离输出流：`stdout` 仅输出命令结果数据，`stderr` 仅输出错误、交互提示与人类模式诊断；`--json` 模式下禁止交互提问与散文告警，除 `usage --json` 严格保留既有顶层 `[]SubscriptionUsageEntry` 数组向后兼容外，其余命令均输出独立于前端 Wails 绑定的 CLI 结构化 JSON。退出码语义固定为：`0` 成功或目标健康（含 `doctor` 无故障项），`1` 运行时/领域/网络错误（含 `doctor` 发现异常、`healthcheck` 不健康/超时或 `setting validate` 存在无效/缺失必需配置），`2` 用法错误、未知或冲突参数、非交互受限、需已初始化配置的操作命令遇到未初始化自定义目录等调用前拦截（含 `doctor` 或 `setting validate` 无法解析目录/无法检测；`status`、`doctor`、`setting validate` 等显式检查/校验命令直接检查未初始化自定义目录），`130` 中断（`SIGINT`），Coding Agent 启动器透传子进程退出码。
- 根命令 `--version` 与 `-v` 严格输出裸 `<Version>\n`；`--verbose` 仅保留长参数且不占用 `-v`；子命令不注册 `--version`。`-h`/`--help`、`-v`/`--version`、`version [--json]`、`completion <bash|zsh|fish|powershell>`（别名 `completions`）以及显式指定 `--url`、`--port` 或 `--admin` 的 `healthcheck` 均走快路径，在解析用户配置目录（`UserConfigDir`）前即时返回，不依赖 `HOME`/`XDG_CONFIG_HOME` 且零磁盘写入。全局参数 `--config-dir`（`AKPROXY_CONFIG_DIR`）、`--port`（`AKPROXY_PORT`）、`--client-key`（`AKPROXY_CLIENT_KEY`）与 `--lang`（`AKPROXY_LANG`）按对应优先级覆盖配置目录、代理端口、客户端密钥选择（支持 1 起始序号、`sha256` 前缀或唯一标签，默认第一把）与输出语言；所有未知或非法参数在任何写操作前被拒绝（退出码 `2`、零磁盘副作用）。
- 命令行所有面向用户的错误使用结构化错误码，严格依据错误码、参数、修复动作与解析语言（`--lang` > `AKPROXY_LANG` > `app.json` > 系统语言 > `zh-CN`）渲染简体中文或英语文案，英文模式下不透出未翻译中文回退文本；命令名、参数名、错误码与 JSON 键保持英文/ASCII，服务名、厂商原始套餐名与外部诊断不翻译。对于完成检测但给出负向结果的诊断/探测命令（`doctor` 发现异常项、`healthcheck` 目标不健康或 `--wait` 超时、`setting validate` 发现无效或缺失必需文件，退出码均为 `1`），`--json` 将该命令自身的结构化诊断/探测报告 JSON 写入 `stdout` 且保持 `stderr` 为空；其余所有 `--json` 失败（含用法/参数错误、退出码 `2` 的预检或无法检测错误、退出码 `130` 的中断及非诊断命令的运行时错误）均保持 `stdout` 为空，在 `stderr` 输出单条包含 `code`、`message`、`detail`（可选）、`params`（可选）、`fix`（可选）、`hint`（可选）与诚实 `outcome` 的 JSON 错误信封；仅当 `outcome` 为 `unchanged` 时人类错误输出附加未改动说明。写入终端的外部不可信文本剥离控制字符与 ANSI/OSC 等转义序列。
- `claude`、`codex`、`opencode`、`pi` 启动时实时从本机代理拉取 `/v1/models`，将全部可用模型注入各工具原生的模型列表（Claude 通过临时 `--settings` 的 `modelPicker`，Codex 通过临时 `-c model_catalog_json=...`，OpenCode 通过 `OPENCODE_CONFIG_CONTENT`，Pi 通过临时 `PI_CODING_AGENT_DIR` 的 `models.json` 并继承用户扩展、会话与偏好——优先软链，Windows 免开发者模式时目录建 NTFS Junction、单文件优先硬链，连联接也不可用时通过 `--session-dir` 直指原会话目录并防环复制其余内容），不再要求先运行 `model`；默认模型优先用命令行显式参数，其次用 `cli.json` 中仍可用的选择，否则按工具智能选首项。启动器仅在动词**之前**解析根级全局参数并拒绝 `--json` 等不兼容全局参数（退出码 `2`、`outcome: "unchanged"`），动词之后参数原样透传（`<实例名> claude --help` 透传给 `claude`，`<实例名> -h claude` 与 `<实例名> help claude` 显示自身帮助）；启动子进程前清理管理口令与控制面敏感环境变量。没有应用配置、代理不可达或无可用模型时报错且不自动启动代理，不改用户原有配置，也不在找不到程序时自动安装。详见 `docs/adr/cli-launch-env.md`。
- `model` 无参数时在交互终端下读取 `/v1/models` 并通过 `gum filter` 支持模糊搜索查看或保存默认 `model.id` 至 `cli.json`（取消不改原值，非交互终端返回非交互错误退出码 `2`，未知位置参数返回用法错误退出码 `2`）；另提供脚本化子命令 `model get [--effective] [--agent <name>] [--json]`（默认离线读取 `cli.json`，`--effective` 实时解析生效启动模型）、`model set <id> [--force] [--json]`（默认校验实时 `/v1/models`，`--force` 允许离线写入）与 `model clear [--json]`（离线清除）。详见 `docs/adr/cli-model-picker.md`。
- `usage [服务] [--json] [--unredacted]` 直接以纯只读方式读取应用目录中的已保存订阅凭据（对遗留 v1 `sources.json` 仅内存解码，零磁盘写入，不要求代理运行），并发查询十家订阅的实时额度、重置时间与额外积分；`--json` 保持顶层 `[]SubscriptionUsageEntry` 数组结构向后兼容；人类输出遵循 `app.json` 中的百分比、重置时间与 `livestream` 直播打码偏好（`--unredacted` 可临时取消打码，且显式执行不受桌面后台轮询关闭影响）。
- `models [--filter <glob>] [--json]` 实时请求本机代理 `/v1/models`（遵循 `--port`/`AKPROXY_PORT`/`config.yaml` 与 `--client-key`/`AKPROXY_CLIENT_KEY`，回环直连不经代理）；`--filter <glob>` 针对完整模型 ID 字符串执行大小写不敏感子串或 glob 匹配（将 `openai/gpt-4o` 等带提供商前缀 ID 中的 `/` 视为普通字符而非路径分隔符），非法 glob 模式在发起网络请求前即以用法错误退出码 `2` 拒绝。
- `agent [list|inspect <agent>]`（复数快捷命令 `agents`）提供只读发现与零泄漏启动预演：`agent` / `agent list` / `agents` 纯离线零写入检测本机已安装的 `claude`、`codex`、`opencode`、`pi` 及可执行文件路径；`agent inspect <agent> [--model <id>] [--reveal] [--json]` 完整展示单次启动的解析链（生效模型及来源、代理地址及来源、客户端密钥引用与脱敏值、可执行文件路径、将注入的环境变量与临时虚拟配置摘要），仅传 `--reveal` 时展示明文密钥，绝不改动用户原生配置或残留临时目录。
- `status [--json]` 以纯只读零写入方式（对未初始化目录与遗留 v1 `sources.json` 均零写入）报告实例名、版本、初始化状态（`initialized`，基于有效配置状态判定）、后端连接模式（`backendMode`）、能力集（`capabilities`）、实时代理状态、已绑定/已保存/对外公开地址（其中 `savedAddress` 始终反映 `config.yaml` 持久化监听配置，不随 `AKPROXY_PORT` 或 `serve --port` 进程临时覆盖改写；设置 `AKPROXY_PUBLIC_URL` 时经统一规则解析校验）、监听与出站代理模式、路由策略以及客户端密钥、API 来源与账号计数。
- `doctor [--json] [--unredacted|--accounts] [--offline]` 执行纯只读零修改诊断，覆盖配置文件完整性与至少一把客户端密钥不变量、出站代理配置、实时代理与 `/v1/models` 连通性、CLI PATH 安装及本机 Coding Agent 状态；默认对密钥、账号标识、出站代理凭据及路径中的用户名做隐私脱敏（传 `--unredacted` 或 `--accounts` 展示完整标识）；`--offline` 严格零网络请求；退出码固定为 `0`（通过或仅告警）、`1`（发现异常项；`--json` 下向 `stdout` 输出结构化诊断报告 JSON 且 `stderr` 为空）、`2`（无法检测或用法错误；`--json` 下向 `stderr` 输出错误信封且 `stdout` 为空）。
- `connect [--client-key <ref>] [--reveal] [--curl] [--json]` 与 `env [--client-key <ref>] [--reveal] [--shell <sh|fish|pwsh|dotenv>] [--format <openai|anthropic|all>] [--json]` 均以纯只读、零外部/上游网络请求的方式生成接入信息并遵循 `AKPROXY_PUBLIC_URL`（存在运行中本机宿主时查询本机回环 Tier 1 `/_akproxy/v1/status`，否则离线读取本地配置）：`connect` 输出带 `/v1` 的 Base URL、OpenAPI `/docs` 地址、默认遮罩密钥（仅 `--reveal` 显式展示明文）及可选 `--curl` 示例；`env` 中 `sh`、`fish`、`pwsh` 输出可供对应 Shell 求值的导出语句，`dotenv` 输出 `.env` 格式的 `KEY=VALUE` 赋值（双引号值按 `\\`、`\"`、`\$`、`` \` ``、`\n`、`\r` 转义），包含原始控制字符的密钥将被拒绝而非未转义输出或静默修改，且 **`env` 绝不输出遮罩占位密钥**——未传 `--reveal` 时 `stdout` 仅输出非敏感 `*_BASE_URL` 变量，人类模式在 `stderr` 提示传入 `--reveal` 以同时输出 `*_API_KEY`（`--json` 模式省略明文密钥并携带结构化提示，不写 `stderr` 散文告警）。
- `healthcheck [--wait] [--timeout <dur>] [--admin] [--url <u|host:port>] [--json]` 提供容器就绪的零外部依赖存活探针（默认探测 `/healthz`，`--admin` 探测管理端 `/health`；与 `--port` 同时使用时以 `--port` 覆盖管理端口，否则默认探测 `WAILS_SERVER_HOST` 或 `127.0.0.1` 上的 `WAILS_SERVER_PORT` 或 `8080`）；显式传入 `--url`、`--port` 或 `--admin` 时走快路径，不调用 `UserConfigDir` 且零磁盘访问；`--wait` 在 `--timeout` 时间内轮询等待健康并响应中断（退出码 `130`），未显式指定 `--url`/`--port`/`--admin` 时每轮重试均在剩余超时预算内重新解析动态目标（以便发现冷启动宿主新写入的 `runtime.json`，派生探测超时不误判为中断 `130`，确定性配置错误或 `CLI_STALE_DAEMON` 按首次解析语义返回）；回环探测禁用代理且不跟随重定向；退出码为 `0`（健康，人类模式静默 `stdout`）、`1`（不健康或超时；`--json` 下向 `stdout` 输出结构化探测报告 JSON 且 `stderr` 为空）、`2`（用法错误或非法目标/超时；`--json` 下向 `stderr` 输出错误信封且 `stdout` 为空）。
- `setting [list|get <key>|set <k=v>...|set <k> <v>|reset <key>|validate] [--json]`（别名 `settings` / `config`）管理规范 9 项核心点分键：`service.listen`、`service.port`、`service.proxy-url`、`service.routing-strategy`、`service.debug`、`app.language`、`app.livestream`、`app.usage-percent-mode`、`app.usage-reset-mode`。`list`/`get` 脱敏 `service.proxy-url` 中的凭据，未知键给出拼写纠错建议（退出码 `2`、`outcome: "unchanged"`）。多键 `set` 在任何落盘前统一校验全部键与值，每个存储文件（`config.yaml` / `app.json`）至多写入一次，运行中宿主至多触发一次监听重启；落盘成功但监听重启失败诚实报告 `outcome: "persisted"`，跨文件部分成功报告 `outcome: "partial"`。`validate` 以纯只读零写入方式校验 `config.yaml`、`sources.json`（遗留 v1 仅内存解码）、`app.json`、`client_keys.json` 与 `cli.json` 的语法完整性与核心不变量；对未初始化的自定义 `--config-dir` 直接执行检查并在报告中标明缺失 `config.yaml`（退出码 `1`）。全部通过返回退出码 `0`，存在无效或缺失必需文件返回退出码 `1`（`--json` 下向 `stdout` 输出结构化校验报告 JSON 且 `stderr` 为空），无法解析配置目录或用法错误返回退出码 `2`（`--json` 下向 `stderr` 输出错误信封且 `stdout` 为空）。
- `version [--json]` 走快路径输出完整构建与实例元数据（与保持裸 `<Version>\n` 的 `-v`/`--version` 职责分离）；`completion <bash|zsh|fish|powershell>`（别名 `completions`）走快路径按当前应用实例名动态生成 Shell 补全脚本，非法 Shell 或未知参数返回退出码 `2`。
- 桌面应用、`akproxy-server` 与无头 `serve` 在任何目录创建、初始化或配置写入之前获取 `<root>/.akproxy.lock` OS 级独占锁并持续持有至优雅退出（取锁前允许零写入只读预检，并在持锁后复核状态；跨机共享网络文件系统不受支持）；持锁期间写入 `<root>/profile.json`（`{"ownershipProtocol": 1}`）。锁被占用且控制面不可达时返回 `CLI_DAEMON_CONFLICT`（`outcome: "unchanged"`），绝不降级直写。初始化以有效配置状态（`config.yaml` 存在且可读，而非空目录存在与否）判定；`init [--host <ip>] [--migrate-lock] [--json]` 对有效配置幂等、拒绝覆写损坏配置，并通过 `--migrate-lock` 完成遗留无锁配置的一次性所有权迁移（不提供 `--force-offline`，`/healthz` 仅作正向冲突提示）。
- 运行中宿主在 `<root>/runtime.json` 原子创建启动期不可变发现文件，创建瞬间仅属主可读写（Unix `0600`；Windows 通过 `CreateFile` 显式属主 DACL 创建，不递归修改父目录 ACL），仅包含 `{version, protocolVersion, appName, mode, pid, host, startedAt, controlAddr, controlToken}`，退出时仅在 `{pid, startedAt, host}` 匹配自身时删除。本机 Tier 1 控制面仅监听 `127.0.0.1:0`，校验回环 `Host`，拒绝携带 `Origin`/`Referer`/`Sec-Fetch-*` 头的请求（`403`），常时校验每启动 256-bit 随机 Bearer token（`401`），并返回 `X-Akproxy-Control-Version: 1`、`X-Akproxy-Version` 与 `Cache-Control: no-store`（缺失版本头或已知端点返回 `404` 时报 `CLI_STALE_DAEMON`）。除状态与服务控制端点外，Tier 1 控制面还承载本机设置（`/_akproxy/v1/settings*`）、客户端密钥（`/_akproxy/v1/keys*`）、自定义 API 来源（`/_akproxy/v1/sources*`）及账号/订阅（`/_akproxy/v1/accounts*`）操作，`GET` 响应默认脱敏密钥（仅密钥列表显式传入 `?reveal=1` 时返回明文），错误响应携带诚实 `outcome`。CLI 客户端禁用代理（`Proxy: nil`）与重定向；运行态通过 `GET /_akproxy/v1/status` 实时查询并由 `localIPCBackend` 无缝接入 `status`、`doctor`、`models`、`agent inspect`、启动器、`connect`、`env` 及全部本机 CRUD/设置变更（通配监听地址改写为 `127.0.0.1`）。
- 离线 Tier 2 写入门禁：无运行中宿主时，所有离线配置与凭据写命令（`setting set`/`reset`、`key add`/`label`/`rotate`/`rm`、`source add`/`refresh`/`rm`、`login`/`account login`/`reauth`/`refresh`/`rm`）在参数校验通过后获取 `<root>/.akproxy.lock` 独占锁；遇到未初始化的自定义 `--config-dir` 以 `CONFIG_NOT_INITIALIZED`（退出码 `2`、`outcome: "unchanged"`）拒绝，默认配置目录在校验通过后允许自动初始化，损坏配置以 `CONFIG_READ_FAILED` 拒绝覆写，已初始化但缺少 `ownershipProtocol >= 1` 的遗留无锁配置以 `CLI_MIGRATION_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）拒绝写入（须启动一次 P1a+ 宿主或运行 `init --migrate-lock`）。
- `key [list|add|label|rotate|rm]`（复数快捷命令 `keys`）管理客户端密钥与 `client_keys.json` 元数据：`list` 默认脱敏并展示序号、8 位 `sha256` 前缀、标签、掩码与创建时间（仅 `--reveal` 展示明文）；`add` 支持 `--label`、`--value-stdin` 与 `--value-env`；`label`、`rotate` 与 `rm` 强制使用稳定标识（至少 6 位十六进制 `sha256` 前缀或唯一标签，拒绝歧义或易变序号）；始终守住至少一把客户端密钥不变量（删除最后一把报 `NO_CLIENT_KEYS`），推荐两步零停机轮换（`key add` → 迁移客户端 → `key rm`）；非交互环境下 `rm`/`rotate` 缺少全局 `-y`/`--yes` 返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）。
- `source [list|show|templates|add|refresh|rm]`（复数快捷命令 `sources`）仅管理自定义与模板 API 来源（不含订阅 Key 计划）：`list` 默认脱敏，所有来源输出的 `baseUrl` 保留合法 HTTP(S) API 路径（如 `/v1`、`/…`）同时遮蔽 `userinfo` 并剥离查询参数与片段，`show` 严格纯只读快照（零上游探测），`templates` 浏览或按 `--refresh` 刷新 `models.dev` 模板，`add` 支持 `--api-key-stdin`、`--api-key-env` 或隐藏 TTY 输入并在探测通过后写入 `sources.json`（保留 `config.yaml` 注释，损坏 `sources.json` 拒绝覆写），`refresh` 重新探测并热重载；非交互环境下 `rm` 缺少 `-y`/`--yes` 返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）。
- `login <service>` 与 `account [list|show|login|reauth|refresh|rm]`（复数快捷命令 `accounts [service]`）管理十家内置订阅的浏览器 OAuth、设备码与 Key 计划，支持 `--site kimi|kimi-ai`、`--no-open`、`--timeout` 及 Key 计划的 `--api-key-stdin`/`--api-key-env`；`account show` 严格纯只读快照（零探测零额度查询）；`reauth` 强制仅能更新原站点的原账号，拒绝缺少稳定身份标识的旧版时间戳 Kimi 凭据文件；非交互环境下 `rm` 缺少 `-y`/`--yes` 返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`、`outcome: "unchanged"`）。
- 生命周期与运维命令：`serve [--init] [--host <ip>] [--port <p>] [--public-url <url>] [--drain <dur>]` 运行前台无头代理与 Tier 1 控制面（无内嵌 Web 界面；自定义未初始化目录未传 `--init` 时以 `CONFIG_NOT_INITIALIZED` 退出码 `2` 拒绝；`--public-url` 复用非构建标签隔离的 `ParsePublicURL` 且错误不回显原始输入；收到 `SIGTERM` 时立即将自有 `/healthz` 切为 `503` 并按 `--drain`/`AKPROXY_DRAIN`，默认 `7s`、无隐藏环境推断排空退出；Wails Server Mode `:8080/health` 不伪造 `503` 预切）；`start [--wait] [--timeout <dur>] [--json]` 在无运行中宿主时以 `SERVICE_NOT_RUNNING` 快速失败（不隐式拉起桌面或后台守护进程）；`stop [--yes] [--json]` 在非交互终端缺少全局 `-y`/`--yes` 时返回 `CLI_CONFIRM_REQUIRED`（退出码 `2`，`outcome: "unchanged"`）；`restart [--wait] [--timeout <dur>] [--json]` 与 `port-fix [--json]` 经 Tier 1 控制面执行；`log [--path] [-n <lines>]`（复数快捷命令 `logs`）纯本机离线只读输出日志路径或经控制字符净化的最近 `N` 行日志。

## System-wide constraints

### 应用更新

- 安装版只升级到更高的语义版本。更新通道 `stable`（默认，含缺失或未知值）仅接收正式版，`rc` 还接收以 `-rc.N` 结尾的候选版（N 为无前导零的正整数）。忽略草稿和其他预发布。同版本正式版高于 RC。预览通道选择所有发布页中符合条件的最高版本。切换后旧通道的更新入口立即失效，在途操作结束后检查新通道。开发版不更新自身。
- 「自动更新」默认开启，启动及每 24 小时检查一次，后台静默下载、校验并准备安装。关闭开关同时停用启动和定时检查。手动检查和切换通道始终检查一次，允许自动下载时显示进度，否则先提示「下载 / 忽略」。旧配置只检查不下载时同样提示。
- 应用偏好存在应用自己的 `app.json`，不写入 `config.yaml`。改动立即生效，重启后保持。保存偏好时保留旧版 `sidebarPins` 和 `cliEnabled` 的值。两者不影响导航和命令行自动安装。
- 语言与外观偏好也存在该偏好文件，不进入 CLIProxyAPI 的 config.yaml；旧文件缺失字段时使用跟随系统。
- 设置页提供「关于」标签：头部信息区含应用图标、名称、版本、平台架构及右侧单一更新操作按钮（常态为「检查更新」，待下载时为「下载 vX.Y.Z」，下载中为「正在更新」，就绪时为「重启以更新到 vX.Y.Z」）。另含「自动更新」开关、更新通道与链接；链接在用户的默认浏览器中打开。
- 关于页仅在 `dev` 版本旁显示该二进制的短提交 hash；缺失时显示不可用，不从运行时仓库推断。正式版本不显示 hash。
- 主窗口右下角浮窗不阻断操作。待下载和就绪态展示含完整版本号的标题（不另叠 RC 标签）、版本跨度（就绪态附「重启时代理会暂时停止」）、左下角指向对应 GitHub Release 页的「更新日志」外链（不内嵌 Markdown 滚动框）与右下角操作按钮（「下载 / 忽略」或「重启更新 / 稍后」）；收起不丢弃暂存包。手动检查无更新只给短提示，后台检查失败静默跳过。主动检查、下载、校验、准备安装或重启失败均可在浮窗重试，并在存在结构化错误码（如 `GITHUB_RATE_LIMIT`）时展示具体原因及快捷恢复入口（可渐进展开原始错误详情）；检查更新在本机已登录 `gh` CLI 时自动附带仅限 GitHub API 主机的授权并在 REST API 限流时自动降级至网页/Atom 源且保持严格 SHA-256 校验。重试下载须重新获取校验信息，手动下载的确认只对原版本有效。用户确认重启后安装，本次重启不自动恢复代理，后续普通启动恢复默认自启。
- 桌面正式版与 RC 的完整安装及应用内升级均交付对应架构的插件引擎，随应用重启切换，无需另行下载。Windows/Linux 应用内更新保留原随附 CLI。
- 更新不得改变配置和账号。两通道的 SHA-256 校验信息缺失或不匹配时禁止安装。
- 正式版及 RC 标签构建生成草稿 Release，RC 标记为预发布，维护者手动发布后才向客户端提供更新；公开 Release 时同步构建并推送 `linux/amd64` 与 `linux/arm64` Docker 镜像至 GHCR（`ghcr.io/aghub-app/akproxy`），正式版更新 `latest`，RC 仅更新 `rc`。
- macOS 使用 akproxy 独立的证书、私钥和公证凭据。产品及架构见 `docs/prd/app-updates.md`、`docs/prd/about.md`、`docs/adr/wails-updater.md`、`docs/adr/update-prefs.md`。
- macOS 首次安装的 DMG 打开后是拖放窗口：背景为固定品牌图，箭头左侧是 `akproxy.app`，右侧是指向本机「应用程序」文件夹的替身。说明文字不随界面语言变化。见 `docs/prd/dmg-install.md` 和 `docs/adr/dmg-drag-install.md`。

### 工程约束

- 每次分支推送及以 `main` 为目标的 PR 都在 macOS、Windows 和 Linux 原生环境中检查、测试并编译桌面程序与 CLI，同时校验渲染器、官网、Server、容器镜像和生成绑定。常规检查不使用发布签名、不发布，标签推送仍由独立的发版流程处理。见 [发布与更新验收](releasing.md)。
- 桌面壳使用 Wails v3，迁移范围与兼容要求见 `docs/prd/wails-v3.md` 和 `docs/adr/wails-v3.md`。
- Repository agent entrypoint is root `AGENTS.md` (`CLAUDE.md` is a symlink to it).
- Feature development workflow skill lives at `.agents/skills/feature-dev/` (also linked from `.claude/skills/`).
- Commit attempts should re-check the working tree against this specification and relevant PRDs/ADRs before landing.
- 配置与账号的事实来源、进程内 SDK，以及监听重启和热重载的分界，分别见 `docs/adr/config-file-source-of-truth.md`、`docs/adr/embed-go-sdk.md` 和 `docs/adr/listen-restart.md`。
- 窗口渲染使用 React 和 coss ui，见 `docs/adr/coss-renderer.md`。首页命令高亮见 `docs/adr/home-command-highlight.md`。已有凭据但未运行时的首页空状态见 `docs/adr/home-stopped-empty.md`。

## Current implementation status

- Documentation harness directories and agent workflow files were installed by `hnm init`.
- 本地代理的产品契约和上述架构决定已经写入文档。
- 窗口、配置读写和内嵌服务的代码已经按该契约实现。`go test ./internal/desktop/` 覆盖配置不变量；渲染层可以由 `pnpm --dir frontend run build` 构建。
- 命令行 Final v3 架构（`docs/prd/cli.md`、`docs/adr/cli-architecture.md`）与 P0a、P0b、P1a、P1b 活跃契约已并入文档体系，后续 P2–P3 阶段在代码交付时同步更新本规范的活跃契约。

### 提供商与网关插件

- 在已安装页与插件商城之间往返，工具栏和列表随进入、返回方向一起过渡，顶栏保持静止。商城内切换分类时，选中背景与主导航采用同样的过渡，内容原位淡入。输入搜索、清空搜索或刷新目录时不重播列表动效。
- 桌面「插件」页默认管理已安装项，无已安装项时直接打开二级「插件商城」。管理页分组展示供应商与网关重写，商城按这两类切换。已安装搜索无结果时可带词进入商城。在添加订阅中搜索也可发现供应商，点击「更多订阅服务」跳转到插件商城的供应商分类。安装弹窗核对通过后才展示简介、来源、版本和插件能接触的数据。核对中或核对失败时不能安装，确认前不执行代码。供应商统一从订阅页登录，卡片不区分来源。
- 从网关重写列表安装插件时只确认安装与授权。安装成功后可另行配置，跳过配置不会撤销安装或改写原有选项。
- 已安装插件详情在同一弹窗中展示平台管理和插件参数。左栏管理平台设置。平台不从源码提取域名或决定供应商支持什么站点。右栏仅显示插件自身参数，无参数时只保留管理栏。保存同时应用两栏改动，校验失败保留草稿，取消不写入。
- 添加订阅的同名候选项须可区分。插件登录按所选方式收集声明的输入，敏感值遮挡显示，切换方式不沿用之前的答案。插件弹窗内容过长时仍能访问全部字段和底部操作。供应商账号详情的模型浏览布局不依赖额度能力。
- 停用或卸载保留登录，订阅可原地恢复或单独移除。远程管理页不提供插件管理和登录接口。

- 插件范围见 [Magpie 后端](prd/magpie-plugins.md)。安装、启用意图、实际可用性彼此独立。目录查询不执行插件。没有已启用插件时不加载引擎。缺库或不兼容不阻止代理服务启动。引擎缓存准备失败时提示存储问题，不显示私有路径，修复后无需重启即可重试。
- 插件不改变已有订阅、来源或手写配置。停用或移除后新请求不再使用该插件，已取得的请求快照可完成。停用时跳过自动更新并保留选择。失败的升级不替换可用版本。
- 客户端鉴权先于网关请求钩子。网关按保存顺序改写，状态只在本次请求的同一插件间共享，流式响应按事件传递。供应商能使用本机文件、进程、环境和网络。网关仅使用轻量脚本环境，不提供这些宿主能力。双入口包按各入口执行。既有安装直接生效。宿主不向钩子附带客户端密钥或其他来源的登录数据。状态事件只携带非敏感标识与结果。
- 动态模型与登录、插件代码和选项绑定。换登录成功时同步失效，失败时保持原状，令牌续期保留模型。旧发现结果不得覆盖后续登录。调用方标识只用作改写提示，不授予权限。提供商的登录元数据和出站头钩子只对本次选定的提供商生效。
- 插件凭据的冷却、请求结果和匿名账号引用按插件包、提供商及登录实例隔离。令牌刷新或保存服务设置不改变登录身份。模型键用于展示和选路，Chat 转发使用声明的上游模型 ID，未声明时沿用模型键。加载器指定的地址优先于模型和提供商地址，实际请求遵循出站设置。插件登录按声明处理条件和校验，普通文本问题不替代 API Key。二进制请求与网关未修改的长整数须保持原值。
- 插件模型完整键优先。仅识别出的 CPA 推理后缀允许回退到已声明的基础键，保留推理意图和客户端模型名。校验、钩子和转发必须使用同一模型键，未知括号名称不能触发默认地址转发。
- 插件浏览器登录的回调由发起登录的插件处理，允许插件在回调完成后短暂提供结果页，取消时释放监听。关闭或取消登录不保存凭据。
- 目录内的 Magpie 社区包同时支持 npm 与社区 dist 发布。预检、安装和更新都校验包名、版本、类型与 SHA-512。无图标不能影响安装，安装前不执行插件代码。
