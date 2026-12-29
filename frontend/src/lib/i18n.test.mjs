import assert from "node:assert/strict";
import test from "node:test";
import { localizeErrorMessage, planLabel, resolveDark, resolveLocale, translate, translatedLabel, translator } from "./i18n.ts";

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

test("startup copy, plan names and unknown wire identifiers respect their language boundary", () => {
  const t = translator("en");
  assert.equal(t("无法读取运行模式"), "Could not determine the runtime mode");
  assert.equal(t("重试"), "Retry");
  assert.equal(planLabel("免费版", t), "Free");
  assert.equal(planLabel("免费版", translator("zh-CN")), "免费版");
  assert.equal(planLabel("国际站", t), "国际站");
  assert.equal(translatedLabel({ kimi: "中文站" }, "kimi", t), "China");
  assert.equal(translatedLabel({}, "未知站点", t), "未知站点");
  assert.equal(translatedLabel({}, "constructor", t), "constructor");
  assert.equal(localizeErrorMessage("toString", "en"), "toString");
});
