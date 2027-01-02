# 命令行启动编程代理的环境

状态：已接受

## 背景

`akproxy claude`、`akproxy codex`、`akproxy opencode` 和 `akproxy pi` 将本机工具接入所连宿主的代理，并在启动时把全部可用模型填进工具原生的模型列表，让用户直接运行一条命令就能开始并在工具内自由切换模型，不必先运行 `akproxy model`。产品要求不改 `~/.claude`、`~/.codex`、`~/.pi` 和 OpenCode 自己的配置文件，参数原样往后传。请求用宿主选定的客户端密钥（默认第一把）。本机没有对应程序时只报错，不替用户安装。查找程序的登录 shell 和工具子进程都清除管理口令（含 `--token-env` 指定的变量）与继承的 `AKPROXY_CLI_KEY`，只有需要该变量的工具重新注入本次选中的密钥。

## 决定

- 工具直接继承终端输入和输出。为让脚本能区分工具自身的错误和启动失败，启动器保留子进程的退出状态，跳过 CLI 错误渲染。因信号终止且无退出码时统一返回 130。
- 四条启动命令在启动前实时请求所连宿主的代理 `/v1/models` 获取当前可用模型列表；应用未初始化或代理不可达、返回空列表时直接报错，不自己启动代理。
- `cli.json`（`{ "model": { "id": "..." } }`）改为**可选**默认模型：若存在且仍在当前模型列表中则优先作为初始模型；否则按工具偏好自动选默认模型（Claude 优先 `claude-*` 中的 sonnet/opus，Codex 优先 `codex`/`gpt-*`，其余取列表首项）。用户显式传入 `--model`/`-m` 时不再重复前置默认模型参数。
- **Claude**：创建临时目录（进程退出后清理），写入 `0o600` 的 `settings.json`，包含 `modelPicker`（`replaceBuiltInOptions: true` + 全量 `options`）以及 `env`（`ANTHROPIC_BASE_URL`、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_MODEL` 及按模型列表匹配的 Opus/Sonnet/Haiku 别名与子代理回退），同时设置进程环境变量并清掉 `ANTHROPIC_API_KEY`。通过 `--settings <临时文件>`（并在未显式传 `--model` 时附加 `--model <默认模型>`）启动 `claude`，既能在 `/model` 中列出全部代理模型，又能在不改 `~/.claude/settings.json` 的前提下压过用户旧的 `env`。
- **Codex**：创建临时目录写入符合 Codex catalog schema 的 `catalog.json`（含全量 `models`），退出后清理。通过 `-c model_provider=akproxy`、`model_providers.akproxy.*`、`model_catalog_json="<临时文件>"`（以及未显式传 `-m`/`--model` 时的 `-c model=...`）直接叠加在用户原有 `~/.codex/config.toml` 上，无需复制 `~/.codex`，保留用户既有会话、MCP 与规则；密钥仅经 `AKPROXY_CLI_KEY` 环境变量传递。
- **OpenCode**：配置仍在本次进程的 `OPENCODE_CONFIG_CONTENT` 环境变量里，provider 用 `@ai-sdk/openai-compatible`，地址带 `/v1`，将全部可用模型写入 `provider.akproxy.models`，`model` 设为 `akproxy/<默认模型>`，不写磁盘文件。
- **Pi**：本次进程使用临时目录作为 `PI_CODING_AGENT_DIR`，退出后清理。若 `~/.pi/agent` 存在，优先软链除 `models.json`/`settings.json` 外的已有内容（扩展、主题、会话等）；Windows 未开启开发者模式导致软链不可用时，目录改建免权限的 NTFS Directory Junction、单文件先尝试硬链再退回流式复制；若连目录联接也不可用，绝不复制 `sessions/`，改通过 `--session-dir` 直指用户原会话目录，其余内容防环复制。并合并原 `settings.json` 的非模型偏好，再写入包含全量模型的 `models.json` 与指向 `akproxy` 的 `settings.json`。`apiKey` 写成 `$AKPROXY_CLI_KEY`，不修改 `~/.pi`。
- 查找顺序：复用 `desktop.FindBinary`，先走标准库 `exec.LookPath`（原生尊重全平台 `PATH` 与 Windows `PATHEXT`），未命中再按绝对路径扫描 login-shell `PATH` 及常见用户/包管理器安装目录（含 `~/.local/bin`、`~/.claude/local`、`~/.opencode/bin`、`%APPDATA%\npm` 等），与桌面首页 Agent 检测保持同一口径；找不到就失败。
- `akproxy model` 保留为可选的终端查看/固定默认模型命令，选择界面见 `cli-model-picker.md`。

## 备选

- 每次为 Codex 复制整个 `~/.codex` 目录。会丢失当前会话回写且拷贝大目录较慢；直接用 `-c model_catalog_json=...` 叠加即可做到零拷贝且不改动原配置。放弃。
- 把密钥和模型直接写进 `~/.claude/settings.json` 或 `~/.codex/config.toml`。会污染用户自己的原生配置，退出后残留。放弃。
- 强迫用户每次首次使用前先跑 `akproxy model`。增加额外步骤，且工具内 `/model` 看不到代理里其他模型。放弃。

## 验证

- 实时模型拉取、无 `cli.json` 时的智能默认选择、显式 `--model` 透传、以及四条命令各自的模型清单注入与清理不伤及用户目录，由 `go test ./internal/cli/` 覆盖。集成验证使用临时替身检查子进程实际收到的参数与环境。
