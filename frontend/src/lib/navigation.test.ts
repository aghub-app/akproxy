import assert from "node:assert/strict";
import test from "node:test";
import type { Account, APISource } from "./desktop.ts";
import { matchesSource, reconcilePins, sourceGroup, subscriptionSummary, togglePin } from "./navigation.ts";
import { translate } from "./i18n.ts";

const source: APISource = {
  id: "src_1", templateId: "example", label: "Studio API", page: "custom",
  keyMask: "sk-a…5e2c", baseUrl: "https://gateway.example.test/v1", modelCount: 7,
  protocol: "openai", updatedAt: "",
};

test("same-service accounts and Key subscriptions count separately, warnings only while running", () => {
  const first: Account = { id: "one", provider: "kimi", label: "one", needsReauthorization: false };
  const rows = [first, { ...first, id: "two", provider: "kimi-ai", needsReauthorization: true }];
  assert.deepEqual(subscriptionSummary(rows, true), { count: 2, warnings: 1 });
  assert.deepEqual(subscriptionSummary(rows, false), { count: 2, warnings: 0 });
  assert.deepEqual(subscriptionSummary([source, { ...source, id: "src_2" }], true), { count: 2, warnings: 0 });
});

test("subscription and API pins share the limit and survive unavailable lists", () => {
  const pins = ["codex", source.id, "kimi", "commandcode"];
  assert.equal(togglePin(pins, "gemini"), null);
  assert.deepEqual(togglePin(pins, "kimi"), ["codex", source.id, "commandcode"]);
  assert.deepEqual(togglePin(pins.slice(0, 3), "commandcode"), pins);
  const counts = new Map<string, number | undefined>([["codex", 2], ["kimi", undefined], ["commandcode", 1]]);
  assert.deepEqual(reconcilePins(pins, counts, undefined), pins);
  counts.set("codex", 1);
  assert.deepEqual(reconcilePins(pins, counts, [source]), pins);
  counts.set("codex", 0);
  assert.deepEqual(reconcilePins(pins, counts, []), ["kimi", "commandcode"]);
});

test("filter by public name, domain or masked suffix, and scope shortcuts to the right group", () => {
  for (const q of [" studio ", "GATEWAY.EXAMPLE", "5E2c", ""]) assert.ok(matchesSource(source, q));
  for (const q of ["/v1", "missing", "src_1"]) assert.ok(!matchesSource(source, q));
  const manual = { ...source, templateId: undefined, id: "manual" };
  const items = [source, { ...source, id: "src_2" }, manual, { ...manual, id: "other" }];
  assert.deepEqual(sourceGroup(items, source), items.slice(0, 2));
  assert.deepEqual(sourceGroup(items, manual), [manual]);
  assert.deepEqual(sourceGroup(items), items);
});

test("subscription navigation and account counts are localized", () => {
  assert.equal(translate("订阅", "en"), "Subscriptions");
  assert.equal(translate("API 来源", "en"), "API sources");
  assert.equal(translate("1 个账号", "en"), "1 account");
  assert.equal(translate("{count} 个账号", "en", { count: 3 }), "3 accounts");
  assert.equal(translate("添加 {name} 账号", "zh-CN", { name: "Kimi" }), "添加 Kimi 账号");
});
