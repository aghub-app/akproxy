import assert from "node:assert/strict";
import test from "node:test";
import { translate } from "./i18n.ts";
import { downloadPercent, formatVersionTag, releaseTagURL, updatePrompt, versionTransition } from "./update-prompt.ts";

test("background checks and staging have no prompt", () => {
  for (const state of ["", "checking", "silent"] as const) assert.equal(updatePrompt(state), null);
  assert.equal(updatePrompt("available")?.action, "download");
  assert.equal(updatePrompt("available")?.detail, "");
  assert.equal(updatePrompt("downloading")?.action, null);
  assert.equal(updatePrompt("ready")?.action, "restart");
  assert.equal(updatePrompt("ready")?.detail, "重启时代理会暂时停止");
});

test("version span and release tag URL normalize prefixes and ignore dev builds", () => {
  assert.equal(formatVersionTag("1.0.2"), "v1.0.2");
  assert.equal(formatVersionTag("v1.1.0-rc.1"), "v1.1.0-rc.1");
  assert.equal(formatVersionTag("dev"), "");
  assert.equal(versionTransition("1.0.2", "1.1.0-rc.1"), "v1.0.2 → v1.1.0-rc.1");
  assert.equal(versionTransition("dev", "1.1.0"), "");
  assert.equal(versionTransition("1.1.0", "1.1.0"), "");
  assert.equal(releaseTagURL("1.1.0-rc.1"), "https://github.com/aghub-app/akproxy/releases/tag/v1.1.0-rc.1");
  assert.equal(releaseTagURL("dev"), "");
});

test("retries target the failed operation", () => {
  for (const action of ["check", "download", "restart"] as const) {
    const prompt = updatePrompt(`${action}-failed`);
    assert.equal(prompt?.action, action);
    assert.equal(prompt?.button, "重试");
  }
});

test("channel and ready labels keep the full RC version in both locales", () => {
  const version = "1.2.0-rc.2";
  assert.equal(translate("预览版 (RC)", "en"), "Preview (RC)");
  assert.equal(translate("正式版", "en"), "Stable");
  const title = updatePrompt("ready")!.title;
  assert.equal(translate(title, "zh-CN", { version }), "新版本 v1.2.0-rc.2 已就绪");
  assert.equal(translate(title, "en", { version }), "Version v1.2.0-rc.2 is ready");
});

test("progress is indeterminate for unknown totals and bounded otherwise", () => {
  assert.equal(downloadPercent(100, 0), null);
  assert.equal(downloadPercent(2, 3), 67);
  assert.equal(downloadPercent(101, 100), 100);
  assert.equal(downloadPercent(-1, 100), 0);
});
