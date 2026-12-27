// pnpm run test:taste — no server, desktop process, real accounts or clipboard.
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { build } from "vite";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { chromium, webkit } from "playwright";

const fromHere = name => fileURLToPath(new URL(name, import.meta.url));
const fixture = fromHere("./fixture.mjs");
const {output} = await build({
  root: fromHere("../"), configFile: false, plugins: [react(), tailwindcss()], logLevel: "error",
  resolve: {alias: {"@": fromHere("../src"), "@wailsio/runtime": fixture, "../../bindings/akproxy/app": fixture}},
  build: {write: false, minify: false},
});
const assets = new Map(output.map(file => ["/" + file.fileName, file]));
const types = {js: "text/javascript", css: "text/css", woff2: "font/woff2", png: "image/png", html: "text/html"};
const issues = [];

async function checkCanvas(browser) {
  const url = new URL("../../taste/akproxy/index.html", import.meta.url).href;
  const page = await browser.newPage({viewport: {width: 1120, height: 760}});
  page.setDefaultTimeout(5000);
  page.on("pageerror", error => issues.push(`canvas: ${error}`));
  await page.route(/^https?:/, route => route.abort());
  await page.goto(url);
  await page.waitForFunction(() => document.querySelectorAll(".tc-item").length === 12);
  await page.goto(url + "?solo=provider");
  const pin = page.locator("[aria-pressed]");
  await pin.click();
  assert.equal(await pin.innerText(), "已固定");
  await page.goto(url + "?solo=layout");
  await page.locator("[aria-pressed]").click();
  assert.equal(await page.locator(".code-value").last().innerText(), "demo-local-001");
  await page.goto(url + "?solo=motion");
  await page.emulateMedia({reducedMotion: "reduce"});
  await page.locator("button:disabled").waitFor();
  await page.locator("button:enabled").click();
  assert.equal(await page.locator(".stage").evaluate(el => getComputedStyle(el).animationName), "fade");
  console.log(browser.browserType().name(), "offline canvas and interactions passed");
  await page.close();
}

async function check(browser, locale, colorScheme) {
  const label = [browser.browserType().name(), locale, colorScheme].join(" ");
  const page = await browser.newPage({viewport: {width: 1120, height: 760}, locale, colorScheme});
  page.setDefaultTimeout(5000);
  page.on("pageerror", error => issues.push(`${label}: ${error}`));
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    const file = assets.get(url.pathname);
    if (url.host !== "desktop.test" || !file) return route.abort();
    const body = file.type === "chunk" ? file.code : file.source;
    return route.fulfill({contentType: types[file.fileName.split(".").pop()], body: Buffer.from(body)});
  });
  const find = selector => page.locator(selector);
  const viewport = find("main [data-slot=scroll-area-viewport]").first();
  const key = value => page.keyboard.press(value);
  const cases = [];
  async function scene(name, mode, route, ready, verify) {
    try {
      await page.goto(`http://desktop.test/index.html?mode=${mode}&case=${name}#/${route}`);
      await find(ready).first().waitFor();
      await page.evaluate(() => document.fonts.ready);
      assert.equal(await page.locator("html").getAttribute("lang"), locale);
      assert.equal(await page.locator("html").evaluate(el => el.classList.contains("dark")), colorScheme === "dark");
      await verify();
      await geometry();
      cases.push(name);
    } catch (e) {
      console.error(label, name, e.message.slice(0, 320));
      issues.push(`${label} ${name}: ${e.message.slice(0, 320)}`);
    }
  }
  async function geometry() {
    await find("[role=tabpanel][data-ending-style]").waitFor({state: "hidden"});
    await page.evaluate(async () => {
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const animations = document.querySelector("[role=dialog]")?.getAnimations() || [];
      await Promise.allSettled(animations.map(animation => animation.finished));
    });
    const failures = await page.evaluate(() => {
      const errors = [];
      const visible = selector => Array.from(document.querySelectorAll(selector)).filter(el => el.getClientRects().length);
      const box = el => el.getBoundingClientRect();
      const center = el => box(el).top + box(el).height / 2;
      const near = (a, b, what) => { if (Math.abs(a - b) > 0.6) errors.push(what + " " + a + " vs " + b); };
      const first = visible("main .page-row")[0];
      if (first) {
        near(center(first), center(document.querySelector("nav a")), "first row");
        near(box(first).left, 312, "start");
      }
      for (const [selector, size, line, weight] of [
        [".page-title",20,28,600], [".section-title",18,24,600], [".card-title",16,22,600],
        [".field-label, .action",14,20,500], [".caption",12,16,400], [".code-block",12,20,400],
      ]) {
        for (const el of visible(selector)) {
          const style = getComputedStyle(el);
          near(parseFloat(style.fontSize),size,selector+" size");
          near(parseFloat(style.lineHeight),line,selector+" line");
          near(Number(style.fontWeight),weight,selector+" weight");
          if (style.letterSpacing !== "normal" && parseFloat(style.letterSpacing) !== 0) errors.push(selector+" tracking");
        }
      }
      for (const el of visible(".action-standard, .action-compact, .field-control")) {
        near(el.offsetHeight, el.matches(".action-compact,.field-compact") ? 28 : 32, "control "+el.textContent.slice(0,15));
        if (box(el).right > innerWidth || box(el).left < 0) errors.push("control clipped");
      }
      for (const el of visible(".card-head, .page-row, [role=dialog], .action, [data-slot=scroll-area-viewport]")) {
        if (el.scrollWidth > el.clientWidth + 1) errors.push("overflow "+el.className.slice(0,20));
      }
      const content = visible("main .page-header + *:not([hidden])")[0];
      if (content) near(box(content).top,document.querySelectorAll("main .page-row").length === 2 ? 165 : 113,"body");
      return errors;
    });
    assert.deepEqual(failures, []);
  }

  for (const [name, mode, route] of [["intro","empty",""],["empty","empty","custom"],["stopped","stopped",""]]) {
    await scene(name, mode, route, ".empty-state", async () => {
      const media = await find("[data-slot=empty-media] svg").boundingBox();
      const group = await find(".empty-state > :last-child").boundingBox();
      assert.equal(media.width, 40);
      assert.ok(Math.abs((media.y + group.y + group.height) / 2 - 372.5) < 1);
      assert.equal(await find(".empty-actions > *").count(), name === "stopped" ? 0 : 2);
      assert.notEqual(await find(".page-title").innerText(), await find("nav [aria-current]").innerText());
    });
  }
  await scene("connect", "one", "", ".connect-grid", async () => {
    const cards = find(".connect-grid > .card-surface");
    assert.equal((await cards.nth(0).boundingBox()).width * 2, (await cards.nth(1).boundingBox()).width);
    assert.equal((await find("main").innerText()).match(/••••••••/g)?.length >= 3, true);
    await cards.nth(1).locator("[data-sound=none]").click();
    assert.match(await page.evaluate(() => window.fixtureCopy), /^demo-local-/);
    await cards.nth(1).locator("[aria-pressed]").click();
    assert.equal((await find("main").innerText()).match(/demo-local-/g)?.length, 3);
    await geometry();
    await find("[role=tab]").nth(1).click();
    await find(".connect-grid").waitFor({state:"hidden"});
    assert.equal(await find("pre").count(), 3);
    assert.equal(await find("main h1.sr-only").count(), 1);
  });
  for (const mode of ["empty", "dense", "all"]) {
    await scene("overview-"+mode, mode, "subscriptions", ".directory-item", async () => {
      assert.equal(await find(".directory-item").count(), 10);
      assert.ok(await viewport.evaluate(el => el.scrollHeight <= el.clientHeight + 1));
      const starts = await find(".subscription-section").evaluateAll(groups => groups.map(group =>
        [group.querySelector("h2"), ...Array.from(group.querySelectorAll("a > span:first-child")).slice(0,2)]
          .map(el => el.getBoundingClientRect().x)));
      for (const row of starts) {
        assert.equal(row[0],row[1]);
        assert.deepEqual(row,starts[0]);
      }
    });
  }
  await scene("account", "one", "codex", "[data-slot=progress]", async () => {
    assert.equal(await find(".card-surface").count(),1);
    assert.equal((await find(".card-surface").boundingBox()).width,354);
  });
  await scene("pinned", "dense", "codex", "[data-slot=progress]", async () => {
    assert.equal(await find("nav a").count(),8);
    assert.equal(await find(".card-surface").count(),12);
    await viewport.evaluate(el => el.scrollTop = el.scrollHeight);
    const back = find("main a[href='#/subscriptions']");
    await key("Tab");
    await back.focus();
    assert.ok(await back.evaluate(el => getComputedStyle(el).outlineWidth === "2px"));
    assert.equal((await back.boundingBox()).y, 63);
    await key("Enter");
    await find(".directory-item").first().waitFor();
    await page.waitForFunction(() => !document.documentElement.dataset.viewTransition);
  });
  await scene("key", "dense", "opencode-go", ".card-title", async () => {
    assert.equal(await find(".card-surface").count(),1);
  });
  await scene("dense", "dense", "custom", ".source-open", async () => {
    assert.equal(await find(".source-open").count(),30);
    assert.equal((await find(".source-list .card-title > svg").nth(2).boundingBox()).width,20);
    const search = find("input[type=search]");
    await viewport.evaluate(el => el.scrollTop = el.scrollHeight);
    assert.equal((await search.boundingBox()).y,64);
    await search.fill("4102");
    const trigger = find(".source-open");
    await trigger.waitFor();
    assert.equal(await trigger.count(),1);
    await key("Tab");
    await trigger.focus();
    await key("Enter");
    const dialog = find("[role=dialog]");
    await dialog.waitFor();
    await dialog.locator("[aria-expanded=false]").click();
    assert.equal(await dialog.locator("li").count(),3);
    await key("Escape");
    await dialog.waitFor({state:"hidden"});
    await page.waitForFunction(() => document.activeElement.matches(".source-open"));
  });
  await scene("private", "private", "custom?source=src2", ".source-open", async () => {
    await find(".source-open").click();
    await find("[role=dialog]").waitFor();
    assert.doesNotMatch(await find("body").innerText(), /demo…|international-research-team/);
    assert.match(await find("[role=dialog]").innerText(), /••••••••/);
  });
  await scene("templates", "empty", "custom", ".empty-actions", async () => {
    await find(".empty-actions button").first().click();
    const dialog = find("[role=dialog]");
    await dialog.locator("input").fill("deepseek");
    const entry = dialog.locator(".directory-item");
    await entry.waitFor();
    assert.equal(await entry.count(), 1);
    assert.equal(await entry.locator(".caption").evaluate(el => el.offsetHeight),16);
    await entry.click();
    await dialog.locator("input[type=password]").waitFor();
    await geometry();
    await key("Escape");
    await dialog.waitFor({state:"hidden"});
    await find(".empty-actions button").last().click();
    await dialog.locator("input[type=text]").waitFor();
    assert.equal(await dialog.locator("input").count(),2);
    assert.ok(await dialog.locator("[type=submit]").isDisabled());
  });
  await scene("settings", "one", "settings", ".field-label", async () => {
    const tabs = find("[role=tab]");
    assert.equal(await tabs.count(),7);
    for (const tab of await tabs.all()) {
      await tab.click();
      await find("[role=tabpanel]:visible:not([inert])").waitFor();
      await geometry();
    }
    await page.evaluate(() => dispatchEvent(new CustomEvent("updates:new-release",{detail:{version:"2.0.0"}})));
    await find("[role=dialog]").waitFor();
  });
  await scene("failure", "error", "custom", "main [role=alert]", async () => {
    assert.equal(await find(".empty-state").count(), 0);
    await page.evaluate(() => { window.retry = true; });
    await find("main [role=alert] button").click();
    await find(".empty-state").waitFor();
  });
  await scene("masked-account", "private", "codex", ".card-title", async () => {
    assert.doesNotMatch(await find("main").innerText(), /@example.test/);
    const menu = find(".card-head [aria-haspopup=menu]").first();
    await menu.click();
    await find("[role=menuitem]").click();
    await find("[role=alertdialog]").waitFor();
    assert.doesNotMatch(await find("[role=alertdialog]").innerText(), /@example.test/);
    await key("Escape");
    await find("[role=alertdialog]").waitFor({state:"hidden"});
  });
  await scene("motion", "dense", "subscriptions", ".directory-item", async () => {
    await page.emulateMedia({reducedMotion:"reduce"});
    await page.waitForFunction(() => matchMedia("(prefers-reduced-motion: reduce)").matches);
    await find("main a[href='#/codex']").click();
    await find(".page-title").waitFor();
    assert.equal(await find("main .page-header a span").first().evaluate(el => getComputedStyle(el).transitionDuration), "0s");
    await page.emulateMedia({reducedMotion:"no-preference"});
    await page.waitForFunction(() => !matchMedia("(prefers-reduced-motion: reduce)").matches);
    await page.waitForFunction(() => getComputedStyle(document.querySelector("main .page-header a span")).transitionDuration === "0.1s");
    for (const link of [0,1,2,0,2,1]) await find("nav a").nth(link).click();
    await find(".directory-item").first().waitFor();
    await page.waitForFunction(() => !document.documentElement.dataset.viewTransition && !document.querySelector(".vt-subscription-icon"));
    assert.equal(await find(".directory-item").count(), 10);
  });
  console.log(label, cases.length, cases.join(", "));
  await page.close();
}

for (const engine of [chromium, webkit]) {
  const browser = await engine.launch();
  try {
    await checkCanvas(browser);
    for (const locale of ["zh-CN", "en"]) {
      await Promise.all(["light", "dark"].map(theme => check(browser, locale, theme)));
    }
  } finally { await browser.close(); }
}
assert.equal(issues.length, 0, issues.join("\n"));
