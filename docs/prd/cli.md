# 命令行

## 用户与目标

桌面用户在终端查看额度、选择模型和启动编程工具。自部署用户在容器内执行同一条命令，或从自己的电脑管理 Server 并在本机运行编程工具。脚本与交互用户看到同一宿主的即时状态。代理停止时仍可管理宿主。

## 连接与结果

- deb 由包管理器提供系统命令。其他桌面包自动安装当前实例的独立命令，无需管理员权限。版本相同保留，开发版每次替换，失败时 toast 提示。Windows 支持占用时替换和失败回滚，安装版保留未受管命令。
- 默认发现当前用户、当前实例的宿主。可用 `--config-dir` 或 `AKPROXY_CONFIG_DIR` 指定根目录。未连接时只有帮助、版本和补全可用。命令不会创建宿主、初始化配置或直接管理本机文件中的服务数据。
- `--server URL` 优先于 `AKPROXY_SERVER`。管理口令从 `AKPROXY_WEB_TOKEN`、`--token-env VAR` 或 `--token-stdin` 读取。管理与远程代理地址使用非回环 HTTP 时需显式指定 `--allow-insecure-http`。不要在参数或 URL 中传管理口令。
- 结果写 stdout，错误和授权提示写 stderr。`--json` 提供机器可读结果。错误按 `--lang`、`AKPROXY_LANG` 或系统语言呈现。人类可读输出过滤控制字符。确认操作在非交互模式必须传 `-y` 或 `--yes`。
- `-v`、`--version` 仅输出版本和换行。`version [--json]` 包含构建信息。支持 `-h`、`--help` 和 `completion bash|zsh|fish|powershell`。

## 操作与验收

1. `status` 查看宿主及实际监听。`start`、`stop`（需确认）、`restart`、`port-fix` 只操作代理。`log` / `logs` 支持 `--path` 和 `-n`。`doctor` 检查配置、监听、模型及终端工具，异常退出 1。
2. `setting` / `settings` / `config` 支持 `list`、`get KEY`、`set KEY VALUE`、`set KEY=VALUE ...`、`reset KEY`、`validate`。写前校验整批输入，每个文件至多保存一次，监听改变时至多重启一次。地址中的凭据不回显。设置页与命令并发保存时，仅合并本次编辑的偏好与密钥，保留其他操作新增的密钥，已撤销的密钥不能因旧页面保存而恢复。
3. `key` / `keys` 支持 `list [--reveal]`、`add [--label TEXT] [--value-stdin|--value-env VAR]`、`label REF TEXT`、`rotate REF` 和 `rm REF`。未提供值则生成。默认列表对少于 16 个字符的密钥完全遮蔽，仅显式 `--reveal` 返回明文。修改按唯一标签或至少六位 SHA-256 前缀定位，拒绝有效序号和歧义。纯数字标签与其他密钥的序号或摘要冲突时拒绝选择，可用 `sha256:` 前缀明确指定摘要。轮换和删除需确认，禁止删除最后一把。
4. `source` / `sources` 只管理手动和模板来源。支持 `list`、`show ID`、`templates [--refresh]`、`add --base-url URL|--template ID`、`refresh ID`、`rm ID`（需确认）。详情不探测上游，损坏文件不得覆写。来源与订阅密钥通过 `--api-key-env VAR` 或 `--api-key-stdin` 提供。
5. `login SERVICE` 或 `account login SERVICE` 使用对应订阅流程。Server 登录展示授权链接并接受完整回调地址（可用 `--callback-url`），或展示设备码和链接。`kimi.ai` 默认选择国际站 `kimi-ai`，显式 `--site` 优先。桌面宿主的 CLI 会话也会发布 Kimi 两站和 Grok 的设备码及链接，桌面界面继续使用原生登录。Key 计划直接提交。取消或超时释放登录槽。`account` / `accounts` 还支持 `list [SERVICE]`、`show ID`、`reauth ID`、`refresh ID`、`rm ID`（需确认）。重新授权只更新原站点同一账号，拒绝缺少稳定身份的旧 Kimi 时间戳文件。
6. `usage [SERVICE]` 由宿主查询，保留额度显示偏好及 JSON 顶层数组。`models [--filter PATTERN]` 查询实时目录。`model` 在交互终端用 gum filter 选择，支持 `get`、`set ID` 和 `clear`。仅保存终端默认模型，取消、无模型或连接失败不改已有选择。
7. `connect` 与 `env` 显示接入地址，只有 `--reveal` 输出密钥，未授权的环境导出省略密钥变量。`agent list` / `agents` 检测本机工具，`agent inspect NAME` 预览接入信息。
8. `claude`、`codex`、`opencode`、`pi` 从所连宿主取得代理地址、选中密钥和全量模型。默认第一把，`--client-key` 可指定序号、标签或摘要。启动器后全部参数（含 `--help`）保持原样。保留显式模型、已保存有效模型、工具偏好依次选择的顺序。不得修改原生配置或把管理口令传给工具，Pi 继续继承会话、扩展与偏好。脚本可直接读取工具的退出码，工具退出时 CLI 不额外打印错误。找不到程序或启动失败时退出 1，并分别报告 `CLI_AGENT_MISSING` 或 `CLI_AGENT_FAILED`。细节见 [启动环境](../adr/cli-launch-env.md)。

## 范围

只有桌面与 Server 两种宿主。容器健康检查继续使用管理端的 `/health`。插件管理、导入和独立运行代理不在命令范围内。
