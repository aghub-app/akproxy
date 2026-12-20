# OpenCode Go、Command Code Goat 与自定义 API 上游

## 问题与用户

使用 akproxy 的本机用户除了通过 OAuth 登录主流编程订阅外，还希望接入 **OpenCode Go**、**Command Code Goat**，以及任意兼容 **OpenAI** 或 **Anthropic** 协议的自建/第三方中转站。用户不希望手写繁琐的 YAML 配置或手动填写冗长的模型列表与端点路径，也不希望在卡片上看到明文 API Key。

## 范围与流程

### 1. 侧边栏与首页联动

- 侧边栏在 GitHub Copilot 之后依次新增三个独立页：**OpenCode Go**（`/opencode-go`）、**Command Code Goat**（`/commandcode`）与 **自定义**（`/custom`）。
- 首页无凭据时的上游导航卡片包含这三个页面。添加任意一项后，首页即判定存在上游凭据并进入接入/测试流程；修改设置或其他页面不得删除这些上游配置。
- 添加、刷新模型或删除操作直接写入配置文件并在服务运行中热重载生效，无需重启服务。

### 2. `models.dev` 目录同步

- 应用从 `https://models.dev/api.json` 拉取 `opencode-go` 与 `commandcode` 的端点、模型列表及能力元数据（显示名、上下文长度、输入模态、协议类型）。
- 拉取结果落盘到应用数据目录的本地缓存文件。应用启动时异步检查缓存并按日常周期（12 小时）在后台自动更新；添加账号或点击卡片「刷新模型」时可按需刷新。
- 网络不可用或拉取失败时自动回退本地缓存，不阻断应用启动、代理运行或已有配置。

### 3. OpenCode Go 与 Command Code Goat 独立页

- 无账号时复用居中的提供商空状态（图标、名称、添加按钮）。
- 添加弹窗仅包含 **API Key** 一个输入框，并在输入框上方提供清晰的分步获取指引及可点击的控制台外链（在系统默认浏览器打开）：
  - **OpenCode Go**：引导前往 OpenCode Console 确认 Go 订阅并创建 `OPENCODE_API_KEY`。
  - **Command Code Goat**：引导前往 Command Code Studio 确认 GOAT 或更高套餐并创建 `CMD_API_KEY`。
- 提交时先校验 API Key 可用性（鉴权失败直接拒绝添加并给出明确错误），再结合 `models.dev` 目录按原模型名写入配置。
- 接入现有 `AccountUsage`、后台 60 秒轮询与设置 → 用量开关体系：
  - **OpenCode Go**：查询用量接口（`opencode.ai/zen/go/v1/usage`，兼容 `/inference/go/v1/usage`）展示 5 小时滚动、每周与每月窗口。
  - **Command Code Goat**：查询 `api.commandcode.ai/alpha/billing/credits` 与 `api.commandcode.ai/alpha/billing/subscriptions` 展示 5 小时、每周窗口、套餐名及明确返回的积分余额。
  - 缺失字段不显示假零；单账号读取失败只影响该卡片，不影响其他卡片。

### 4. 自定义 API 页（OpenAI / Anthropic 兼容）

- 添加弹窗**仅有 2 个输入框**：`API Key` 与 `Base URL`。
- `Base URL` 具备极致防呆解析：自动去除首尾空白、缺失协议时自动补全 `https://`（本地地址 `localhost`/`127.0.0.1`/`::1` 补 `http://`）、容错末尾 `/`、兼容带或不带 `/v1`，以及自动剥离误粘的 `/chat/completions`、`/completions`、`/responses`、`/messages`、`/messages/count_tokens`、`/models` 等后缀。
- 提交时**并发探测** OpenAI 格式与 Anthropic（`/v1/messages`）格式；两者均成功时优先稳定结果（默认优先 OpenAI；若用户明确粘贴了 `/messages` 路径则优先 Anthropic）。
- 探测不到任何可用模型或鉴权/连接失败时直接拒绝添加并给出明确错误原因。
- 探测成功后按原模型名写入 `CLIProxyAPI` 配置（`openai-compatibility` 或 `claude-api-key`）并热重载生效。

### 5. 极简卡片交互

- 三页卡片均采用两列网格布局：不展示明文 API Key（仅展示脱敏标识，直播模式下同步打码）、不提供编辑表单。
- 每张卡片仅展示脱敏标识/主机名、模型数（自定义页另展示探测出的 `OpenAI` / `Anthropic` 协议徽章；OpenCode Go / Command Code Goat 卡片展示套餐与额度窗口，不展示多余的多协议徽章），并仅保留「刷新模型 / 重新探测模型」小按钮与删除按钮（删除前二次确认）。

## 非目标

- 不提供自定义模型别名、权重、请求头、超时、路由前缀等复杂编辑表单。
- 不暴露明文上游 API Key 到渲染层或界面。
- 不修改配置文件中用户手工维护的其他 `openai-compatibility`、`claude-api-key` 或 `gemini-api-key` 条目。

## 验收

1. 侧边栏与首页包含 `OpenCode Go`、`Command Code Goat`、`自定义` 三页，与首页凭据检测及热重载联动；保存设置或其他页面不会丢失其配置。
2. `models.dev` 拉取、本地缓存、定期/按需更新与离线回退缓存均可正常工作，OpenCode Go 与 Command Code Goat 能动态注册最新模型与端点。
3. OpenCode Go 与 Command Code Goat 添加弹窗包含清晰分步指引与单输入框，提交校验 Key 可用性；卡片正确展示套餐与额度，受「额度显示」开关与后台轮询控制，缺失不显示假零，单卡失败不影响其他卡片。
4. 自定义添加弹窗仅有 `API Key` 与 `Base URL` 两项；Base URL 自动防呆规范化；并发探测 OpenAI 与 Anthropic 格式；探测不到模型拒绝添加；探测成功后按原模型名注册并可代理推理。
5. 三页卡片不显示明文 Key、无编辑表单，仅保留刷新/重新探测模型小按钮与删除按钮。
