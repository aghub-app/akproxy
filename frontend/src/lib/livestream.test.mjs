import assert from "node:assert/strict";
import test from "node:test";
import { maskAccountLabel, sourceKeyLabel } from "./livestream.ts";

test("livestream mode replaces an email and leaves other labels", () => {
  assert.equal(maskAccountLabel("ada@example.com", true), "••••@••••");
  assert.equal(maskAccountLabel("ada@example.com", false), "ada@example.com");
  assert.equal(maskAccountLabel("workspace-key", true), "workspace-key");
  assert.equal(maskAccountLabel("••••@••••", true).includes("ada"), false);
});

test("livestream mode hides even the masked API key suffix without inventing a missing key", () => {
  assert.equal(sourceKeyLabel("sk-de…0001", true), "••••••••");
  assert.equal(sourceKeyLabel("sk-de…0001", false), "sk-de…0001");
  assert.equal(sourceKeyLabel("", true), "");
});
