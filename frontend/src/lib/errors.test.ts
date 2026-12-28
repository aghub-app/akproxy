import assert from "node:assert/strict";
import test from "node:test";
import { formatAppError, parseAppError } from "./errors.ts";

test("parseAppError extracts structured payload from Wails RuntimeError cause", () => {
  const err = new Error("raw go error");
  (err as Error & { cause?: unknown }).cause = {
    code: "PORT_IN_USE",
    message: "端口已被占用",
    params: { port: "8317" },
    fix: "switch_free_port",
  };
  const parsed = parseAppError(err);
  assert.equal(parsed?.code, "PORT_IN_USE");
  assert.equal(parsed?.fix, "switch_free_port");
  assert.equal(parsed?.params?.port, "8317");
});

test("formatAppError maps standard error codes to friendly zh-CN and en copy", () => {
  const portErr = new Error("listen tcp 127.0.0.1:8317: bind: address already in use");
  (portErr as Error & { cause?: unknown }).cause = {
    code: "PORT_IN_USE",
    params: { port: "8317" },
    fix: "switch_free_port",
  };
  const zh = formatAppError(portErr, "zh-CN");
  assert.equal(zh.title, "端口 8317 已被其他程序占用");
  assert.equal(zh.fix, "switch_free_port");

  const en = formatAppError(portErr, "en");
  assert.equal(en.title, "Port 8317 is already in use");
  assert.equal(en.fix, "switch_free_port");

  const timeout = formatAppError({ code: "UPSTREAM_TIMEOUT" }, "en");
  assert.equal(timeout.title, "Request timed out. Check your network or outbound proxy.");
});

test("formatAppError falls back cleanly for plain string errors", () => {
  const res = formatAppError(new Error("操作失败"), "en");
  assert.equal(res.code, "UNKNOWN");
  assert.equal(res.title, "Operation failed");
});

test("region-blocked login points to the outbound proxy, not API key replacement", () => {
  const err = { cause: { code: "REGION_BLOCKED", fix: "open_settings_service", message: "code_exchange_failed" } };
  const zh = formatAppError(err, "zh-CN");
  assert.equal(zh.title, "当前地区不受支持，请检查出站代理和节点地区");
  assert.equal(zh.fix, "open_settings_service");
  assert.equal(formatAppError(err, "en").title, "This region is unsupported. Check your outbound proxy and its exit region.");
});
