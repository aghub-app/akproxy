import assert from "node:assert/strict";
import test from "node:test";
import { normalizeService, validListenHost, validProxyURL } from "./service-settings.ts";

const settings = {
  listenMode: "local", port: 8317, customHost: "", clientApiKeys: ["fixture"], clientKeyEntries: null,
  proxyMode: "system", proxyUrl: "", routingStrategy: "round-robin", debug: false,
};

test("normalizeService narrows proxy mode and preserves legacy proxy URLs", () => {
  const proxyUrl = "socks5h://localhost:1080";
  const custom = normalizeService({ ...settings, proxyMode: "custom", proxyUrl });
  assert.equal(custom.proxyMode, "custom");
  assert.equal(custom.proxyUrl, proxyUrl);
  assert.equal(normalizeService({ ...settings, proxyUrl }).proxyUrl, "");
  assert.equal(normalizeService({ ...settings, proxyMode: "unknown" }).proxyMode, "system");
  assert.equal(normalizeService({ ...settings, proxyMode: "", proxyUrl }).proxyMode, "custom");
  assert.deepEqual(custom.clientKeyEntries, [{ key: "fixture", label: "", createdAt: "" }]);
});

test("custom proxy requires a supported URL with a host and a valid optional port", () => {
  for (const url of ["http://127.0.0.1:7890", "https://proxy.test/", "socks5://user:pass@proxy.test:1080", "socks5h://[::1]:1080"]) {
    assert.equal(validProxyURL(url), true, url);
  }
  for (const url of ["", "proxy.test:7890", "http://", "http:///host", "https://:443", "ftp://example.test",
    "http://a b", "socks5://example.test:0", "http://proxy:65536", "http://proxy:", "http://proxy/path"]) {
    assert.equal(validProxyURL(url), false, url);
  }
});

test("custom listen host accepts IPv4, IPv6, and hostnames without scheme or port", () => {
  for (const host of ["192.168.1.8", "127.0.0.1", "0.0.0.0", "::1", "fe80::1%en0", "localhost", "mac-studio.local"]) {
    assert.equal(validListenHost(host), true, host);
  }
  for (const host of ["", "  ", "http://127.0.0.1", "192.168.1.8:8317", "192.168.1.999", "192.168.1", "a b", "127.0.0.1/path", "foo\\bar", "-bad.host"]) {
    assert.equal(validListenHost(host), false, host);
  }
});
