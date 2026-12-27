# Key 绑定的订阅与 API 来源

## 问题与用户

使用 akproxy 的本机用户除了通过 OAuth 登录主流编程订阅外，还希望接入 **OpenCode Go**、**Command Code Goat**，以及任意兼容 **OpenAI** 或 **Anthropic** 协议的自建/第三方中转站。用户不希望手写繁琐的 YAML 配置或手动填写冗长的模型列表与端点路径，也不希望在卡片上看到明文 API Key。

## 范围与流程

### 1. 侧边栏与首页联动

- OpenCode Go（`/opencode-go`）与 Command Code Goat（`/commandcode`）归入「订阅」。原「自定义」改为「API 来源」（`/custom`），保留模板和手动添加的网关。
- 首页无凭据时分别提供「添加订阅」和「接入 API」。添加任意一项后，首页即判定存在上游凭据，按服务状态显示启动提示或接入与测试；修改设置或其他页面不得删除这些上游配置。
- 添加、刷新模型或删除操作直接写入配置文件并在服务运行中热重载生效，无需重启服务。

### 2. `models.dev` 目录同步

- 应用从 `https://models.dev/api.json` 拉取 `opencode-go` 与 `commandcode` 的端点、模型列表及能力元数据（显示名、上下文长度、输入模态、协议类型）。
- 拉取结果落盘到应用数据目录的本地缓存文件。应用启动时异步检查缓存并按日常周期（12 小时）在后台自动更新；添加账号或点击卡片「刷新模型」时可按需刷新。
- 网络不可用或拉取失败时自动回退本地缓存，不阻断应用启动、代理运行或已有配置。

### 3. OpenCode Go 与 Command Code Goat 订阅详情

- 从「添加订阅」打开对应的 Key 弹窗。详情可继续添加其他 Key，每个账号独立管理，同一服务只占一个固定位置。
- 添加弹窗仅包含 **API Key** 一个输入框，并在输入框上方提供清晰的分步获取指引及可点击的控制台外链（在系统默认浏览器打开）：
  - **OpenCode Go**：引导前往 OpenCode Console（`https://opencode.ai/console`）选择工作区、确认 Go 订阅，从账号菜单进入「API keys」（所有者/管理员亦可经侧边栏「API › API keys」）点击「Create API key」创建个人 API Key（`oc_sk_...`）。
  - **Command Code Goat**：引导前往 Command Code「API keys」页面（`https://commandcode.ai/settings/keys`）确认 GOAT 或更高套餐，点击「Generate API key」生成 User API Key（`CMD_API_KEY`）。
- 提交时先校验 API Key 可用性（鉴权失败直接拒绝添加并给出明确错误），再结合 `models.dev` 目录按原模型名写入配置。
- 接入现有 `AccountUsage`、后台 60 秒轮询与设置 → 用量开关体系：
  - **OpenCode Go**：查询用量接口（`opencode.ai/zen/go/v1/usage`，兼容 `/inference/go/v1/usage`）展示 5 小时滚动、每周与每月窗口。
  - **Command Code Goat**：查询 `api.commandcode.ai/alpha/billing/credits` 与 `api.commandcode.ai/alpha/billing/subscriptions` 展示 5 小时、每周窗口、套餐名及明确返回的积分余额。
  - 缺失字段不显示假零；单账号读取失败只影响该卡片，不影响其他卡片。

### 4. API 来源（模板添加 + 手动添加）

- 空状态与列表顶部分别提供两个入口：**「从模板添加」**（主操作）与 **「手动添加」**（次操作）；空状态下两个按钮上下排列。
- **从模板添加**：
  - 模板列表来自 `https://models.dev/api.json` 的本地缓存与定期/按需更新，自动过滤掉两类条目：
    1. 无法直接反代的上游：无固定 `api` 地址的专用 SDK 提供商（如 Bedrock、Vertex、Azure 等）、`api` 含 `${...}` 变量占位符的参数化地址、以及指向 `localhost`/`127.0.0.1` 等本机地址的模板；协议允许 OpenAI / OpenAI 兼容 / Anthropic，并显式兼容 `openrouter`（其 `npm` 为 `@openrouter/ai-sdk-provider` 但接口为标准 OpenAI 兼容）。
    2. akproxy 已在订阅中管理的上游：`opencode-go`、`commandcode`、`github-copilot`、`meta`、`kimi-code-plan-cn`、`kimi-code-plan-global`、`openai`、`anthropic`、`google`、`xai`；保留互补的按量 API（如 `opencode`、`moonshotai`、`moonshotai-cn`）。
  - 弹窗采用两步流程：
    1. **选择模板**：支持按提供商名称、ID 或域名即时搜索，并将常用热门提供商（如 DeepSeek、OpenRouter、MiniMax、SiliconFlow、Alibaba/DashScope、智谱、Moonshot、火山引擎、Fireworks、Nvidia、Poe、Ollama Cloud 等）排在列表顶部，其余按字母序展示；每项显示 `models.dev` 对应 Logo、名称、域名与模型数。Logo 加载失败时优先使用内置品牌图标，缺少对应品牌时显示通用图标。无缓存且离线时给出明确错误与重试操作。
    2. **填写密钥**：支持返回重选；只读展示所选模板名称、Base URL 与官方文档外链（存在时），并提供唯一的 `API Key` 输入框（占位符优先取该模板的环境变量名）。
  - 提交时采用 **优先探测 + 目录兜底**：
    - 优先并发探测模板对应的 `/v1/models`（OpenAI / Anthropic 格式）；探测返回 200 且含模型时按探测到的实际模型注册，并用 `models.dev` 中同名模型的显示名、上下文长度与输入模态补全元数据。
    - 返回 `401`/`403` 鉴权失败，或根本无法连接到目标主机（DNS / 连接拒绝 / 超时）时，直接拒绝添加并给出明确错误，不静默回退。
    - 服务器明确响应但返回 404/405/501 等不支持 `/models`（或响应无标准模型列表）时，回退使用 `models.dev` 该模板目录（支持单模型多协议端点）注册。
  - 允许同一模板使用不同 API Key 添加多张卡片；禁止同一模板与同一 API Key 重复添加。
  - 卡片混排在 API 来源页两列网格中，标题显示**提供商名称**，并展示模型数与脱敏 Key；点击刷新按钮沿用相同的「优先探测 + 目录兜底」逻辑更新模型并热重载生效。
- **手动添加**：
  - 添加弹窗**仅有 2 个输入框**：`API Key` 与 `Base URL`。
  - `Base URL` 具备极致防呆解析：自动去除首尾空白、缺失协议时自动补全 `https://`（本地地址 `localhost`/`127.0.0.1`/`::1` 补 `http://`）、容错末尾 `/`、兼容带或不带 `/v1`，以及自动剥离误粘的 `/chat/completions`、`/completions`、`/responses`、`/messages`、`/messages/count_tokens`、`/models` 等后缀。
  - 提交时**并发探测** OpenAI 格式与 Anthropic（`/v1/messages`）格式；两者均成功时优先稳定结果（默认优先 OpenAI；若用户明确粘贴了 `/messages` 路径则优先 Anthropic）。
  - 探测不到任何可用模型或鉴权/连接失败时直接拒绝添加并给出明确错误原因。
  - 探测成功后按原模型名写入 `CLIProxyAPI` 配置（`openai-compatibility` 或 `claude-api-key`）并热重载生效。

### 5. 极简卡片交互

- 三页卡片均采用两列网格布局：不展示明文 API Key（仅展示脱敏标识，直播模式下同步打码）、不提供编辑表单。
- 每张卡片仅展示脱敏标识/主机名、模型数（OpenCode Go / Command Code Goat 卡片另展示套餐与额度窗口；三页卡片均不向用户暴露底层协议徽章），保留「刷新模型 / 重新探测模型」小按钮。更多菜单提供删除（二次确认），API 来源另提供固定或取消固定。
- 当前范围内的 API 来源超过六条时显示搜索框。按名称、模板 ID、域名或脱敏密钥尾号即时筛选，忽略大小写。无匹配时可以清除搜索。此搜索独立于添加弹窗内的模板搜索。
- 从固定项打开模板来源时，展示同一模板下的所有密钥，可继续添加该模板的密钥。手动网关只展示所选记录。固定位置属于单条来源，删除被固定的记录或取消固定后回到完整列表，其他密钥继续保留。

## 非目标

- 不提供自定义模型别名、权重、请求头、超时、路由前缀等复杂编辑表单。
- 不暴露明文上游 API Key 到渲染层或界面。
- 不修改配置文件中用户手工维护的其他 `openai-compatibility`、`claude-api-key` 或 `gemini-api-key` 条目。

## 验收

1. 从首页和侧栏经「订阅」进入两家 Key 订阅，经「API 来源」管理模板与手动网关，与首页凭据检测及热重载联动；保存设置或其他页面不会丢失其配置。
2. `models.dev` 拉取、本地缓存、定期/按需更新与离线回退缓存均可正常工作，OpenCode Go 与 Command Code Goat 能动态注册最新模型与端点。
3. OpenCode Go 与 Command Code Goat 添加弹窗包含清晰分步指引与单输入框，提交校验 Key 可用性；卡片正确展示套餐与额度，受「额度显示」开关与后台轮询控制，缺失不显示假零，单卡失败不影响其他卡片。
4. API 来源页空状态上下排列「从模板添加」与「手动添加」两个按钮；从模板添加支持即时搜索并过滤掉不可反代与已有提供商，提交与刷新遵循「优先探测、鉴权/不可达拒绝、不支持 `/models` 回退 `models.dev` 目录」且卡片标题展示提供商名；手动添加仅有 `API Key` 与 `Base URL` 两项，Base URL 自动防呆规范化并并发探测 OpenAI/Anthropic，探测不到模型拒绝添加。
5. 六条来源时无搜索框，添加第七条后出现。30 条来源时按域名和尾号分别筛选，清除无匹配的查询后恢复全部 30 条。滚动时顶部操作仍可用。
6. 同一模板添加两把不同的 Key，固定其中一条后能查看两条记录。刷新和删除只作用于选中记录。删除固定记录后另一把仍可用，侧栏释放该位置。所有卡片均隐藏完整 Key，无编辑表单。
7. Key 订阅校验返回 401 时在弹窗显示错误，允许更正后重试。失败不增加来源或改变首页状态。成功后仅在对应订阅中显示该账号。
