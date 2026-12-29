# Magpie 提供商与网关插件

## 问题与用户

桌面和单用户 Server 的维护者需要在现有代理使用社区提供商与改写规则。第一阶段交付宿主 Go 服务及状态事件，第二阶段接入同一个代理。不增加市场界面、远程管理 API、Agent、工具或其他类别。原有插件表单非目标不变。

## 操作与验收

1. 浏览、检索、详情和离线缓存不执行插件。身份、实际版本、description、author 取对应 package.json，作者缺失可用 npm 发布者。展示名、图标和逐语言摘要优先社区 registry.json，再用包的 magpie.name、icon、summary，再退包名、空图标和 description。语言依次完整标签、主语言、英语、描述。目录按 kind 和 providers 展示，加载后用实际提供商。magpie.options 仅是示例。
2. 可信调用方核准本地快照或 npm 版本和摘要，另授予提供商 HTTPS 主机。支持单独的 .middleware.js/.mjs 和 .gateway.js/.mjs。包优先 magpie.middleware 再 gateway。若同时声明 main 或 exports，按双入口检查。附属提供商按选项关闭时网关仍可用。明确声明的页面服务入口不执行。服务入口依次尝试 exports["./server"]、main、根 exports、index，条件优先 import、default。坏包或升级试载失败保留上一版。
3. 同名同来源替换保留设置。停用后仍列出、可修改配置及排序，不参加路由或自动更新，保持更新选择。固定版和本地包不自动更新。自动跟随 npm 需要单独授权。卸载移出列表，重装同一身份恢复开关、位置、选项和仍有效的选择。保留凭据，允许显式删除，换来源或同 provider 的另一包不继承。显式首选优先，否则后加载者胜，普通第三方不得挤掉社区包，本地按顺序。插件不覆盖内置执行器。
4. 启用意图与本次加载成功分列。损坏、缺库、登录失败返回分类错误，其他包可用。加载后发现模型，支持 API key、授权回调、凭据刷新、用量和 loader 自定义 fetch。事件不得携带令牌、地址、选项、提示词或异常原文。
5. 认证通过的 OpenAI Chat、Responses 与 Anthropic Messages 请求才进入改写。按序调用 onRequest，首次 reject 终止。每次尝试按账号调用 onAccount（密钥除外），skip 跳过，随后 onProvider。响应按序 onResponse 或逐 SSE 事件 onEvent。每个插件独享同一请求内的 state。未返回值保留原文，只有事件可用 null 丢弃。异常保留输入，超时的插件退出该请求。
6. 用临时数据、假凭据和模拟上游验收原版 v0 与 model-map 在真实 CPA 的普通和流式往返，鉴权、错误、分片、取消、首包与结束符，重载、密钥轮换、并发停用和重启。社区初始化、独立用例及完整代理联调分别报告。
