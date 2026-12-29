<p align="center">
  <img src="build/icon-round.png" width="128" height="128" alt="akproxy 图标">
</p>

<h1 align="center">akproxy</h1>

<p align="center">
  <strong>别为同一件事付两次钱。</strong><br>
  把已有的 Codex、Claude、Gemini、Kimi、Grok、Devin 订阅接到只认 OpenAI 接口的编程工具上。
</p>

<p align="center">
  <a href="https://github.com/aghub-app/akproxy/releases">下载</a> · <a href="#安装">安装</a> · <a href="#docker-自部署">Docker</a> · <a href="README.en.md">English</a>
</p>

<p align="center">
  <a href="https://github.com/aghub-app/akproxy/releases"><img src="https://img.shields.io/github/v/release/aghub-app/akproxy" alt="最新版本"></a>
  <a href="https://github.com/aghub-app/akproxy/actions/workflows/macos-dmg.yml"><img src="https://github.com/aghub-app/akproxy/actions/workflows/macos-dmg.yml/badge.svg" alt="Release 构建状态"></a>
  <a href="https://github.com/aghub-app/akproxy/releases"><img src="https://img.shields.io/github/downloads/aghub-app/akproxy/total" alt="所有 Release 的下载量"></a>
  <a href="https://github.com/aghub-app/akproxy/stargazers"><img src="https://img.shields.io/github/stars/aghub-app/akproxy" alt="GitHub Stars"></a>
</p>

akproxy 基于 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)。浏览器里登录，代理在本机跑起来。工具只看到一个地址和一把客户端密钥。

## 快速开始

1. 按下方的[安装说明](#安装)下载对应系统的版本。
2. 打开 akproxy，在侧边栏选一个上游，点登录并在浏览器完成授权。
3. 点右上角「启动」，从首页「接入」复制 `.env` 或 SDK 示例到编程工具。

首次打开会生成一把客户端密钥，默认地址是 `http://127.0.0.1:8317`；首页会把当前地址和密钥填进接入示例。

## 功能

- 🖥️ **桌面应用** — macOS、Windows、Linux，界面跟着系统浅色或深色走
- 🚀 **启动和停止** — 一个按钮，服务说开就开，说停就停
- 🔐 **浏览器登录** — Codex、Grok、Claude、Gemini、Kimi（中文站和国际站）、Devin
- 👥 **多个账号** — 同一个上游可以登多个号，请求默认按轮询分出去
- ⚡ **改完就生效** — 客户端密钥、出站代理、路由，改完即用
- 🔌 **把工具接进来** — 首页给出 `.env` 和 OpenAI、AI SDK、LangChain 的示例
- 🧪 **当场试一次** — 首页「测试」里有模型列表和两种生成接口的 curl 示例，可按模型支持情况测试
- 💾 **自己的一份数据** — 配置和账号都在这个应用自己的目录里

## 安装

### 下载 Release（推荐）

1. 打开 [**Releases**](https://github.com/aghub-app/akproxy/releases)
2. 下载对应系统的包：
   - **macOS**：通用包（Apple 芯片和 Intel）
   - **Windows / Linux**：amd64
3. macOS 把 `akproxy.app` 放进「应用程序」再打开

macOS 发布流程会对包签名并公证。自己在本地构建的是 ad-hoc 签名。

### 从源码构建

见下面的[开发](#开发)。

## Docker 自部署

预构建多架构镜像（`linux/amd64` / `linux/arm64`）随公开 Release 发布至 `ghcr.io/aghub-app/akproxy`（正式版用 `latest`，预览版用 `AKPROXY_IMAGE_TAG=rc`）。在仓库根目录执行以下命令，请把首次生成的管理口令存入密码管理器，后续更新时复用：

```sh
export AKPROXY_WEB_TOKEN="$(openssl rand -hex 32)"
printf '%s\n' "$AKPROXY_WEB_TOKEN"
docker compose pull && docker compose up -d
# 若需从本地源码构建，改为：docker compose up -d --build
curl http://127.0.0.1:8080/health
```

- 打开 [管理页](http://127.0.0.1:8080)，用户名任意，密码用上面的管理口令。添加订阅或 API 来源后，到「接入 → API」复制代理地址和**客户端密钥**。默认代理地址为 `http://127.0.0.1:8317/v1`，与管理页分开鉴权。
- Compose 只向宿主机回环发布两个端口。在 VPS 上部署时，可在个人电脑运行 `ssh -N -L 8080:127.0.0.1:8080 -L 8317:127.0.0.1:8317 user@vps`。使用域名时须以 HTTPS 反代整个管理站点，保留 Host、转发 WebSocket 升级并覆盖整站鉴权。Wails 的 `/wails/events` 不受内置 Basic 保护。可设置 `AKPROXY_WEB_ORIGINS=https://admin.example.org`，多个来源用逗号分隔。不要将后端端口直接暴露在公网。
- 代理监听全部接口时，接入页默认使用管理页的主机名和代理的实际协议、端口。若对外地址不同，在启动前设置 `AKPROXY_PUBLIC_URL=https://api.example.org/relay`（也可带末尾 `/v1`）。接入页会显示 `https://api.example.org/relay/v1`。请让反代将 `/relay/` 下的请求去掉前缀后转给 8317，包括 `/docs` 和 `/openapi.json`。此变量不配置端口映射或反代，地址中勿放凭据、查询参数或片段。
- 验证码在当前网页显示。在新标签页完成授权，若弹窗要求粘贴回调，复制最后跳转到本机的完整地址，即使该页面无法访问也可继续。不要把链接或验证码发给他人。Kimi 选择账号所在的站点。若无法确认是同一账号，原文件会保留，可另行添加。
- 命名卷挂载在 `/data`，配置和凭据位于 `/data/akproxy`。备份时保护好整个卷，勿用 `docker compose down -v`。改用宿主目录时须让 UID/GID 10001 可写。镜像首次按 `AKPROXY_HOST=0.0.0.0` 初始化代理，之后优先使用保存的监听设置。修改代理端口时同时调整映射和客户端地址。

也可用 `wails3 task build:server` 构建或 `wails3 task run:server` 直接启动。独立程序管理面默认 `localhost:8080`，通过 `WAILS_SERVER_HOST`、`WAILS_SERVER_PORT` 修改。监听非回环必须配置口令，只有在已由可信反代完整鉴权并隔离后端时才考虑 `AKPROXY_WEB_NO_AUTH=1`。详见[架构与安全边界](docs/adr/wails-server-mode.md)。

## 使用

### 把编程工具指过来

服务在跑的时候，打开首页的「接入」：

- 复制 `.env`，或在 SDK 示例卡片里切换并复制
- `OPENAI_BASE_URL` 带 `/v1`
- 密钥默认遮住。复制出去的是真实密钥

要自己发一条请求，切到「测试」，复制 curl。

### 服务

- **启动 / 停止 / 重启**：右上角只有一个按钮，圆点表示是否在跑
- **监听地址或端口**：修改后要重启服务才会使用新地址
- **退出应用**：服务一起停。没有菜单栏常驻

数据在系统用户配置目录的 `akproxy/` 里。macOS 是 `~/Library/Application Support/akproxy`：`config.yaml` 保存服务设置和手写上游，`sources.json` 保存 Key 订阅和 API 来源，`auths/` 保存登录账号。

## 开发

需要 Go 1.26、Node.js、pnpm，以及本机的 Wails 构建依赖。Go 和前端 runtime 固定为 Wails `v3.2.0`。

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
wails3 task dev
```

开发时界面由 Vite 提供：`http://127.0.0.1:9245`。

```sh
wails3 task build       # 绑定、前端、应用。macOS 得到 build/bin/akproxy.app
go test ./...
wails3 task package     # macOS 另生成 DMG
```

上面的开发与构建任务会先生成绑定、安装前端依赖并构建前端，供 Go 嵌入。本地版本是 `dev`，不检查更新。

推送 `vMAJOR.MINOR.PATCH` 会打 macOS 通用包和 Windows、Linux 的 amd64 包，并开一个草稿 Release。签名和公证见 [docs/releasing.md](docs/releasing.md)。

## 致谢

akproxy 建在 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 上。登录、转发和多账号是它在做。这个仓库是包住它的桌面应用。

## 支持

- [GitHub Issues](https://github.com/aghub-app/akproxy/issues)
