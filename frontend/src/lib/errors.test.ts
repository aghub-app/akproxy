import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { formatAppError, knownErrorCodes, parseAppError, resolveRawErrorDetail, sanitizeErrorDetail } from "./errors.ts";

const hanPattern = /[\u4e00-\u9fff]/;

function generatedErrorCodes(): string[] {
  const source = readFileSync(
    new URL("../../bindings/akproxy/internal/desktop/models.ts", import.meta.url),
    "utf8",
  );
  const block = /export enum ErrorCode \{([\s\S]*?)\n\};/.exec(source);
  assert.ok(block, "expected ErrorCode enum in generated models.ts");
  const values: string[] = [];
  for (const match of block[1].matchAll(/=\s*"([^"]*)"/g)) {
    const code = match[1];
    if (code && code !== "UNKNOWN") {
      values.push(code);
    }
  }
  assert.ok(values.length > 0, "expected non-empty ErrorCode enum");
  return values;
}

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

test("plugin storage errors point to the cache and allow retry without reinstalling", () => {
  const err = { code: "PLUGIN_ERROR", params: { reason: "plugin_storage" } };
  assert.equal(formatAppError(err, "zh-CN").title, "无法访问插件文件，请检查插件目录、缓存目录及其权限后重试");
  assert.equal(formatAppError(err, "en").title, "Cannot access plugin files. Check the plugin and cache folders and their permissions, then try again.");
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

test("GitHub rate limit error formats reset time and points to service settings", () => {
  const withReset = {
    code: "GITHUB_RATE_LIMIT",
    fix: "open_settings_service",
    params: { resetAt: "03:15" },
  };
  assert.equal(
    formatAppError(withReset, "zh-CN").title,
    "GitHub 请求频率受限（约 03:15 恢复），可切换代理节点或登录 gh 后重试",
  );
  assert.equal(formatAppError(withReset, "zh-CN").fix, "open_settings_service");
  assert.equal(
    formatAppError(withReset, "en").title,
    "GitHub rate limit reached (resets around 03:15). Switch your proxy node or sign in with gh, then try again.",
  );
  assert.equal(
    formatAppError({ code: "GITHUB_RATE_LIMIT" }, "zh-CN").title,
    "GitHub 请求频率受限，可切换代理节点或登录 gh 后重试",
  );
});

test("every generated ErrorCode is handled and produces zero untranslated Chinese in English", () => {
  const wireCodes = generatedErrorCodes();
  assert.deepEqual(
    [...knownErrorCodes].sort(),
    [...wireCodes].sort(),
    "codeFormatters in errors.ts must match generated Go ErrorCode enum 1:1",
  );

  const paramVariants: Record<string, Array<Record<string, string>>> = {
    PORT_IN_USE: [{}, { port: "8317" }],
    INVALID_PORT: [{}, { env: "AKPROXY_PORT" }],
    INVALID_LISTEN_HOST: [{}, { reason: "empty" }],
    SERVICE_START_FAILED: [{}, { reason: "create" }, { reason: "exited" }],
    GITHUB_RATE_LIMIT: [{}, { resetAt: "03:15" }],
    INVALID_BASE_URL: [{}, { reason: "empty" }, { reason: "scheme" }, { reason: "host" }, { reason: "format" }],
    AUTH_INVALID: [{}, { status: "401" }],
    MODELS_READ_FAILED: [{}, { status: "503" }, { reason: "connect" }, { reason: "size" }, { reason: "format" }],
    DUPLICATE_SOURCE: [{}, { kind: "account" }, { kind: "custom" }],
    UNSUPPORTED_PROVIDER: [{}, { reason: "browser_login" }, { provider: "foo" }],
    CATALOG_UNAVAILABLE: [{}, { status: "502" }, { provider: "openai" }],
    KEY_VALIDATION_FAILED: [{}, { provider: "OpenCode Go" }],
    LOGIN_FAILED: [
      {},
      { reason: "no_account" },
      { provider: "Meta" },
      { provider: "Meta", reason: "config" },
      { provider: "Meta", reason: "code_request" },
      { provider: "Meta", reason: "invalid_code" },
      { provider: "Meta", reason: "invalid_url" },
      { provider: "Meta", reason: "no_token" },
      { provider: "Meta", reason: "key_issue" },
      { provider: "Meta", reason: "no_key" },
      { provider: "GitHub Copilot", reason: "code_request" },
    ],
    DEVICE_CODE_EXPIRED: [{}, { provider: "Meta" }, { provider: "GitHub Copilot" }],
    DEVICE_AUTH_DENIED: [{}, { provider: "Meta" }, { provider: "GitHub Copilot" }],
    INVALID_ACCOUNT: [{}, { reason: "empty" }],
    NOT_FOUND: [{}, { resource: "account" }, { resource: "original_account" }, { resource: "source" }],
    QUOTA_NO_TOKEN: [{}, { provider: "Meta" }, { provider: "GitHub Copilot" }],
    QUOTA_UNAVAILABLE: [{}, { status: "503" }, { provider: "Meta" }],
    SUBSCRIPTION_EXPIRED: [{}, { provider: "Meta" }, { provider: "GitHub Copilot" }],
    INVALID_CHECK_INTERVAL: [{}, { maxHours: "720" }],
    CONFIG_READ_FAILED: [{}, { resource: "sources" }],
    CLI_INSTALL_FAILED: [
      {},
      { reason: "home" },
      { reason: "missing_cli" },
      { reason: "mkdir" },
      { reason: "replace" },
      { reason: "install" },
      { reason: "remove" },
      { reason: "path" },
    ],
  };

  for (const code of wireCodes) {
    const variants = paramVariants[code] ?? [{}];
    for (const params of variants) {
      // Pass a deliberate Chinese fallback message to prove known codes never leak raw Go strings.
      const payload = { code, message: "未翻译的后端原始中文", params };
      const zh = formatAppError(payload, "zh-CN");
      const en = formatAppError(payload, "en");
      assert.ok(zh.title.length > 0, `${code} (${JSON.stringify(params)}) zh-CN title is empty`);
      assert.notEqual(zh.title, "未翻译的后端原始中文", `${code} leaked fallback message in zh-CN`);
      assert.ok(en.title.length > 0, `${code} (${JSON.stringify(params)}) en title is empty`);
      assert.equal(
        hanPattern.test(en.title),
        false,
        `${code} (${JSON.stringify(params)}) leaked Chinese in English output: ${en.title}`,
      );
      assert.equal(
        /\{\w+\}/.test(en.title),
        false,
        `${code} (${JSON.stringify(params)}) left uninterpolated placeholder in English: ${en.title}`,
      );
      assert.equal(
        /\{\w+\}/.test(zh.title),
        false,
        `${code} (${JSON.stringify(params)}) left uninterpolated placeholder in zh-CN: ${zh.title}`,
      );
    }
  }
});

test("sanitizeErrorDetail redacts secrets and hides empty or duplicate raw details", () => {
  assert.equal(sanitizeErrorDetail("", "登录失败"), null);
  assert.equal(sanitizeErrorDetail("   ", "登录失败"), null);
  assert.equal(sanitizeErrorDetail("登录失败", "登录失败"), null);

  const redacted = sanitizeErrorDetail(
    "HTTP 401 Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret https://user:p4ssw0rd@proxy.local api_key=sk-proj-1234567890abcdef gho_1234567890abcdef",
    "登录失败",
  );
  assert.ok(redacted, "expected sanitized detail");
  assert.equal(redacted.includes("eyJhbGciOiJIUzI1NiJ9"), false);
  assert.equal(redacted.includes("p4ssw0rd"), false);
  assert.equal(redacted.includes("sk-proj-1234567890abcdef"), false);
  assert.equal(redacted.includes("gho_1234567890abcdef"), false);
  assert.ok(redacted.includes("[REDACTED]"));

  const payload = {
    code: "LOGIN_FAILED",
    detail: "oauth: invalid_scope (provider rejected prompt)",
  };
  const formatted = formatAppError(payload, "zh-CN");
  assert.equal(resolveRawErrorDetail(payload, formatted), "oauth: invalid_scope (provider rejected prompt)");

  const noDetail = { code: "EMPTY_API_KEY" };
  assert.equal(resolveRawErrorDetail(noDetail, formatAppError(noDetail, "zh-CN")), null);
});
