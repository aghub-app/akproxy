# 插件后端使用与验证

在桌面端打开「插件」可管理已安装的插件。点击「插件商城」查找供应商和网关重写，首次使用直接进入商城。安装后点已安装列表中的插件即可配置。供应商也可以从「订阅 → 添加订阅」搜索并登录。仅安装信任的代码。插件运行在应用进程内，凭据以明文存放于私有目录。Server 没有远程安装入口。

## 编译与加载

需要 Go 1.27.5、Rust 1.100.0、Git、平台原生链接器及 SDK。以下命令在仓库根执行。Go 使用模块模式，vendor 目录只含设计工具。Rust 的直接和传递依赖见 engine/Cargo.lock。首次构建要能访问 GitHub、crates.io 和 Go 模块代理。

```sh
export GOFLAGS=-mod=readonly
cargo +1.100.0 build --locked --release --manifest-path engine/Cargo.toml
case "$(go env GOOS)" in
  darwin) lib=libakplugins.dylib ;;
  windows) lib=akplugins.dll ;;
  linux) lib=libakplugins.so ;;
esac
export AK_TEST_ENGINE="$PWD/engine/target/release/$lib"
export SCARF_TEST_LIB="$AK_TEST_ENGINE"
go test -race -count=1 ./internal/plugins/...
```

本地桌面开发先跑一次 `wails3 task plugin-engine`，然后按原流程构建。macOS 开发包会将本机库放进 Frameworks，Windows 和 Linux 放在 build/bin。开发库与发行构建分开。

桌面正式版和 RC 自带引擎。macOS 从 `Contents/Frameworks/libakplugins.dylib` 加载。Windows amd64（MSVC）和 Linux amd64 在首次使用时将内嵌的 `akplugins.dll` 或 `libakplugins.so` 写入系统用户缓存下的 `akproxy-engines/<SHA-256>/`，忽略程序旁的旧库和环境变量覆盖。

缓存需允许用户读写和加载动态库。若提示无法访问插件文件，请检查缓存目录权限和同名文件冲突。修复后可直接重试安装或启用，无需重启。只在应用退出后清理旧版本目录。热更新只换 JS 包，替换已加载的引擎要重启进程。测试变量只供测试使用。

更改 Rust 接口后用固定版本重新生成绑定。

```sh
cargo install --git https://github.com/ekesti/scarf --rev 0df459596fca9360a19f6bde7568116eb3fbd398 --locked --features cli scarf
scarf gen --input engine/src/lib.rs --out internal/plugins/bridge --pkg bridge --lib akplugins
```

## 后端调用

只在可信宿主 Go 代码使用 internal/plugins。New 接收专用目录、出站客户端和事件回调。目录仅供一个进程写入。状态、已授权的源码快照和凭据同存于私有 state.json，使用临时文件替换。供应商由 Xmas 从 packages 下按内容摘要展开的文件加载模块及资源，可按运行时规则解析、获取依赖。文件明文，备份与访问权限等同于凭据。不要指向含其他数据的目录。

- RefreshCatalog 拉取社区清单，Search 只读缓存。Detail 读取指定版本或最新版本，目录中标记为社区维护的作用域包可从 npm 或社区 dist 获取，其他包只走 npm。失败时返回缓存和错误。InstallNPM 需要确认包名、版本、SHA-512 integrity 和 Grant。摘要验证传输一致性，不能证明作者可信。InstallLocal 只接受明确授权的独立包目录或单文件，重新调用以更新快照。安装器不执行生命周期脚本。
- List、Installed 区分 Enabled、Loaded、Error。Configure、Move、Prefer、Enable、Remove、Forget 管理状态。Check 仅检查，Updates 控制自动跟随与固定，AutoUpdate 执行一轮已授权更新。跟随意味着信任对应发布源的未来发布者。默认关闭。安装前先审阅代码，尤其是能看见提示词或凭据的代码。
- 从 Snapshot 取得 Provider，调用 Login，若返回回调，在同一登录上下文调用一次，取消用 context。登录或刷新后重新取得快照。Discover 更新模型，RefreshAuth 刷新凭据，ReadUsage 查询用量。Execute 返回的正文按需读取，调用方负责关闭。
- Begin 建立请求，依次 Request、每次尝试的 Attempt、逐条 Event 或整包 Response，最终 Close。插件异常只发包名、操作和错误码。超时跳过该插件余下钩子。不要把网关当访问控制。
- 每个来源、包和 provider 目前保存一个登录。供应商按本机用户权限运行，可读取环境、读写文件、启动进程和联网。网关重写在轻量 VM 中运行，只能使用包内代码和标准 JS，能读写代理请求与回复。请求内的状态放在 ctx.state，切勿用模块变量保存请求数据。只安装可信代码。进程内引擎不提供安全沙盒。

## 社区回归

```sh
lab=$(mktemp -d)
git clone --no-checkout https://github.com/magpie-community/plugins.git "$lab/plugins"
git -C "$lab/plugins" checkout --detach a142c6d869ade2ca801071a6218877923d0a448d
export AK_TEST_PACKAGES="$lab/plugins/packages"
go test -v -count=1 ./internal/plugins -run TestCommunity
```

TestCommunity 用原版包做初始化和 config 检查，用仓库的 cases.json 校验网关各阶段输出。TestCommunityCompanions 补测没有 cases.json 的 required-array、AgentCompass 和 Company Guard。清单的 middleware 还包括只提供 magpie.hooks 通知、页面或 strategies 的包，这些功能不在改写范围内。初始化成功不代表能登录、刷新或完成实际推理。参考 Magpie 80b2e789c065c686a5526a3b380f54eae0a954a1 的公开行为独立实现。社区包与 Magpie 均为 MIT，测试按需读取外部检出，未将源码打入应用。

## 接入已运行的 CPA

可信 Go 调用方在已有 desktop.Runtime 上取同一份服务。下面在调用方已审核指定版本时，加载本地 v0、映射 fast 并登录。key 由调用方安全提供。宿主只把本次所选的密钥传给提供商，插件本身有本机用户权限。

```go
func install(ctx context.Context, rt *desktop.Runtime, root, key string) error {
    s, err := rt.Plugins()
    if err != nil { return err }
    if err := s.InstallLocal(ctx, filepath.Join(root, "v0"), plugins.Grant{
        Trusted: true,
    }); err != nil { return err }
    if err := s.InstallLocal(ctx, filepath.Join(root, "model-map"), plugins.Grant{
        Trusted: true,
    }); err != nil { return err }
    if err := s.Configure(ctx, "@magpie-community/middleware-model-map",
        map[string]any{"mapping": map[string]string{"fast": "v0-pro"}},
    ); err != nil { return err }
    p, ok := s.Snapshot().Provider("v0")
    if !ok || p.Package != "@magpie-community/opencode-v0-auth" { return plugins.Conflict }
    _, _, err = p.Login(ctx, 0, key, nil)
    return err
}
```

- 可先 InspectLocal 查看元数据。重新安装同一来源并启用时先试载。已停用的包如要替换代码，先启用。卸载保留设置和凭据，彻底删除凭据用 Forget。代理运行时每小时对已明确授权的 npm 包执行一轮检查。按需刷新 OAuth 时默认提前五分钟，可由 refreshLead 改写。并发共用一次刷新，失败后保留旧登录并退避。尚无后台保活、系统登录导入或设备码界面。
- 只有已登录且已发现模型的提供商才注册路由。配置模型为空时登录后调用 Discover。对外模型列表不含仅用于改写的别名。代理注册、更新与删除都只操作 CPA 运行时。状态由 plugins:status 通知，Server 仅广播失效信号。没有新增 Wails 绑定。
- 入口为 POST /v1/chat/completions、/v1/messages 与 /v1/responses。网关在客户端协议上运行，按模型 SDK 选择上游协议，支持自定义 fetch。未实现计数、音频、WebSocket、任意 HTTP 透传及多账户切换。若启动时已启用 CPA 自有插件，保留其拦截器，Magpie 的 onAccount 与 onProvider 不执行。
- 每个网关独立实例，按顺序传 JSON。未改写保留原字节。改写时会尽量恢复同位置未修改的长整数，插件主动计算或移动字段仍受 JS 数值精度影响。SSE 按空行分帧，单帧上限 8 MiB，提供商缺少结束符或返回坏 JSON 时中止并报错。普通提供商响应上限 32 MiB，已有执行器超大响应原样透传。网关超时与抛错放行，不能替代鉴权。宿主不会替插件修复其内部的缓冲行为。
- 测试使用本地临时配置和仅接受指定 URL 的模拟上游。设置上文三个测试变量后执行以下检查。

```sh
go test -race -count=1 -v ./internal/desktop -run '^TestPlugin'
go test -race -count=1 ./...
go test -race -tags server -count=1 ./...
```

## Server 与容器

Linux 无 CGO 也要求 glibc 加载器。原生编译和运行应使用兼容的 glibc 版本及 CPU 架构。默认镜像没有引擎。可选目标在相同架构构建 Rust 并把库放在应用目录。两种镜像均以 UID 10001 运行。采用原有 /data 私有持久卷与管理面访问控制。不要把插件管理服务映射到公网。

```sh
docker build -t akproxy-local .
docker build --target plugins -t akproxy-local:plugins .
```

桌面构建和升级验收见 [发布与更新验收](releasing.md)。Server 仍使用可执行文件旁的可选库。

## 登录与请求上下文

- 每次成功 Login（含完成回调）后重新取快照，调用 Discover 取得该登录的动态模型。更换代码或配置后同样需要重新发现。期间仅有静态模型可用。RefreshAuth 不清除动态模型。
- 无 authorize 时仅保存已声明的 API 问题答案，忽略与主密钥相同的值。需要另外输入 Cookie 的插件会在私有登录文件中保留该值。有 authorize 时仅自动保留 select 回答，插件返回的 metadata 优先。不要把登录输入当作公开选项。
- 对已认证的请求按已知客户端产品名设置 ctx.agent 与 ctx.caller。未知客户端不传 caller，不按请求路径猜测 Codex。仅识别本地客户端类型，不信任转发链或自报来源。调用方标识可伪造，不能作为权限依据。
- 每次执行只调用当前提供商的 chat.headers，给出 model、provider.info、provider.options、message、agent 和可得的 caller 与 sessionID。仅提取明确会话标识，最长 128 字符。未提供时用空串。不向插件复制入站头或代理密钥。普通与自定义 fetch 均在加载器之后应用该钩子的输出，宿主出站限制仍生效。和 Magpie 的全局钩子不同，其他包不能观察本次调用。
- CPA 的插件凭据与 OAuth 的 onAccount 匿名引用按包、提供商和登录实例区分。每次成功登录都会换身份，即使密钥相同。续期、保存设置和常规同步沿用当前身份。旧请求的失败不会让新账号进入冷却。

## 模型与地址

客户端按模型键选路。例如 `models: {test: {id: "wire-test", provider: {api: "https://example.org/v1"}}}` 会在列表和 chat.headers 的 model.id 中保留 test，向上游发送 wire-test。provider.models 返回的动态模型使用 api.id 和 api.url。没有别名时沿用模型键。旧版仅保存键的动态缓存需再执行一次 Discover 才能补齐动态映射。

普通与流式请求在调用 fetch 前按顺序选择非空的 loader.baseURL、模型地址、提供商 options.baseURL 或 api，再按模型协议补充路径。桌面端不扫描源码猜测站点。旧版主机列表不再生效。model-map 仍先改写选路键，再按其设置还原响应。重新登录、更换包内容或选项后需重新发现动态映射。

请求 `test(high)` 时，若插件声明了完整键 `test(high)`，直接使用它。否则按 `test` 选择模型、地址和 chat.headers 上下文，发送 `wire-test` 和 `reasoning_effort: "high"`，普通响应与流式事件保留请求名。支持 CPA 的 minimal、low、medium、high、xhigh、max、none、auto、-1 和非负整数预算。其他括号内容属于模型名，例如 `test(beta)` 必须有对应的完整键。
