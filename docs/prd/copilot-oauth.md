# GitHub Copilot OAuth

## 问题与用户

本机用户希望像其他上游一样，在 akproxy 中添加 GitHub Copilot 账号并调用 Copilot 模型。GitHub Copilot 使用设备码授权；上游 SDK 的默认认证器只把验证码打印到终端并自动打开浏览器，桌面窗口无法直接展示验证码并控制授权交互。

## 范围与流程

- 从「订阅」添加或管理 GitHub Copilot（旧路径 `/copilot` 重定向至 `/subscriptions`）。沿用账号卡片、删除、重新授权及单登录槽。
- 点击添加或重新授权后，先向 GitHub 取得设备码，再显示设备码弹窗。弹窗显示验证码、自动复制成功提示、手动复制按钮，以及明确的「打开浏览器」链接；用户点击链接后在系统浏览器完成授权。自动复制失败时显示失败提示，手动复制仍可用。应用不自动打开浏览器。
- 授权期间可取消；关闭弹窗视为取消，超时上限为 15 分钟（若服务端返回的过期时间更短，以较短者为准）。设备码过期、拒绝授权、网络失败或 Copilot 令牌交换失败时报告错误，不保存不可用账号。成功后关闭弹窗、保存到应用账号目录、刷新账号列表，并把主窗口带到前面。
- 账号卡片优先展示账号的 GitHub 用户名（`username`），界面不展示 GitHub OAuth 令牌或 Copilot 会话令牌。
- 重新授权只更新选中的同一个 GitHub Copilot 账号，换号时拒绝保存。
- 额度与套餐：使用已保存的 GitHub OAuth 令牌（`refresh_token`）查询 `https://api.github.com/copilot_internal/user`，展示套餐名（Pro / Pro+ / 免费版 / Business / Enterprise）与月度额度窗口（付费套餐展示高级请求 `premium_interactions`，免费版按 `limited_user_quotas` / `monthly_quotas` 展示 Chat 与代码补全，跳过标记为无限制的窗口；存在超额计费或按量积分时展示已用积分），纳入统一的后台 60 秒轮询与设置 → 通用「额度显示」开关体系。

## 非目标

不提供 GitHub Copilot API key 编辑表单，不显示 OAuth 令牌或 Copilot 会话令牌，不改变其他提供商的登录流程。

## 验收

1. 从「订阅」的添加弹窗选择 GitHub Copilot 后，弹窗展示设备码并自动复制，手动复制及浏览器链接可用。
2. 授权成功后，GitHub Copilot 账号出现在页面并展示 GitHub 用户名，服务无需重启即可使用 Copilot 模型；取消、超时、拒绝和令牌交换失败不会新增账号。
3. 重新授权其他 GitHub 账号不会覆盖被选中的账号。
4. 卡片不展示伪造或缺失的额度窗口，界面不泄露令牌。
