# `models.dev` 目录缓存与 API Key 上游源管理架构

状态：已接受（2026-12-20）

## 背景

akproxy 新增 OpenCode Go、Command Code Goat 与自定义（OpenAI / Anthropic 兼容）三个基于 API Key 的上游源。`CLIProxyAPI/v8` 的 `config.yaml` 仅保存原始 `openai-compatibility`、`claude-api-key` 和 `gemini-api-key` 条目，没有应用级卡片 ID、来源页面分类或刷新时间戳；同时 OpenCode Go 与 Command Code Goat 的模型列表及多协议端点（OpenAI / Anthropic / Google）由 `https://models.dev/api.json` 持续更新。

## 决定

1. **`models.dev` 精简缓存与日常同步（`internal/desktop/models_catalog.go`）**
   - 从 `https://models.dev/api.json` 抽取受管目录（`opencode-go`、`commandcode`、`openai`、`anthropic`）以及**所有通过可反代与去重过滤的自定义模板提供商**，仅保留端点、`npm`、`env`、文档链接及精简后的模型字段（ID、显示名、状态、上下文/输出上限、推理标志、输入/输出模态与单模型协议覆盖），原子写入应用数据目录的 `models-dev-cache.json`（`0600`）。
   - `internal/desktop/models_catalog.go` 要求模板有非空且不含 `${...}` 占位符的非本机 `http(s)` `api` 地址、至少 1 个模型、协议属于 OpenAI / OpenAI 兼容 / Anthropic（并放行 `openrouter` 的 `@openrouter/ai-sdk-provider`），同时排除订阅注册表声明的提供商 ID（`opencode-go`、`commandcode`、`github-copilot`、`meta`、`kimi-code-plan-cn`、`kimi-code-plan-global`、`openai`、`anthropic`、`google`、`xai`）。
   - `Runtime` 启动时加载本地缓存；若缓存缺失、缺少受管目录/模板集合或超过 12 小时，在后台异步拉取更新，并每 12 小时定期同步；`Shutdown()` 时取消后台同步循环。网络异常时静默保留现有缓存，永不阻断启动与代理服务。
   - 同一 `ModelsCatalog` 用 `singleflight` 合并并发刷新。一次下载最多等待 20 秒，成功后只更新一次缓存、通知每个监听者一次。取消某个调用只结束该调用的等待，返回其上下文错误。目录的 `Stop()` 会取消共享下载。
   - 渲染层通过 `ProviderTemplates()` 获取过滤并按热门优先、其余字母序排列的模板摘要列表（`ID`、`Name`、`BaseURL`、`Doc`、`KeyPlaceholder`、`ModelCount`），打开弹窗即可基于本地缓存秒开搜索。

2. **受管来源与端点规划（`internal/desktop/api_sources.go`）**
   - `sources.json`（0600，`version: 2`）按卡片保存 ID、分类、模板、显示信息、密钥、刷新时间与 `endpoints`。两种 Key 订阅、模板和手动来源统一按协议族（openai、claude、gemini）和规范化地址分组，端点记录名称、地址与模型的 name、alias、displayName、maxContextLength、inputModalities、isCompat。展示清单从该记录的端点派生。
   - 模板添加（`AddTemplateSource(templateID, apiKey)`）与模板卡片刷新采用**优先探测 + 目录兜底**：先按模板 `BaseURL` 并发探测 `/v1/models`（Anthropic 模板带 `HintAnthropic`）；若返回 `401`/`403` 或所有探测均无法连通主机（无 HTTP 响应），直接报错拒绝；若探测返回非空模型列表，按探测结果注册并用 `models.dev` 同名模型的显示名、上下文长度与输入模态补全元数据；若服务器有 HTTP 响应但不支持 `/models`（如 404/405/501 或非标准列表），则按 `models.dev` 目录（含单模型协议与地址覆盖）规划端点。
   - 订阅与 API 来源列表共用 `APISources("all")` 的查询结果，避免同一文件出错时多次提示。分类沿用原 Page 值。opencode-go 和 commandcode 归入订阅，`custom` 在界面中称为「API 来源」。每把 Key 按记录 ID 单独管理。
   - 列表沿用 `APISource` 摘要。打开只读弹窗时按记录 ID 从 `sources.json` 读取一条 `custom` 记录，返回同一快照的摘要与模型 ID，并在 `ModelDetails` 中按该记录已同步的精确模型 ID 从本地 `models-dev-cache.json` 补齐显示名、上下文长度、最大输出、推理标志与输入模态（仅查本地缓存、不联网，不泄露未同步的目录条目）。模型数和清单来自该条记录，不能从模板目录或运行中代理的模型合集推断。按需读取多一次本地文件，避免每次列表轮询传递所有模型。来源消失或读取失败时不切换到同模板的另一把 Key。
   - Go 在构造展示数据时脱敏 Key，过滤含凭据的字段，上游只展示 HTTP(S) 主机、端口和可识别的 API 路径。原始凭据与配置绑定不出后端。文档只取匹配模板的本地缓存，要求 HTTPS、无凭据或参数、与记录的上游属于同一可注册域名。跨域托管的文档可能被省略。无缓存时不联网补取，不影响查看模型。读取详情不改写用户 YAML。
   - 新增、刷新和删除只原子提交 `sources.json`。网络探测在锁外，提交前重新读取并按 ID 检查目标，避免并发刷新复活已删除的来源。运行时投影见 `config-file-source-of-truth.md`。
   - 首次读取旧版（含无版本号）时，按原绑定和密钥唯一匹配 OpenAI 名称或 Claude、Gemini 地址。仅接管可完整还原的节点。缺失或有歧义的项留在原处，不猜测端点，卡片可重新刷新。v2 只为已确认的旧节点保存内容指纹，投影时排除完全相同的旧副本。指纹独立于卡片保留，避免刷新或删除后旧模型重新生效。用户改过内容的节点视为手写。损坏或未知版本文件报错且不覆盖。不提供反向导出。
   - 遵循 `CLIProxyAPI/v8` 执行器路径约定：
     - `OpenAICompatibility.BaseURL` 保留 `/v1`（执行器直接拼接 `/chat/completions`）。
     - `ClaudeKey.BaseURL` 剥离末尾 `/v1`（`ClaudeExecutor` 固定拼接 `/v1/messages?beta=true`），模型标记 `is-compat: true`。
     - `GeminiKey.BaseURL` 剥离末尾 `/v1beta`（`GeminiExecutor` 固定拼接 `/v1beta/models/...`）。

3. **自定义源防呆解析与并发探测（`internal/desktop/custom_probe.go`）**
   - `NormalizeCustomBaseURL` 自动去除空白、补全协议（`localhost`/`127.0.0.1`/`0.0.0.0`/`[::1]`/`*.local` 用 `http://`，其余用 `https://`）、剥离查询参数/片段/末尾 `/` 及误粘的 `/chat/completions`、`/completions`、`/responses`、`/messages`、`/messages/count_tokens`、`/models`、`/embeddings` 后缀。
   - `ProbeCustomEndpoint` 在统一超时上下文下并发发起 OpenAI（`Authorization: Bearer`，探测 `/v1/models` 与直连 `/models`）与 Anthropic（`x-api-key` + `anthropic-version: 2023-06-01`，探测 `/v1/models`）探测。两者均成功时默认优先 OpenAI；若用户输入明确包含 `/messages` 后缀则优先 Anthropic。返回 0 个模型或全部失败时直接拒绝添加并返回可读错误。

4. **额度查询接入现有 `AccountUsage` 体系（`internal/desktop/opencode_go_limits.go`、`internal/desktop/commandcode_limits.go`）**
   - `Runtime.AccountUsage(page)` 扩展支持 `opencode-go` 与 `commandcode`，按 `sources.json` 中该页的每个卡片并发拉取各自额度，单卡失败仅写入该卡 `Error` 字段，不失败整页。
   - OpenCode Go 请求 `GET https://opencode.ai/zen/go/v1/usage`（404 时回退 `https://opencode.ai/inference/go/v1/usage`），解析 `rolling`（5h）、`weekly`、`monthly` 窗口百分比与 `resetsAt`。
   - Command Code Goat 携带 `Authorization: Bearer <key>` 与 `User-Agent: cli`（避免 Cloudflare 拦截默认客户端 UA），并发请求 `GET https://api.commandcode.ai/alpha/billing/credits`（解析 `windowLimits.fiveHour`、`windowLimits.weekly` 与明确返回的额外积分余额）及 `GET https://api.commandcode.ai/alpha/billing/subscriptions`（尽力读取套餐名，失败仅省略套餐名）。
   - `AppLayout` 按订阅轮询额度。订阅卡片与详情共用 `UsageBars` 和用量偏好，`APISourcesPanel` 只展示 `custom` 来源，不查询额度。

## 备选与后果

- **把卡片元数据塞进 `config.yaml` 注释或非标准字段**：`CLIProxyAPI` 的 YAML 解析器会忽略或丢弃未知字段，无法可靠保存 `Page`、`ID` 与 `UpdatedAt`；卡片与端点共同落盘可避免双写只成功一半。
- **串行探测 OpenAI 与 Anthropic**：当上游只支持 Anthropic 或超时较慢时会成倍增加等待时间；并发探测将等待时间压缩到单次 RTT。
- **不缓存 `models.dev` 而每次在线拉取**：离线或 `models.dev` 抖动时会导致无法查看或添加目录上游；本地缓存加后台定期更新兼顾实时性与离线韧性。

## 验证

- 单元测试覆盖：`models.dev` 拉取/落盘/刷新/失败回退缓存、Base URL 极致防呆解析、OpenAI/Anthropic 并发探测（含纯 OpenAI、纯 Anthropic、双协议、空模型拒绝、鉴权失败）、OpenCode Go 与 Command Code Goat 额度解析（含缺失字段不产生假零与单卡失败隔离），以及来源增删改与 `SaveService` 互不覆盖、手写上游得以保留。
- 运行 `go build ./...`、`go vet ./...`、`go test -count=1 ./...` 与 `pnpm --dir frontend run build` 全量验证。
