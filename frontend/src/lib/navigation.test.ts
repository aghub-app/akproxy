import assert from "node:assert/strict";
import test from "node:test";
import type { Account, APISource } from "./desktop.ts";
import { groupSources, matchesSource, subscriptionSummary } from "./navigation.ts";
import { translate } from "./i18n.ts";

const source: APISource = {
  id: "src_1", templateId: "provider-id", label: "Studio API", page: "custom",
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

test("filter by public name, template ID, domain or masked suffix", () => {
  for (const q of [" studio ", "Provider-ID", "GATEWAY.EXAMPLE", "5E2c", ""]) assert.ok(matchesSource(source, q));
  for (const q of ["/v1", "missing", "src_1"]) assert.ok(!matchesSource(source, q));
});

test("subscription navigation and account counts are localized", () => {
  assert.equal(translate("订阅", "en"), "Subscriptions");
  assert.equal(translate("API 来源", "en"), "API sources");
  assert.equal(translate("已接入 {count} 个", "en", { count: 3 }), "3 connected");
  assert.equal(translate("添加 {name} 账号", "zh-CN", { name: "Kimi" }), "添加 Kimi 账号");
});

test("source buckets preserve empty pages and input order without accepting unknown pages", () => {
  const second = { ...source, id: "src_2" };
  const key = { ...source, id: "key", page: "commandcode" };
  const groups = groupSources([second, key, { ...source, page: "constructor" }, source]);
  assert.deepEqual(groups, { "opencode-go": [], commandcode: [key], custom: [second, source] });
  assert.deepEqual(groupSources([]), { "opencode-go": [], commandcode: [], custom: [] });
});
