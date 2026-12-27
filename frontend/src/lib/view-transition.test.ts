import assert from "node:assert/strict";
import test from "node:test";
import { classifyPageTransition, pageTransitionKey, shouldStartPageTransition } from "./view-transition.ts";

const subscriptionIds = new Set([
  "codex",
  "grok",
  "claude",
  "gemini",
  "kimi",
  "devin",
  "meta",
  "copilot",
  "opencode-go",
  "commandcode",
]);

test("page transition key isolates pinned API sources and ignores settings tabs", () => {
  assert.equal(pageTransitionKey("/custom", ""), "/custom");
  assert.equal(pageTransitionKey("/custom", "?source=src_1"), "/custom?source=src_1");
  assert.equal(pageTransitionKey("/settings", "?tab=usage"), "/settings");
  assert.equal(pageTransitionKey("/settings", "?tab=about"), "/settings");
  assert.equal(pageTransitionKey("/", ""), "/");
});

test("same-page clicks skip view transitions while distinct views opt in", () => {
  assert.equal(shouldStartPageTransition({ pathname: "/", search: "" }, "/"), false);
  assert.equal(shouldStartPageTransition({ pathname: "/settings", search: "?tab=usage" }, "/settings"), false);
  assert.equal(shouldStartPageTransition({ pathname: "/settings", search: "?tab=listen" }, "/settings?tab=about"), false);
  assert.equal(shouldStartPageTransition({ pathname: "/custom", search: "?source=a" }, "/custom?source=a"), false);

  assert.equal(shouldStartPageTransition({ pathname: "/", search: "" }, "/subscriptions"), true);
  assert.equal(shouldStartPageTransition({ pathname: "/custom", search: "" }, "/custom?source=a"), true);
  assert.equal(shouldStartPageTransition({ pathname: "/custom", search: "?source=a" }, "/custom?source=b"), true);
  assert.equal(shouldStartPageTransition({ pathname: "/codex", search: "" }, "/subscriptions"), true);
});

test("subscription overview and detail classify as enter/back, all sibling switches classify as fade", () => {
  assert.equal(classifyPageTransition("/subscriptions", true, true, subscriptionIds), "enter");
  assert.equal(classifyPageTransition("/codex", true, true, subscriptionIds), "back");
  assert.equal(classifyPageTransition("/opencode-go", true, true, subscriptionIds), "back");

  // Top-level sibling switches stay pure crossfade.
  assert.equal(classifyPageTransition("/", false, false, subscriptionIds), "fade");
  assert.equal(classifyPageTransition("/", true, false, subscriptionIds), "fade");
  assert.equal(classifyPageTransition("/subscriptions", true, false, subscriptionIds), "fade");
  assert.equal(classifyPageTransition("/custom", false, false, subscriptionIds), "fade");
  assert.equal(classifyPageTransition("/settings", false, false, subscriptionIds), "fade");

  // Pinned subscription switches outside overview stay sibling fade (never cross-morph).
  assert.equal(classifyPageTransition("/", false, true, subscriptionIds), "fade");
  assert.equal(classifyPageTransition("/codex", false, true, subscriptionIds), "fade");
  assert.equal(classifyPageTransition("/codex", false, false, subscriptionIds), "fade");
});
