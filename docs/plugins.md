# 插件后端使用与验证

## 编译与加载

需要 Go 1.27.5、Rust 1.100.0、Git、平台原生链接器及 SDK。以下命令在仓库根执行。Go 使用模块模式，vendor 目录只含设计工具。Rust 的直接和传递依赖见 engine/Cargo.lock。首次构建要能访问 GitHub、crates.io 和 Go 模块代理。

```sh
export GOFLAGS=-mod=readonly
cargo build --locked --release --manifest-path engine/Cargo.toml
case "$(go env GOOS)" in
  darwin) lib=libakplugins.dylib ;;
  windows) lib=akplugins.dll ;;
  linux) lib=libakplugins.so ;;
esac
export AK_TEST_ENGINE="$PWD/engine/target/release/$lib"
export SCARF_TEST_LIB="$AK_TEST_ENGINE"
go test -race -count=1 ./internal/plugins/...
```

应用只从可执行文件旁加载对应平台、架构的库。macOS .app 放 Contents/Frameworks/libakplugins.dylib，在签主包前用同一个 Developer ID 签嵌套库，再走原公证流程。Windows 使用 MSVC 工具链，DLL 放在受保护的应用目录。不要把库放到插件目录、用户数据卷或当前工作目录。热更新只换 JS 包，替换引擎要重启进程。测试变量只供测试使用。

更改 Rust 接口后用固定版本重新生成绑定。

```sh
cargo install --git https://github.com/ekesti/scarf --rev 0df459596fca9360a19f6bde7568116eb3fbd398 --locked --features cli scarf
scarf gen --input engine/src/lib.rs --out internal/plugins/bridge --pkg bridge --lib akplugins
```

## 后端调用

只在可信宿主 Go 代码使用 internal/plugins。New 接收专用目录、出站客户端和事件回调。目录仅供一个进程写入。状态、已授权的源码快照和凭据同存于私有 state.json，使用临时文件替换。文件明文，备份与访问权限等同于凭据。不要指向含其他数据的目录。

- RefreshCatalog 拉取社区清单，Search 只读缓存。Detail 读取 npm 指定版本或最新版本，失败时返回缓存和错误。InstallNPM 需要确认包名、版本、SHA-512 integrity 和 Grant。摘要验证传输一致性，不能证明作者可信。InstallLocal 只接受明确授权的独立包目录或单文件，重新调用以更新快照。没有脚本、Git 安装、外部依赖安装或宿主文件系统映射。
- List、Installed 区分 Enabled、Loaded、Error。Configure、Move、Prefer、Enable、Remove、Forget 管理状态。Check 仅检查，Updates 控制自动跟随与固定，AutoUpdate 执行一轮已授权更新。跟随意味着信任 npm 未来发布者。默认关闭。安装前先审阅代码，尤其是能看见提示词或凭据的代码。
- 从 Snapshot 取得 Provider，调用 Login，若返回回调，在同一登录上下文调用一次，取消用 context。登录或刷新后重新取得快照。Discover 更新模型，RefreshAuth 刷新凭据，ReadUsage 查询用量。Execute 返回的正文按需读取，调用方负责关闭。
- Begin 建立请求，依次 Request、每次尝试的 Attempt、逐条 Event 或整包 Response，最终 Close。插件异常只发包名、操作和错误码。超时跳过该插件余下钩子。不要把网关当访问控制。
- 每个来源、包和 provider 目前保存一个登录。外部浏览器自动化、系统凭据导入、原生扩展、任意网络和操作系统接口不提供。虚拟文件只包含包内 JSON 与图片。显式授权的 HTTPS 域名和系统出站代理须可信。插件能向其授权目标发送输入。进程内引擎不提供安全沙盒。

## 社区回归

```sh
lab=$(mktemp -d)
git clone --no-checkout https://github.com/magpie-community/plugins.git "$lab/plugins"
git -C "$lab/plugins" checkout --detach a142c6d869ade2ca801071a6218877923d0a448d
export AK_TEST_PACKAGES="$lab/plugins/packages"
go test -v -count=1 ./internal/plugins -run TestCommunity
```

TestCommunity 用原版包做受限初始化和 config 检查，用仓库的 cases.json 校验网关各阶段输出。初始化成功不代表能登录、刷新或完成实际推理。参考 Magpie 80b2e789c065c686a5526a3b380f54eae0a954a1 的公开行为独立实现。社区包与 Magpie 均为 MIT，测试按需读取外部检出，未将源码打入应用。
