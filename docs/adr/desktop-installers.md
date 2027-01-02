# 使用 Wails 3.2.0 现有桌面打包任务

状态：已接受

## 决定与边界

复用项目 Taskfile 编译的桌面、CLI 和 Rust 引擎。以下依据均来自项目锁定的 Wails v3.2.0。版本来自同一次构建，不为安装包另编一份桌面程序。安装格式与旧更新协议分开演进。

- [Windows 任务](https://github.com/wailsapp/wails/blob/v3.2.0/v3/internal/commands/build_assets/windows/Taskfile.yml) 默认走 NSIS，支持 user scope。复用 generate syso、generate webview2bootstrapper 和 makensis，项目模板固定当前用户 Programs 目录、HKCU 和开始菜单。保留完整 SemVer 文本，数值资源用四段数字。MSIX 的身份、签名和文件所有权不符合当前可写目录更新方式。按照 [Microsoft 分发指南](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/distribution) 检查两级 WebView2 登记，缺失时调用引导器并复查。
- 不沿用模板的递归删除或任意目标目录。已有卸载登记时，覆盖或卸载前仍要核对桌面、CLI、卸载器的产品名和占用状态，以及开始菜单快捷方式的目标。发现冲突即停止。卸载在原有命令锁内核验[用户命令自身的归属](cli-path-install.md)，不依赖安装目录中当前版本的 CLI。无法确认时保留文件，真实占用和删除错误仍阻止卸载并提示重试。Wails 更新仅替换桌面和引擎，添加或同步 CLI 需重新运行 Setup。系统卸载项显示最近一次 Setup 版本。
- [Linux 任务](https://github.com/wailsapp/wails/blob/v3.2.0/v3/internal/commands/build_assets/linux/Taskfile.yml) 使用 generate .desktop、generate icons 和 tool package -format deb。通过官方内嵌 nFPM 的项目配置声明系统路径、图标和运行依赖。由 apt 管理 /usr/lib/akproxy/akproxy 和 /usr/bin/akproxy，启动不写用户 PATH。按真实可执行文件路径禁用自更新，偏好不丢失。按 [Debian 版本规则](https://www.debian.org/doc/debian-policy/ch-controlfields.html#version) 用 ~rc.N 排在正式版之前。仅为固定桌面程序提供 WebKit 沙箱所需的 AppArmor userns 配置，不全局放宽限制。
- [常规 AppImage 命令](https://github.com/wailsapp/wails/blob/v3.2.0/v3/internal/commands/appimage.go#L96-L112) 清空 AppDir，只接收一个应用二进制，无法同时交付独立 CLI。即使手动添加，指向临时挂载目录的用户软链也会失效，旧更新包又不包含整个镜像。支持 companions 的 [另一构建系统](https://github.com/wailsapp/wails/blob/v3.2.0/v3/internal/commands/manifest_appimage.go) 在 Web 项目需[实验开关](https://github.com/wailsapp/wails/blob/v3.2.0/v3/internal/features/wake.go)。不引入另一编译流程、改造 CLI 或重封镜像。其他 Linux 发行版沿用完整 tar.gz，无需 FUSE。
- [内置格式](https://github.com/wailsapp/wails/blob/v3.2.0/v3/internal/commands/tool_package_formats.go) 无 Flatpak。[沙箱](https://docs.flatpak.org/en/latest/sandbox-permissions.html) 还会隔离宿主配置、插件文件和进程，影响 Agent 查找与启动、用户命令安装、控制套接字可见性及对端 PID 校验。直接开放宿主目录或命令执行会削弱隔离，不引入额外打包器或放宽权限。

## 验证与回退

在一次性原生 runner 用同一任务构建 RC 和正式版，比较安装文件与更新包，验证安装、运行、覆盖和卸载。保留原更新文件名、校验规则和两通道。官方链路无法可靠交付时保留该平台原有分发。网站对尚无新包的最新稳定版提供发布页入口。
