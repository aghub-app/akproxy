import assert from "node:assert/strict";
import test from "node:test";
import { catalogGuides, deviceLoginEvents, sessionLimitProviders, siteLabels } from "../features/subscription-config.ts";
import { translate } from "./i18n.ts";
import { subscriptionDescriptors } from "./subscriptions.generated.ts";

test("subscription picker keeps display order and login sites", () => {
  assert.deepEqual(subscriptionDescriptors.map(({ id }) => id), [
    "codex", "grok", "claude", "gemini", "kimi", "devin", "meta", "copilot", "opencode-go", "commandcode",
  ]);
  for (const [index, service] of subscriptionDescriptors.entries()) {
    assert.equal(service.order, index);
    assert.equal(service.sites.length === 0, service.authKind === "api-key");
  }
  const kimi = subscriptionDescriptors.find(({ id }) => id === "kimi");
  assert.deepEqual(kimi?.sites.map((site) => siteLabels[site]), ["中文站", "国际站"]);
  assert.deepEqual([...sessionLimitProviders].sort(), [
    "antigravity", "claude", "codex", "copilot", "devin", "kimi", "kimi-ai", "kimi.ai", "meta", "xai",
  ]);
});

test("device prompts and key guides match the public descriptor", () => {
  assert.deepEqual([...deviceLoginEvents], [
    ["meta", "login:meta-code"],
    ["copilot", "login:copilot-code"],
  ]);
  for (const { id, name } of subscriptionDescriptors.filter(({ authKind }) => authKind === "device")) {
    assert.ok(deviceLoginEvents.has(id));
    assert.equal(translate("授权 {name} 账号", "en", { name }), `Authorize ${name}`);
    assert.equal(translate("授权 {name} 账号", "zh-CN", { name }), `授权 ${name} 账号`);
  }
  const plans = subscriptionDescriptors.filter(({ authKind }) => authKind === "api-key");
  assert.deepEqual(Object.keys(catalogGuides), plans.map(({ id }) => id));
});
