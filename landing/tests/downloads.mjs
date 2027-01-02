import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { runInNewContext } from "node:vm";

const latest = "https://github.com/aghub-app/akproxy/releases/latest";
for (const page of ["index.html", "en/index.html"]) {
  const html = readFileSync(new URL("../dist/" + page, import.meta.url), "utf8");
  test(page + " keeps working across the installer rollout", () => {
    const anchors = [...html.matchAll(/<a [^>]*href="([^"]+)" data-download[^>]*>/g)];
    assert.equal(anchors.length, 3);
    for (const [, href] of anchors) assert.equal(href, latest);
    const script = [...html.matchAll(/<script[^>]*>([\s\S]*?)<\/script>/g)]
      .find(([, body]) => body.includes("[data-download-href]"))[1];
    for (const userAgent of ["Windows NT 10.0", "X11 Linux", "iPhone", "Android", "Macintosh"]) {
      const links = anchors.map(() => ({
        href: latest, dataset: { label: "Download {os}" },
        setAttribute(key, value) { this[key] = value; },
      }));
      const document = {
        querySelector: () => null,
        querySelectorAll: (selector) => ({
          "[data-download-href]": links.slice(0, 1), "[data-download]": links.slice(1),
        })[selector] ?? [],
      };
      runInNewContext(script, { document, navigator: { userAgent, maxTouchPoints: 0 } });
      for (const link of links) {
        assert.equal(link.href, userAgent === "Macintosh" ? latest + "/download/akproxy.dmg" : latest);
      }
    }
  });
}
