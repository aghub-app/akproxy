# 把随附的命令行装进用户 PATH

状态：已接受

## 背景

`akproxy claude` 这类命令要在终端里能敲到。桌面进程从访达打开时，看不到用户终端的 PATH。`/usr/local/bin` 在 macOS 上经常需要管理员权限。产品要求无感安装、失败只 toast，并且直接覆盖已有的同名命令。[桌面安装决策](desktop-installers.md) 为新安装方式增加以下例外。

- deb 直接安装系统命令，不写用户目录和 PATH。
- Windows 安装版保留未标记的同名命令，卸载只回收有匹配标记且内容与随附命令一致的副本。

命令行是单独的程序。macOS 包把它放在 `akproxy.app/Contents/MacOS/akproxy-cli`。Windows 安装包把它放在应用目录的 `akproxy-cli.exe`。开发构建放在 GUI 可执行文件旁边。

## 决定

- 桌面端自动安装命令行，不提供开关。旧版 `app.json` 的 `cliEnabled` 继续读写，缺失时默认 true，值不参与安装决策。
- 每次应用启动都检查已安装的 `akproxy --version`。和当前应用版本一致时只补 PATH，不换二进制。对不上、命令不在或版本读不出来时重新安装。Unix 替换软链，Windows 在安装锁内先暂存新文件，将旧命令移到同目录的 `.old` 备份，主备份占用时使用 `.old-<pid>-<序号>`，提升新文件失败时尝试回滚。恢复和清理都只匹配当前命令的标准备份和编号备份普通文件。开发版本（`dev`）每次启动只覆盖对应开发命令。
- 安装位置是用户主目录的 `.local/bin/akproxy`（Windows 为 `akproxy.exe`）。不请求管理员权限。需要重装时直接替换该位置已有的命令。
- macOS 在 `~/.zprofile` 和 `~/.zshrc` 写入同一段带标记的 PATH。Linux 写 `~/.profile` 和 `~/.bashrc`。Windows 改当前用户的 PATH 注册表，仅在新增目录时记录 `.akproxy-path-added`，卸载不移除已有的 PATH 条目。标记不存在才补，避免重复。
- 用 `.local/bin/.akproxy-cli` 标记这次安装。移除时只删标记指向的命令和我们写入的 PATH 段。没有标记时不删用户自己的文件。
- 找不到随附二进制、目录写不了或 PATH 写不了时，启动不中断。渲染层通过 `CLIStatus` 读取本次安装错误并显示 toast。

## macOS 开发包隔离

同名开发包与正式包曾共用 Bundle ID。按名称查找窗口可能启动应用程序目录里的正式版，两个实例还会争用账号数据库、端口与命令行链接。macOS 本地构建以 `akproxy-dev` 为应用、可执行文件、配置目录和 CLI 的名称，Bundle ID 为 `com.wails.akproxy.dev`。开发任务直接执行构建目录中的开发二进制，缺失就报错。按绝对路径检查窗口。发布构建保留 `com.wails.akproxy` 和原包结构。

两个版本共用用户的 PATH 目录，安装链接和安装标记独立。开发配置首次创建时使用回环端口 18317，后续遵守各自保存的端口和进程级 `AKPROXY_PORT`。不复制或迁移正式凭据。

## 备选

- 链接到 `/usr/local/bin`。终端默认就能找到，但经常要管理员密码，放弃。
- 只在应用自己的进程 PATH 里放命令。访达启动的进程改不了已经打开的终端，放弃。
- 安装失败就弹系统对话框。产品要求 toast，放弃。

## 后果

- 新开的终端才能看到 PATH 变化。已经开着的终端要重新加载 shell 配置。
- 覆盖会换掉 `.local/bin` 里原来的 `akproxy`。原文件无法自动恢复。
- Windows 安装包必须带上 `akproxy-cli.exe`，否则每次启动都会报找不到随附程序。

## 验证

- 临时主目录上的安装、重复安装、覆盖、版本一致时保留、版本不一致和开发版本时替换、安装标记与移除逻辑，以及没有标记时保留外来文件，由 `go test ./internal/desktop/` 覆盖。
