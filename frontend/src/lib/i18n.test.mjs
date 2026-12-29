import assert from "node:assert/strict";
import test from "node:test";
import { localizeErrorMessage, resolveDark, resolveLocale, translate } from "./i18n.ts";

test("language and theme choices follow the system with Chinese fallback", () => {
  assert.equal(resolveLocale("system", "en-US"), "en");
  assert.equal(resolveLocale("system", "fr-FR"), "zh-CN");
  assert.equal(resolveLocale("zh-CN", "en-US"), "zh-CN");
  assert.equal(resolveDark("system", true), true);
  assert.equal(resolveDark("light", true), false);
  assert.equal(resolveDark("dark", false), true);
});

test("translated text interpolates values and preserves external error details", () => {
  assert.equal(translate("添加成功，已同步 {count} 个模型", "en", { count: 7 }), "Added with 7 models synced");
  assert.equal(localizeErrorMessage("登录失败: upstream rejected token", "en"), "Sign-in failed: upstream rejected token");
  assert.equal(localizeErrorMessage("读取模型列表失败（HTTP 503）", "en"), "Model list request failed (HTTP 503)");
  assert.equal(localizeErrorMessage("登录失败: upstream rejected token", "zh-CN"), "登录失败: upstream rejected token");
});

test("Meta sign-in and quota errors are translated without losing the cause", () => {
  assert.equal(localizeErrorMessage("Meta 授权已拒绝", "en"), "Meta authorization was denied");
  assert.equal(localizeErrorMessage("登录失败: Meta 授权已拒绝", "en"), "Sign-in failed: Meta authorization was denied");
  assert.equal(localizeErrorMessage("Meta 验证码已过期", "en"), "Meta verification code expired");
  assert.equal(localizeErrorMessage("Meta 账号没有可用的 Muse 订阅", "en"), "This Meta account has no active Muse subscription");
  assert.equal(localizeErrorMessage("这个账号没有可用的 Meta 授权令牌", "en"), "This account has no usable Meta authorization token");
  assert.equal(localizeErrorMessage("获取 Meta 验证码失败: 接口返回 503", "en"), "Failed to get Meta verification code: API returned 503");
  assert.equal(localizeErrorMessage("Meta 额度暂时读不到: 请求失败: dial tcp: i/o timeout", "en"), "Meta quota is unavailable right now: Request failed: dial tcp: i/o timeout");
});

test("service, config, and CLI installation errors are localized", () => {
  assert.equal(localizeErrorMessage("登录失败: 上游没有返回账号", "en"), "Sign-in failed: upstream returned no account");
  assert.equal(localizeErrorMessage("端口已被占用: bind :8317: Only one usage of each socket address", "en"), "Port is already in use: bind :8317: Only one usage of each socket address");
  assert.equal(localizeErrorMessage("配置无法读取: YAML 无效", "en"), "Could not read configuration: invalid YAML");
  assert.equal(localizeErrorMessage("保存 API 上游列表失败: write error", "en"), "Could not save the API sources list: write error");
  assert.equal(localizeErrorMessage("保存模型缓存失败: disk full", "en"), "Could not save the model cache: disk full");
  assert.equal(localizeErrorMessage("创建模型缓存目录失败: permission denied", "en"), "Could not create the model cache directory: permission denied");
  assert.equal(localizeErrorMessage("读取 models.dev 响应失败: timeout", "en"), "Could not read the models.dev response: timeout");
  assert.equal(localizeErrorMessage("解析 models.dev JSON 失败: invalid json", "en"), "Could not parse the models.dev JSON: invalid json");
  assert.equal(localizeErrorMessage("拉取 models.dev 失败: connection refused", "en"), "Could not fetch models.dev: connection refused");
  assert.equal(localizeErrorMessage("生成来源 ID 失败: random error", "en"), "Could not generate the source ID: random error");
  assert.equal(localizeErrorMessage("无法安装 akproxy 命令: exec failed", "en"), "Could not install the akproxy command: exec failed");
  assert.equal(localizeErrorMessage("无法创建命令目录: mkdir failed", "en"), "Could not create the command directory: mkdir failed");
  assert.equal(localizeErrorMessage("无法替换已有的 akproxy 命令: rename failed", "en"), "Could not replace the existing akproxy command: rename failed");
});

test("model detection and API source parsing errors are localized", () => {
  assert.equal(localizeErrorMessage("未探测到可用模型", "en"), "No available models were detected");
  assert.equal(localizeErrorMessage("解析 API 上游列表失败，来源端点无效", "en"), "Could not parse API sources: invalid source endpoint");
  assert.equal(localizeErrorMessage("解析 API 上游列表失败，来源记录无效", "en"), "Could not parse API sources: invalid source record");
  assert.equal(localizeErrorMessage("解析 API 上游列表失败，文件损坏或版本不支持", "en"), "Could not parse API sources: file corrupted or unsupported version");
  assert.equal(localizeErrorMessage("API 上游端点无效", "en"), "Invalid API source endpoint");
  assert.equal(localizeErrorMessage("序列化模型缓存失败: io error", "en"), "Could not serialize the model cache: io error");
  assert.equal(localizeErrorMessage("models.dev 地址无效: parse error", "en"), "Invalid models.dev address: parse error");
  assert.equal(localizeErrorMessage("models.dev 响应过大", "en"), "models.dev response is too large");
  assert.equal(localizeErrorMessage("models.dev 响应中缺少可用目录数据", "en"), "models.dev response is missing usable catalog data");
  assert.equal(localizeErrorMessage("响应过大", "en"), "Response is too large");
});
