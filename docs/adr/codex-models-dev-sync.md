# Codex 与 Claude 通过 `models.dev` 动态补充新模型架构

状态：已接受（2026-12-20）

## 背景

akproxy 内嵌 `CLIProxyAPI/v8`（CPA）作为本地代理运行时。当 OpenAI 或 Anthropic 发布新代际对话/推理模型 ID 时，若上游 CPA 尚未发版收录该模型 ID，已登录的 Codex / Claude 账号在 `/v1/models` 和请求路由阶段都无法识别该模型，导致用户被迫等待上游 CPA 升级发版。

与此同时，akproxy 已经在 `internal/desktop/models_catalog.go` 维护了 `https://models.dev/api.json` 的精简本地缓存与 12 小时定期同步器，且 `CLIProxyAPI/v8` 公开了 `cliproxy.GlobalModelRegistry()` 与 `cliproxy.SetGlobalModelRegistryHook(...)` 接口。

## 决定

1. **复用 `ModelsCatalog` 缓存与刷新事件（`internal/desktop/models_catalog.go`）**
   - 将 `openai` 与 `anthropic` 加入 `trackedCatalogProviders`，落盘缓存保留 `models.dev` 中对应目录的模型 ID、显示名、状态（`status`，如 `deprecated`）、上下文/输出上限、推理能力标志及输入/输出模态。
   - 为 `ModelsCatalog` 增加 `OnRefresh` 回调与非阻塞 `CachedProvider` 读取方法；启动时若本地缓存缺失任意受管目录（例如旧版本缓存尚未包含 `openai` 或 `anthropic`）或超过 TTL，后台异步拉取并在成功后通知监听者。网络失败时保留现有缓存，不阻断启动或代理服务。

2. **基于 CPA 公开 Registry Hook 的统一增量补注册引擎（`internal/desktop/models_dev_sync.go`、`codex_models_sync.go`、`claude_models_sync.go`）**
   - `Runtime` 初始化时构造 `modelsDevSync`（注册 Codex 与 Claude 两条同步规则），通过 `cliproxy.SetGlobalModelRegistryHook` 监听全局模型注册表，并在 `Shutdown()` 时解除挂载；同时订阅 `catalog.OnRefresh` 以在后台日常更新或手动刷新后调用 `SyncAll()` 增量同步所有活跃的 Codex 与 Claude 客户端。
   - 仅处理 `provider == "codex"`（对应 `models.dev` `openai` 目录）与原生 `provider == "claude"`（对应 `models.dev` `anthropic` 目录）客户端，不影响 Gemini、Copilot 等其他上游。对于第三方 Anthropic 兼容 API Key 源（如 OpenCode Go、Command Code Goat 或自定义 Anthropic 兼容源，其配置模型带 `IsCompat: true`），`claude` 同步规则会主动跳过，避免向非官方兼容端点注入 Anthropic 官方模型。按 `clientID` 独立追踪每个账号（兼容多账号不同套餐分级），在 `OnModelsUnregistered` 时清理追踪状态。
   - **严格保留 CPA 内置模型**：为每个受管客户端保存 CPA 注册时的原始 `baseModels` 快照；合并时按模型 ID（忽略大小写）去重，CPA 已注册的同名模型原样保留，绝不覆盖其 `Thinking` 等级（含 `xhigh`、`disable_type` 等）、套餐分级、上下文/输出上限、cloaking/baseline 规则或能力元数据。
   - **防重入、防死锁与并发安全**：
     - hook 回调中仅读取本地缓存，不发起阻塞网络请求。
     - 调用 `RegisterClientIfEpochCurrent` 写回注册表前释放内部锁，并通过每个客户端的 `writing` 状态与 `appliedEpoch` 识别自身写回触发的 `OnModelsRegistered` 回调，避免无限递归与同步回调死锁。
     - 若 CPA 发生热重载或内置目录更新导致 `clientEpoch` 推进，同步器会自动更新该客户端的 `baseModels` 快照并基于最新 `models.dev` 缓存重新补注册。

3. **Codex 候选模型过滤与元数据映射（`internal/desktop/codex_models_sync.go`）**
   - 仅补充适合 Codex 对话/推理的新代际 OpenAI 模型：
     - 排除非文本输出模型（`outputModalities` 非空且不含 `text`）。
     - 排除非对话/非 Codex 专用模型关键字：`embedding`、`embed`、`whisper`、`tts`、`transcribe`、`realtime`、`audio`、`image`、`dall-e`、`dalle`、`sora`、`video`、`moderation`、`davinci`、`babbage`、`curie`、`ada`、`instruct`、`search`、`computer-use`。
     - 仅收录新代际模型族：`gpt-<major>`（`major >= 5`，过滤老旧 `gpt-3.5` / `gpt-4*`）、`codex*` / `*-codex`、`o<digit>` 推理系列（如 `o1`、`o3`、`o4-mini`），以及带 `reasoning: true` 的非数字代号 `gpt-*` 模型。
   - 将 `models.dev` 的 `limit.context` / `limit.output` 映射至 `ContextLength`、`InputTokenLimit`、`MaxCompletionTokens`、`OutputTokenLimit`，将 `modalities.input` / `modalities.output` 规范化映射至 `SupportedInputModalities` / `SupportedOutputModalities`，并在 `reasoning == true` 时附加标准推理等级 `["low", "medium", "high"]`。

4. **Claude 候选模型过滤与元数据映射（`internal/desktop/claude_models_sync.go`）**
   - 仅补充适合原生 Claude 对话/推理的新代际 Anthropic 模型：
     - 排除 `status == "deprecated"` 的已废弃条目（如 `models.dev` 标注废弃的历史版本或别名）。
     - 排除非文本输出模型（`outputModalities` 非空且不含 `text`）与非对话专用关键字（`embedding`、`embed`、`whisper`、`tts`、`transcribe`、`realtime`、`audio`、`image`、`video`、`moderation`）。
     - 仅收录 `claude-` 前缀且主版本 `>= 4` 的新代际模型（如 `claude-haiku-4-5`、`claude-sonnet-4-6`、`claude-opus-4-7`、`claude-opus-5`、`claude-sonnet-5-5`、`claude-opus-6` 等），以及带 `reasoning: true` 的非数字代号 `claude-*` 模型；过滤历史淘汰模型（`claude-instant*`、`claude-1*`、`claude-2*`、`claude-3*`）。
   - 将 `OwnedBy` 设为 `"anthropic"`、`Type` 设为 `"claude"`，将 `limit.context` / `limit.output` 与 `modalities.input` / `modalities.output` 规范化映射到 `ModelInfo`，并在 `reasoning == true` 时附加 Claude 自适应推理配置（`zero_allowed: true`、`dynamic_allowed: true`、`levels: ["low", "medium", "high", "max"]`）。

## 备选与后果

- **直接覆盖 CPA 的 Codex 模型列表**：会破坏 CPA 内置的精细 `Thinking` 等级（如 `xhigh`/`max`、`modes`）与套餐分级，故拒绝；采用“保留 CPA 原样 + 仅补充缺失模型”。
- **在 hook 内同步联网拉取 `models.dev`**：CPA 注册 hook 默认超时 5 秒，弱网或断网时会拖慢甚至失败；改为 hook 内只读本地缓存，由 `ModelsCatalog` 后台刷新完成后通过 `OnRefresh` 推送增量同步。
- **修改或 fork 上游 `CLIProxyAPI/v8`**：增加维护成本；完全基于 CPA 公开的 `GlobalModelRegistry()` 与 `SetGlobalModelRegistryHook` 实现即可无侵入接入。

## 验证

- 单元测试（`internal/desktop/codex_models_sync_test.go`、`internal/desktop/claude_models_sync_test.go`）覆盖：Codex 与 Claude 候选模型过滤规则、元数据与推理等级映射、严格不覆盖 CPA 内置模型、第三方 Anthropic 兼容源（`IsCompat: true`）隔离、Codex/Claude 共存隔离、同步回调场景下的防重入与防死锁、多账号与热重载兼容、缓存刷新增量同步及网络失败回退。
- 运行 `go build -mod=readonly ./...`、`go vet -mod=readonly ./...`、`go test -mod=readonly -count=1 ./...` 全量验证。
