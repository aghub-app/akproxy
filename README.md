<p align="center">
  <img src="build/icon-round.png" width="128" height="128" alt="akproxy 图标">
</p>

<h1 align="center">akproxy</h1>

<p align="center">
  <strong>别为同一件事付两次钱。</strong><br>
  把你已有的 AI 订阅和 API 来源收进本机代理，直接接到 Claude Code、Codex、OpenCode、Pi 或任何兼容 OpenAI / Anthropic 接口的工具上。
</p>

<p align="center">
  <a href="https://github.com/aghub-app/akproxy/releases">下载</a> · <a href="#快速开始">快速开始</a> · <a href="#docker-与服务端-experimental">Docker (Experimental)</a> · <a href="#开发">开发</a> · <a href="README.en.md">English</a>
</p>

<p align="center">
  <a href="https://github.com/aghub-app/akproxy/releases"><img src="https://img.shields.io/github/v/release/aghub-app/akproxy" alt="最新版本"></a>
  <a href="https://github.com/aghub-app/akproxy/actions/workflows/macos-dmg.yml"><img src="https://img.shields.io/github/actions/workflow/status/aghub-app/akproxy/macos-dmg.yml?label=release" alt="Release 构建状态"></a>
  <a href="https://github.com/aghub-app/akproxy/releases"><img src="https://img.shields.io/github/downloads/aghub-app/akproxy/total" alt="下载量"></a>
  <a href="https://github.com/aghub-app/akproxy/stargazers"><img src="https://img.shields.io/github/stars/aghub-app/akproxy" alt="GitHub Stars"></a>
</p>

akproxy 是一个跨平台桌面应用（macOS / Windows / Linux），基于 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)。不用手写代理配置，也不用把工具原有配置改乱：

- **10 家订阅 + 第三方 API 来源**：支持 Codex、Claude、Gemini、Grok、Kimi（中文站 / 国际站）、Devin、Meta、GitHub Copilot、OpenCode Go、Command Code Goat，也支持从 `models.dev` 模板或手动添加 OpenAI / Anthropic 兼容来源；同服务可登多账号轮询，应用内与系统状态栏可直接看实时额度。
- **终端一键启动，不改原配置**：装好后可直接在终端运行 `akproxy claude`、`akproxy codex`、`akproxy opencode`、`akproxy pi`；配合 `akproxy model` 切默认模型、`akproxy usage` 查额度。退出终端后原有工具配置保持原样。
- **标准本机接口**：默认监听 `http://127.0.0.1:8317/v1`，同时支持 OpenAI 与 Anthropic 两种协议格式，关掉主窗口后仍可在系统状态栏后台运行。

## 快速开始

1. 前往 [**Releases**](https://github.com/aghub-app/akproxy/releases) 下载安装包（macOS 通用包、Windows / Linux amd64）。macOS 拖入「应用程序」打开即可。
2. 在「订阅」或「API 来源」里接入你的账号。
3. 切回「接入」页：复制终端启动命令，或复制代理地址与密钥填进你的工具。

### Windows 与 Linux 安装和升级

在 [Releases](https://github.com/aghub-app/akproxy/releases) 选对应版本，按同一页的 `SHA256SUMS` 核对文件。新安装包首次发布前，旧版仍用带 `-full` 的完整包。无 `-full` 的 Windows ZIP 和 Linux tar.gz 仅供应用内更新。

- **Windows 10+ x64** 双击 `akproxy-windows-amd64-setup.exe`，从开始菜单启动。当前未签 Authenticode，系统可能提示未知发布者。缺少 WebView2 时需要联网。退出托盘后可重新运行安装器更新桌面和 CLI，或从「已安装的应用」卸载。应用内更新仅更新桌面和插件引擎。用户命令目录需支持命名数据流（如 NTFS）。遇到未受管的旧命令时先核对并移走该文件，再重启应用。也可直接运行安装目录里的 `akproxy-cli.exe`。
- **Ubuntu 24.04 / Debian 13 amd64** 在下载目录运行 `sudo apt install ./akproxy-linux-amd64.deb`，从应用菜单打开。退出后用新版文件重复安装即可升级，用 `sudo apt remove akproxy` 卸载。命令在 `/usr/bin/akproxy`，从旧包迁移时用 `type -a akproxy` 检查是否有旧命令优先。托盘显示需要桌面环境支持 StatusNotifier。
- **其他 Linux amd64** 可将 `akproxy-linux-amd64-full.tar.gz` 解压至可写目录，保留两个文件在一起，运行 `./akproxy`。需要兼容的 glibc、GTK 4、WebKitGTK 6.0、D-Bus 和可用的 WebKit 沙箱。升级 CLI 时一起替换两个文件。

## Docker 与服务端 (Experimental)

> [!WARNING]
> **实验性功能（Experimental），请自行承担风险（use it at your own risk）。**
>
> Server / Docker 模式目前处于实验阶段，安全边界与远程订阅登录仍在持续完善中。**请勿将管理端口或代理端口直接暴露到公网。** 如需公网访问，务必在反向代理层（Nginx / Caddy / Cloudflare Access 等）配置整站鉴权与 HTTPS，或仅通过 SSH 隧道 / 内网使用。

预构建多架构镜像（`linux/amd64`、`linux/arm64`）随公开 Release 发布至 `ghcr.io/aghub-app/akproxy`（正式版用 `latest`，预览版可设 `AKPROXY_IMAGE_TAG=rc`）。

```sh
export AKPROXY_WEB_TOKEN="$(openssl rand -hex 32)"
docker compose pull && docker compose up -d
```

- 管理页默认监听 `http://127.0.0.1:8080`（用户名任意，密码即 `AKPROXY_WEB_TOKEN`），代理监听 `http://127.0.0.1:8317/v1`。
- 若经 HTTPS 反向代理或自定义域名/路径对外提供服务，启动前设置 `AKPROXY_PUBLIC_URL`（如 `https://api.example.org/relay`），接入页和 OpenAPI 文档会自动对齐该地址。
- 完整环境变量、反向代理配置与安全边界见 [docs/adr/wails-server-mode.md](docs/adr/wails-server-mode.md)。

## 开发

需要 Go 1.27.5、Node.js、pnpm 与 Wails `v3.2.0` CLI：

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
wails3 task dev      # 启动开发环境
wails3 task build    # 构建应用
go test ./...        # 运行测试
```

发版与打包见 [docs/releasing.md](docs/releasing.md)，产品规范见 [docs/spec.md](docs/spec.md)。

## 致谢与协议

底层协议转发、登录与多账号调度由 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 提供。

MIT License · 问题与建议请提 [GitHub Issues](https://github.com/aghub-app/akproxy/issues)。
