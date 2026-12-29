# ADR: 多来源本机 API 供应商扫描与通用两步选择导入

## 上下文

许多使用 akproxy 的开发者本机已经在一个或多个工具中配置了第三方中转站或官方 API Key，常见来源包括：
- **Magpie**（`~/.config/magpie/providers.json`）
- **CC-Switch**（`$CC_SWITCH_CONFIG_DIR` 或 `~/.cc-switch/cc-switch.db`，老版本为 `config.json`）
- **OpenCode**（`$XDG_CONFIG_HOME` / `~/.config/opencode/opencode.json` 与 `$XDG_DATA_HOME` / `~/.local/share/opencode/auth.json`）
- **Claude Code**（`$CLAUDE_CONFIG_DIR` / `~/.claude/settings.json` 中的 `env.ANTHROPIC_BASE_URL` 与 `ANTHROPIC_AUTH_TOKEN`/`ANTHROPIC_API_KEY`）
- **Codex CLI**（`$CODEX_HOME` / `~/.codex/config.toml` 自定义 `[model_providers.*]` / `base_url` 与 `~/.codex/auth.json` 中的 `OPENAI_API_KEY`）

逐条手工复制 Base URL 与 API Key 繁琐且易错；同时向未安装某工具的用户展示固定工具列表也会造成界面噪音与困惑。akproxy 已有两项核心约束：
1. **明文上游 API Key 绝不暴露给渲染层**（Wails 前端只能看到脱敏标识与候选 ID）。
2. **跨平台构建不引入 CGO 依赖**（Windows / macOS / Linux 均需零 CGO 稳定构建），且不得破坏用户手写的 `config.yaml`。

## 决定

1. **可插拔多来源扫描与「仅返回实测来源」契约**
   - `Runtime.ScanLocalProviders()` 依次扫描上述五个本地工具；每个扫描器在配置文件不存在时静默跳过，在文件损坏/不可读时记录局部警告而不阻断其他工具。
   - 返回的 `LocalImportScanResult` 新增结构化 `Origins []LocalImportOrigin`（`id`、`label`、`count`、`importableCount`），**仅包含本机实际存在且至少发现 1 个有效候选项的工具**；未安装或无有效候选项的工具不出现在 `Origins` 中。
   - 前端弹窗采用通用两步流程：第一步仅列出 `scan.data.origins` 中的已检测来源（0 个来源时展示不提及任何具体工具名的通用空状态），第二步按所选来源展示搜索、全选、直播打码列表与批量导入。Server 模式下隐藏入口。

2. **后端内存暂存（不跨边界传明文密钥）**
   - 扫描阶段将明文密钥暂存在后端内存映射（`candidateID -> localImportSecret`），前端仅收到不含明文密钥的 `LocalImportCandidate`（确定性哈希 ID、来源工具、名称、规范化 Base URL、脱敏 Key、协议提示、`alreadyAdded` 状态）。
   - `Runtime.ImportLocalProviders(ids)` 仅接收前端勾选的候选 ID 列表，在后端取出对应密钥并复用现有的 `putSource` + `ProbeCustomEndpoint` 探测与提交链路，仅写入 `sources.json` 并热重载，不改动 `config.yaml`。

3. **零 CGO 只读解析**
   - CC-Switch 的 SQLite 数据库（`cc-switch.db`）可能开启 WAL 模式，使用 `modernc.org/sqlite` 以只读模式（`mode=ro&_busy_timeout=1000`）查询 `providers` 表，零 CGO 且兼容 WAL；数据库不存在时回退读取老版本 `config.json`。
   - 对 CC-Switch `codex` 条目与 Codex CLI 的 `config.toml` 统一使用 `github.com/pelletier/go-toml/v2` 解析 `base_url`。

4. **严格过滤与批量容错**
   - 跳过无 API Key、无有效远程 URL、Magpie `hidden: true`、CC-Switch 托管 OAuth（`github_copilot` / `codex_oauth` / `xai_oauth` 或 `githubcopilot.com`），以及所有回环/本机地址（`localhost`、`127.0.0.1`、`0.0.0.0`、`::1`、`*.local`），避免代理死循环。
   - 批量导入采用有界并发（最多 4 并发探测）并按条目隔离结果（`imported` / `skipped` / `failed`），单条鉴权失败或超时不阻断其余条目。

## 替代方案与权衡

- **平铺展示全部工具的筛选标签**：在扩展到 5 个工具后会导致界面拥挤，且向未安装工具的用户暴露无关名称；改为「先选已检测来源，再选具体条目」的两步流后，界面始终只反映本机实际环境。
- **手写 SQLite 文件格式解析器**：在 WAL 模式下无法可靠读取最新提交记录；`modernc.org/sqlite` 零 CGO 且成熟稳定。
- **直接免探测导入模型清单**：外部工具记录的模型清单可能已过期或协议与 CLIProxyAPI 不一致，复用现有探测流程可确保导入即用且与「手动添加」语义一致。
