# 发布与更新验收

## 分支与 PR 检查

[`CI`](../.github/workflows/ci.yml) 在任意分支推送、目标为 `main` 的 PR 和手动触发时运行。相同工作流和 ref 的新运行会取消旧运行，`main` 上正在执行的任务除外。推送标签只触发 [`release`](../.github/workflows/macos-dmg.yml)。常规 CI 只读仓库，不使用发布凭据。

- 前端和官网分别按各自锁文件安装并构建。前端运行 Node 单元测试、Taste、类型检查和 Vite 构建。Go 作业复用该次构建的 `frontend/dist`，Windows 另在原生检出目录运行 Taste，检查离线画布与样式的换行和字体。
- macOS、Windows 和 Linux 分别运行 `go vet ./...`、`go test -race -count=1 ./...`，并编译桌面程序和 CLI。单个平台失败时其余平台继续。窗口交互和真实托盘显示仍需单独验收。
- 插件检查在同一组原生平台编译锁定的 Rust 动态库，执行 Go 绑定契约、固定版本的社区样本和本地 CPA 测试。同时解包安装包与更新包，运行内置引擎检查。Windows 和 Linux 另测缓存目录冲突修复后的同进程并发加载，并用 Wails 3.2.0 无窗口测试程序从无库版本升级至 RC，再保持旧库加载并升级至正式版。构建和加载方法见 [插件后端](plugins.md)。
- Linux 另跑 Server 竞态测试、无 CGO 的 `server,gtk3` 构建和 Docker 镜像构建。使用仓库固定版本的 Wails 运行 `wails3 task bindings`，新增、修改或删除的绑定都必须随代码提交。Go 模块文件也须保持原样。本地复现 Go 命令时设置 `GOFLAGS=-mod=readonly`，避免将设计工具子模块当作 Go 依赖。

## 桌面插件引擎

`wails3 task build VERSION=1.0.5-rc.1` 或正式版本号会按 `engine/Cargo.lock` 编译引擎，无需先构建开发库。预装 Rust 1.100.0；macOS 用 `rustup target add --toolchain 1.100.0 aarch64-apple-darwin x86_64-apple-darwin` 准备两个目标。三平台沿用 [Scarf 官方桥接测试](https://github.com/ekesti/scarf/blob/0df459596fca9360a19f6bde7568116eb3fbd398/.github/workflows/ci.yml) 的原生 Cargo 构建和 Go 加载验证。上游构建的是示例，实际交付的 cdylib 来自本仓库。

- macOS 以 12.0 为目标合并两份 dylib。DMG 和更新 ZIP 共用一个应用。以同一 Developer ID 依次签引擎、CLI 和主包，再验证、公证、装订。
- Windows 在 Git Bash 中使用 x86_64 MSVC 和静态 CRT，用 objdump 检查依赖、PowerShell 7 创建更新 ZIP。Linux 使用 x86_64 GNU 和系统 glibc。完整包和单文件更新包的桌面程序都内嵌本次构建的库，不要另外复制开发库。升级和缓存边界见 [引擎决策](adr/magpie-runtime.md)。
- 验收时在空的用户缓存中直接运行解包后的桌面可执行文件并传入 `--check-plugin-engine`。该检查不启动窗口和代理，不读用户配置，实际加载引擎并执行固定 JS，失败返回非零。正式签名、公证和从已发布版本升级仍须在发行环境验收。

## Windows 与 Linux 打包和验收

用 Wails 3.2.0 的 `wails3 task build VERSION=1.0.5-rc.1` 生成二进制，再执行 `wails3 task package:desktop`。正式版换成三段数字。打包任务从同目录 CLI 读取版本。只在对应 amd64 原生系统运行，勿用开发产物。详见 [格式选择](adr/desktop-installers.md)。

- Windows 需 NSIS 3、Git Bash 和 PowerShell 7。Wails 生成桌面与 CLI 的版本资源、图标及 WebView2 引导程序。安装器只写当前用户的 `%LOCALAPPDATA%\Programs\akproxy`、开始菜单和 HKCU。缺少运行时需联网。升级前从托盘退出。启动后打开新终端运行 `akproxy --version` 和 `akproxy status`。未配置 Authenticode，不能使用 Apple 密钥。程序、卸载项的数字版本和显示版本分别核对。
- Linux 使用 Ubuntu 24.04、GTK 4、WebKitGTK 6.0、X11、desktop-file-utils。deb 依赖由 apt 解析，图标和桌面项属于系统包。安装后退出再用新版 deb 运行 `sudo apt install ./akproxy-linux-amd64.deb`。Wails 自更新只用于可写目录完整包。Ubuntu 上为固定程序加载 AppArmor userns 配置，宿主仍需允许 WebKit 沙箱，托盘需 StatusNotifier 宿主。
- 普通 CI 在一次性 runner 安装 1.0.5-rc.1 并覆盖至 1.0.5，检查窗口、IPC、CLI、插件执行、卸载与用户文件。Windows 另测新版首次启动前卸载、缺失随附 CLI、用户命令占用重试、保留自存备份与原有 PATH。Ubuntu 用 Xvfb 和会话总线。另在干净的 Ubuntu 和 Debian 容器验证依赖和无窗口引擎。CI 的试装包及 SHA256SUMS 保存 14 天，macOS 为 ad-hoc 测试包。试装版本号只用于验证，勿当作正式发布。真正发版前复核 Windows 缺失 WebView2 的联网安装、系统提示、桌面托盘与手动退出。

## akproxy 独立签名材料

不要复用其他应用的证书、私钥、p12 密码或公证密码，也不要撤销其他应用正在使用的证书。Developer ID 是团队级身份，独立材料不是 Apple 强制执行的单 App 权限隔离。

1. 打开「钥匙串访问」→「证书助理」→「从证书颁发机构请求证书」。填写开发者邮箱，常用名称用 `akproxy Developer ID`，CA 邮箱留空，选择「存储到磁盘」。这次新建 CSR 和私钥，不使用旧 CSR。
2. 到 [Apple Developer Certificates](https://developer.apple.com/account/resources/certificates/list) 点 `+`，选择 **Developer ID Application**（不是 Apple Development、Apple Distribution 或 Developer ID Installer），上传新 CSR，下载 `.cer`。若达到证书数量上限，先停下来确认，不撤销现有应用证书腾位置。
3. 双击导入 `.cer`；在「我的证书」确认该证书可展开且带有这次生成的私钥。只导出这一组为 `akproxy-developer-id.p12`，设置新的强密码。证书和私钥不能放进项目目录；密码保存在密码管理器，不发到聊天或日志里。
4. 在 App Store Connect →「用户和访问」→「集成」→「App Store Connect API」生成标记为 `akproxy notarization` 的 Team API Key，角色 Developer 即可，下载 `.p8`（只能下载一次），记下 Key ID 和 Issuer ID。这是公证的首选凭据：按团队授权、可独立撤销、不依赖某个 Apple 账户的密码。注意它不能绕过团队协议问题——协议未生效时，API Key 与 App 专用密码返回同一个 403。
5. 在仓库 Settings → Secrets and variables → Actions 创建以下 **repository secrets**。不要放到 organization secrets 共享给其他仓库。

| Secret | 内容 |
| --- | --- |
| `AKPROXY_CERTIFICATE_BASE64` | 专用 p12 的单行 Base64 |
| `AKPROXY_CERTIFICATE_PASSWORD` | p12 导出密码 |
| `AKPROXY_SIGNING_IDENTITY` | 新证书的 SHA-1 指纹，避免同名证书歧义 |
| `AKPROXY_NOTARY_KEY_P8_BASE64` | 公证 API Key `.p8` 的单行 Base64 |
| `AKPROXY_NOTARY_KEY_ID` | 该 API Key 的 Key ID |
| `AKPROXY_NOTARY_ISSUER_ID` | Team API Key 的 Issuer ID；Individual API Key 留空 |
| `AKPROXY_APPLE_ID` | 回退路径：公证用 Apple 账户邮箱 |
| `AKPROXY_APPLE_TEAM_ID` | 回退路径：该证书所属 Team ID |
| `AKPROXY_APPLE_APP_PASSWORD` | 回退路径：akproxy 公证 App 专用密码 |

`AKPROXY_NOTARY_KEY_P8_BASE64` 与 `AKPROXY_NOTARY_KEY_ID` 都配置时走 API Key；否则回退到 Apple ID + App 专用密码，该路径依赖此 Apple 账户自身的协议状态，需要时在 Apple 账户生成 App 专用密码（独立可撤销，不是仅有 akproxy 权限的凭据）。API Key 的 `.p8` 同样不能进项目目录，用 `base64 -i` 管道送入 secret。

`security find-identity -v -p codesigning` 可查看证书指纹；必须和新 `.cer` 的指纹核对，不能只凭相同的 Developer ID 名称选择。p12 可用 `base64 -i /绝对路径/akproxy-developer-id.p12 | tr -d '\n' | gh secret set AKPROXY_CERTIFICATE_BASE64 --repo aghub-app/akproxy` 直接送入指定仓库，不打印内容。其他 secret 使用 `gh secret set NAME --repo aghub-app/akproxy` 的交互输入，不把密码放进命令行历史。

`release` 将这组材料及 Apple 官方 Developer ID 中间证书导入一次性钥匙串，并临时加入用户钥匙串搜索列表以构建证书链。签名前检查指定指纹是否为有效签名身份；结束时恢复原搜索列表，删除临时钥匙串、p12 和中间证书。缺少材料、签名或公证失败都会阻止草稿 Release。

仅传 `codesign --keychain` 不会把该钥匙串加入证书链搜索列表。相关流程见 [GitHub 签名指南](https://docs.github.com/en/actions/how-tos/deploy/deploy-to-third-party-platforms/sign-xcode-applications)；公开中间证书来源为 [Apple PKI](https://www.apple.com/certificateauthority/)，不修改系统信任设置。

参考：[Apple CSR 流程](https://developer.apple.com/help/account/certificates/create-a-certificate-signing-request/)、[Developer ID 证书流程与数量限制](https://developer.apple.com/help/account/certificates/create-developer-id-certificates/)。

## 发布流程

1. 完成测试并提交代码。首次发布前先配置上述 Secrets。
2. 创建并推送正式版或 RC 标签，如 `v1.0.0`、`v1.0.0-rc.1`。RC 序号从 1 开始，所有数字段均不带前导零。桌面与 CLI 版本保留 RC 后缀，macOS 的两个版本字段只用数字和点。
3. `release` 工作流在对应系统 runner 构建。macOS 生成 arm64/amd64 通用、Developer ID 签名且公证 stapled 的应用，随附的 `Contents/MacOS/akproxy-cli` 同样是通用二进制，并在封装应用前单独以 hardened runtime 签名，否则公证会拒绝；Windows/Linux 生成 amd64 可执行文件。
4. 所有构建成功后汇总以下文件，生成 `SHA256SUMS`，创建同名 **草稿** Release（RC 自动标记为预发布）：
   - `akproxy.dmg`：macOS 首次安装。打开后把 `akproxy.app` 拖进 Applications。
   - `akproxy-darwin-universal.zip`：完整 `.app` 更新包。
   - `akproxy-windows-amd64-setup.exe`：当前用户安装器，包含桌面、CLI 和 WebView2 引导程序。
   - `akproxy-linux-amd64.deb`：Debian / Ubuntu 系统包，RC 版本写成 `X.Y.Z~rc.N`。
   - `akproxy-linux-amd64-full.tar.gz`：其他 Linux 的完整包。把桌面和 CLI 放到同一可写目录，手动升级时一起替换。
   - `akproxy-windows-amd64.zip`、`akproxy-linux-amd64.tar.gz`：供 Wails 更新器使用，只含单个桌面可执行文件。应用内更新不会替换旁边的 CLI，需要同步 CLI 时下载完整安装包。
   - `SHA256SUMS`：以上七个文件的 SHA-256 校验值。
5. 检查签名、公证、资产和校验文件，下载并做真实升级验收，再手动发布。两个通道都忽略草稿和不高于当前版本的 Release。仅预览通道接收 RC，正式版发布后可从同版本 RC 升级。
6. 点击「Publish release」公开 Release 后，`docker-release` 工作流（`.github/workflows/docker-release.yml`）自动构建并推送 `linux/amd64` + `linux/arm64` 多架构镜像至 `ghcr.io/aghub-app/akproxy`：正式版写入 `X.Y.Z`、`vX.Y.Z`、`X.Y` 与 `latest`；RC 预览版仅写入 `X.Y.Z-rc.N`、`vX.Y.Z-rc.N` 与 `rc`（不移动 `latest`）。使用仓库默认 `GITHUB_TOKEN`（`packages: write`），无需额外 Secret。

macOS 应用应复制到可写安装目录，不要直接从只读 DMG 运行更新。Wails 使用目标旁的 `.bak` 及 Windows 的 `.old.*` 后缀做替换和清理，避免用这些保留名称存放个人文件。实际公开包的升级与重启仍需单独验收。开发版 `dev` 不执行更新。

## 公证失败排查

`xcrun notarytool` 返回 `HTTP status code: 403` 且包含 `A required agreement is missing or has expired` 时，问题在 Apple 账户而不在签名材料：该团队没有生效中的协议，通常是 Apple 更新开发者计划许可协议后需要重新接受。账号持有人需登录 [App Store Connect](https://appstoreconnect.apple.com) 的「商务」→「协议、税务和银行业务」接受待签署协议（`developer.apple.com/account` 上的协议横幅同样可进入），并确认开发者计划会员资格仍在有效期内。协议生效后重跑发布工作流即可，不需要更换证书或 App 专用密码。

接受记录可在 [Apple Developer 账户](https://developer.apple.com/account) 的协议页核对，那里会显示该协议的签发日期与接受日期。**接受后团队标记不会立即清除**：2026-10-14 的《Apple Developer Program 许可协议》修订要求重新接受，账号持有人 2026-10-18 接受当天，`notarytool` 与 App Store Connect API 仍返回该 403。同一版本 0.3.0 在 2026-09-28（修订之前）公证成功，可用这个日期对照判断是协议更新而不是材料损坏。等待期间不要改动凭据，只需重复探测或重跑工作流。

`scripts/release-macos.sh` 在导入钥匙串之前用 `notarytool history` 探测这组公证凭据，命中该 403 时立即退出并给出上述提示，避免等完整构建后才失败。其他探测失败只警告并继续，仍以真正的提交结果为准。

该 403 是**团队级**的：App 专用密码与 App Store Connect API Key 会得到完全相同的答复，换认证方式不能绕过（2026-10-18 实测）。出现该错误时不要换凭据，先确认账号持有人的协议状态：App Store Connect 的「商务」→「协议、税务和银行业务」里对应行的当前状态，以及自己的角色（「用户和访问」中显示 Account Holder 还是 Admin/Developer）。只有 Account Holder 能接受团队协议。

同时被拒的还有整个 App Store Connect API（`/v1/agreements`、`/v1/users` 等返回同一个 `FORBIDDEN.REQUIRED_AGREEMENTS_MISSING_OR_EXPIRED`），所以这条错误不能用「换个接口试试」绕过。

会员资格是否过期可以先用证书排除，不必去查账单：Apple 会把 Developer ID 证书的 `notAfter` 截断到会员资格到期日，用 `openssl x509 -inform DER -in developerID_application.cer -noout -dates` 读出到期日；若它仍在未来，会员就是有效的，问题一定出在协议而不是续费。akproxy 证书为 2026-09-22 签发、2027-02-01 到期，即按此截断而来。

Apple 侧迟迟不生效时，用 `notarytool history` 的 Correlation Key（`xcrun notarytool submit ... --verbose` 会打印）开 Apple Developer Support 工单，比反复重跑工作流有效。

## 本地 macOS 更新测试

`go test -race ./internal/updates ./internal/ci` 覆盖真实官方 provider/更新器的版本过滤、资产选择、缺失/错误校验和、损坏 ZIP、HTTP 错误及下载后等待重启。`go test ./...` 覆盖其余后端；`wails3 task build` 覆盖绑定、前端和桌面构建。CI YAML 使用 `actionlint .github/workflows/*.yml` 检查。

### 可重复的自动化验收

在项目根目录运行。前端构建产物供桌面二进制嵌入。最后一条命令需已登录的 macOS 图形会话、Xcode 命令行工具及项目固定版本的 wails3。

```sh
export CC=/usr/bin/clang CXX=/usr/bin/clang++
pnpm --dir frontend install --frozen-lockfile
pnpm --dir frontend run build
go test -mod=readonly -race -count=1 -v -run '^TestUpdate(Matrix|Retry|Switch|SwitchToPreview)$' .
node frontend/tests/desktop.mjs --updates
bash scripts/build-engine.sh
AKPROXY_UPDATE_SMOKE=1 go test -mod=readonly -timeout=12m -count=1 -v -run '^TestMacUpdateSmoke$' .
```

- 快速矩阵用回环 HTTP 代理及 GitHub 模拟服务覆盖双通道、三种偏好、四种平台/架构。检查请求、SHA256SUMS、单入口 ZIP 或 tar.gz、暂存内容、提示及重启资格。仅在最终进程替换处拦截。故障与通道切换另测。渲染层用 Playwright 的 Chromium 和 WebKit 检查「稍后」、关于页重启及切换通道，需要先安装对应浏览器。
- 实包测试将四个版本编译、打包到临时目录，以构建时 Go overlay 隐藏主窗口，隔离初始进程、helper 和重启进程的 HOME，记录真实 `BuildInfo()` 并在就绪后调用 `ApplyUpdate()`。使用独立 bundle ID、临时端口、ad-hoc 签名及本机架构。首版无库，后续版本在原位替换后执行引擎检查，并验证 PID、应用与 CLI 版本、签名、代理端口、后续普通启动和配置字节。未设置环境变量时常规测试跳过实包替换。

### 手动窗口验收

真实窗口测试使用 `scripts/update-fixture.mjs`，仅监听 `127.0.0.1`，模拟 GitHub Releases API：

```sh
node scripts/update-fixture.mjs /绝对路径/更新包目录 0.0.2
```

目录里放 `akproxy-darwin-universal.zip`，ZIP 必须只有一个顶层 `akproxy.app`。测试时不要求通用架构，但包内版本应与 fixture 一致。传入 `0.0.2-rc.1` 可验证预览通道，正式通道应查不到此包。加上 `18765 bad-checksum` 可模拟校验失败。

用 `wails3 task build` 生成前端，按上文准备通用引擎，再分别编译两份测试版本，构建时注入 `-X main.version=0.0.1 -X main.updateAPIBase=http://127.0.0.1:18765`（新版改为 `0.0.2`），macOS CGO 参数沿用 Taskfile；调用 `bash scripts/package-app.sh 版本号` 打包。旧版复制到临时可写目录，新版用 `ditto -c -k --norsrc --keepParent build/bin/akproxy.app 更新包目录/akproxy-darwin-universal.zip` 打包。不要拿正式安装目录做测试。

验收：启动旧版后自动下载期间无提示，手动检查发现新版时在右下角看到进度。就绪后点「稍后」，确认旧版仍可使用，再从关于页点击重启更新后确认 PID 改变、安装路径不变、设置页版本为新版、代理停止、监听端口关闭。对比重启前后配置和账号文件哈希。若启动代理触发上游令牌刷新，应在刷新完成后取基线，或单独在代理停止状态验证文件保持不变。

再验证设置页手动检查已是最新版本时只显示 toast；错误校验和出现「更新失败」且无重启按钮，点击「重试」会重新下载；后台检查网络失败只在关于页记录，手动检查失败在浮窗重试。关闭自动更新后切换通道，确认出现「下载 / 忽略」，切回正式版后旧 RC 不可安装。

本地 ad-hoc 测试不等于正式签名验收。发布前还须用专用 Developer ID、公证包和实际 GitHub Release 完成升级验证。

### 本次本地验收（2026-09-22）

- macOS 真实窗口完成 `0.0.1 → 0.0.2 → 0.0.3` 两次原位升级；PID 更换，设置页版本更新，包签名完整性检查通过。
- 第一轮升级前启动代理，HTTP 返回预期的未授权 401；升级后代理停止、端口关闭。
- 第二轮升级前后配置及全部三个账号文件哈希一致。第一轮启动代理期间一份账号文件被刷新，未把这一轮误报为全文件字节不变。
- 手动无更新、错误校验和拦截、网络断开及恢复后重新检查，均在官方窗口验证。
- macOS arm64/amd64 编译并合并通过；未在本机执行 Windows/Linux 二进制。
- 尚未完成：专用 Developer ID/公证、三平台远端 tag 工作流、真实 GitHub 发布包升级。24 小时轮询使用框架配置，未进行真实 24 小时等待验收。
