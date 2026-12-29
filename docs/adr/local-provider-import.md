# ADR: 从本机 Magpie 与 CC-Switch 一键检索并选择导入供应商

## 上下文

许多使用 akproxy 的开发者本机已经使用 **Magpie**（`~/.config/magpie/providers.json`）或 **CC-Switch**（`~/.cc-switch/cc-switch.db`，老版本为 `~/.cc-switch/config.json`，支持 `CC_SWITCH_CONFIG_DIR` 覆盖）配置了多个第三方中转站或官方 API Key。逐条手工复制 Base URL 与 API Key 到「手动添加」流程繁琐且容易出错。

同时，akproxy 已有两个关键约束：
1. **明文上游 API Key 绝不暴露给渲染层**（Wails 前端只能看到脱敏标识与候选 ID）。
2. **跨平台构建不引入 CGO 依赖**（Windows / macOS / Linux 均需稳定交叉/原生构建），且不得破坏用户手写的 `config.yaml`。

## 决定

1. **后端扫描与内存暂存（不跨边界传明文密钥）**
   - `Runtime.ScanLocalProviders()` 在 Go 侧读取本机 Magpie 与 CC-Switch 配置，将明文密钥暂存在后端内存映射（`candidateID -> localImportSecret`），仅向前端返回不含明文密钥的 `LocalImportCandidate`（确定性哈希 ID、来源工具、名称、清洗后的 Base URL、脱敏 Key、协议提示、`alreadyAdded` 状态）。
   - `Runtime.ImportLocalProviders(ids)` 仅接收前端勾选的候选 ID 列表，在后端取出对应密钥并复用现有的 `putSource` + `ProbeCustomEndpoint` 探测与提交链路，仅写入 `sources.json` 并热重载，不改动 `config.yaml`。

2. **纯 Go 只读 SQLite 读取 CC-Switch**
   - CC-Switch 当前版本以 SQLite（`cc-switch.db`）作为唯一事实来源，可能开启 WAL 模式。使用 `modernc.org/sqlite` 以只读模式（`mode=ro&_busy_timeout=1000`）查询 `providers` 表，零 CGO 且兼容 WAL；若数据库不存在则回退读取老版本 `config.json`。
   - 对 `codex` 条目使用 `github.com/pelletier/go-toml/v2` 解析 `settings_config.config` 中的 `base_url`。

3. **严格过滤与批量容错**
   - 跳过无 API Key、无有效远程 URL、Magpie `hidden: true`、CC-Switch 托管 OAuth（`github_copilot` / `codex_oauth` / `xai_oauth` 或 `githubcopilot.com`），以及所有回环/本机地址（`localhost`、`127.0.0.1`、`0.0.0.0`、`::1`、`*.local`），避免代理死循环。
   - 批量导入采用有界并发（最多 4 并发探测）并按条目隔离结果（`imported` / `skipped` / `failed`），单条鉴权失败或超时不阻断其余条目。

## 替代方案与权衡

- **手写 SQLite 文件格式解析器**：虽零依赖，但在 WAL 模式下无法可靠读取最新提交记录，易导致漏读或读到陈旧数据；`modernc.org/sqlite` 已在间接依赖树中且成熟稳定。
- **直接免探测导入模型清单**：Magpie/CC-Switch 记录的模型清单可能已过期或协议与 CLIProxyAPI 不一致，复用现有探测流程可确保导入即用且与「手动添加」语义一致。
