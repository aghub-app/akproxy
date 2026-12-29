import assert from "node:assert/strict";
import test from "node:test";
import { translate } from "./i18n.ts";
import { downloadPercent, updatePrompt } from "./update-prompt.ts";

test("background checks and staging have no prompt", () => {
  for (const state of ["", "checking", "silent"] as const) assert.equal(updatePrompt(state), null);
  assert.equal(updatePrompt("available")?.action, "download");
  assert.equal(updatePrompt("downloading")?.action, null);
  assert.equal(updatePrompt("ready")?.action, "restart");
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
