# 命令行

## 问题

编程工具要指向本机代理。桌面窗口能复制地址和密钥，但用户还要自己打开终端、自己导出变量。本机上应该有一条 `akproxy` 命令，选出模型后直接把 Claude Code 或 Codex 指到这个代理。

## 用户

使用这台电脑的一个人。命令和窗口共用应用自己的数据目录。

## 用户故事

- 我打开应用后，终端里就有 `akproxy`，不用自己拷贝二进制，也不用管理员权限，也不用在设置里手动开关。
- 我直接运行 `akproxy claude`、`akproxy codex`、`akproxy opencode` 或 `akproxy pi`，无需先选模型；启动时自动从本机代理拉取全部可用模型注入对应工具原生的模型列表，我在工具内随时切换模型。我在命令后面写的参数原样传给对应的 CLI。
- 我仍可按需运行 `akproxy model`，在终端查看可用模型 ID 或选一个作为默认启动模型。
- 本机没有 akproxy 应用或代理没有可用模型时，命令报错，不自己把代理拉起来。

## 当前交付

这一步只接通命令解析、启动环境的组装、以及命令的安装。

- 安装包带有当前平台的 `akproxy` 命令行程序，和桌面程序分开。
- 命令行是内置基础能力，设置页不再提供开关或独立「命令行」标签。应用每次启动自动自检：版本一致就保留已安装的命令，对不上就删掉再装；开发版本每次只覆盖自己的命令。macOS 本地开发包使用 `akproxy-dev`，首页显示和复制的命令也使用该名称。
- 安装失败时 toast 报错。
- `akproxy claude`、`akproxy codex`、`akproxy opencode`、`akproxy pi` 启动时实时从本机代理拉取 `/v1/models`，把全部可用模型注入各工具原生的模型列表（不修改用户原有的 Claude、Codex、OpenCode 或 Pi 配置文件），并使用第一把客户端密钥启动对应程序；后面的参数原样传过去。本机没有那个程序时失败，不自动安装。
- 不再要求先运行 `akproxy model`。初始默认模型依次优先采用：用户传入的 `--model`/`-m`、`cli.json` 中已保存且仍在列表中的模型、按工具偏好自动选出的首项（Claude 优先 `claude-*`，Codex 优先 `codex`/`gpt-*`，其余取列表首项）。代理不可达或模型列表为空时报错。
- `akproxy model` 保留为可选命令：从本机代理读取模型列表，用 gum filter 的实时模糊搜索界面查看或选定默认模型并写入 `cli.json`。取消不改已有选择。服务没在听时失败，不启动代理。
- `akproxy usage [服务] [--json]`：直接读取应用目录中已保存的订阅凭据（不要求本机代理处于运行状态），并发查询全部十家订阅账号的实时套餐、进度条百分比、重置时间与额外积分（遵循 `app.json` 中的百分比与重置时间显示偏好）；支持按服务名筛选（如 `akproxy usage copilot`）与 `--json` 机器可读输出，不暴露明文 API Key 或令牌。

## 之后再做

- 创建并保管界面上看不到的客户端密钥。模型列表和启动出去的 CLI 都改用这把密钥。

## 非目标

- 命令自己启动代理。
- 为 Grok、Gemini、Kimi、Devin、Meta 提供子命令。
- 每个 CLI 各记一个模型。
- 安装时弹出管理员密码。

## 验收

1. 应用每次启动自动自检并安装/同步对应版本的命令到用户 PATH（版本一致保留，对不上或开发版覆盖安装），设置页无命令行开关。旧版 `app.json` 中的 `cliEnabled` 为 false 时也执行自检，保存其他偏好不改变该旧值。
2. 安装失败时出现错误 toast。
3. `akproxy model` 在服务可用时用 gum filter 列出并支持模糊搜索模型。确认后 `cli.json` 只有所选 `model.id`，并在终端打出这个 id。取消、连接失败或没有模型时不改已有选择。
4. `akproxy claude`、`codex`、`opencode`、`pi` 无需 `cli.json` 即可启动：实时拉取模型列表并注入各工具原生模型选择器，未保存默认模型时按工具智能选首项，已保存且仍在列表时优先用 `cli.json`，额外参数原样放在后面。代理不可达、模型为空或找不到程序时失败。
5. Claude 通过临时 `--settings` 注入 `modelPicker` 全量模型（`replaceBuiltInOptions: true`）与本机代理环境；Codex 通过临时 `-c model_catalog_json=...` 叠加全量目录和 `-c` provider（密钥不进参数，不复制也不改动 `~/.codex`）；OpenCode 通过 `OPENCODE_CONFIG_CONTENT` 注入全量 `models`；Pi 通过临时 `PI_CODING_AGENT_DIR` 写入全量 `models.json` 并继承 `~/.pi/agent` 已有扩展/会话/非模型设置（优先软链，Windows 免开发者模式时目录建 NTFS Junction、文件优先硬链，极端无法链接时用 `--session-dir` 保住会话、其余内容防环复制），退出自动清理且不改动用户原文件。
