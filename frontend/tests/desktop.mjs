// pnpm run test:taste — no server, desktop process, real accounts or clipboard.
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { build } from "vite";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { chromium, webkit } from "playwright";

const fromHere = name => fileURLToPath(new URL(name, import.meta.url));
const fixture = fromHere("./fixture.mjs");
const canvasOnly = process.argv.includes("--canvas");
const {output} = canvasOnly ? {output: []} : await build({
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
  await page.waitForFunction(() => document.querySelectorAll(".tc-item").length === 14);
  assert.equal(await page.locator("template[data-name^=Application]").getAttribute("id"), "provider");
  await page.goto(url + "?solo=provider");
  const detail = page.getByRole("dialog", {name: "Meridian"});
  assert.deepEqual(await detail.locator("dd").allTextContents(),
    ["https://meridian.example.test/v1", "demo…4100", "2026年10月10日 16:00"]);
  const toggle = detail.getByRole("button", {name: "3 个模型"});
  const list = detail.locator("#models");
  assert.equal(await toggle.getAttribute("aria-controls"), "models");
  assert.ok(await list.isHidden());
  await page.keyboard.press("Tab");
  assert.ok(await toggle.evaluate(el => el.matches(":focus-visible")));
  await page.keyboard.press("Enter");
  assert.equal(await toggle.getAttribute("aria-expanded"), "true");
  assert.deepEqual(await list.locator("li:visible").allTextContents(),
    ["meridian-chat", "meridian-reason", "meridian-mini"]);
  await page.keyboard.press("Space");
  assert.equal(await toggle.getAttribute("aria-expanded"), "false");
  assert.ok(await list.isHidden());
  await page.keyboard.press("Space");
  await page.keyboard.press("Escape");
  assert.ok(await detail.isHidden());
  await page.keyboard.press("Enter");
  assert.ok(await detail.isVisible() && await list.isHidden());
  await page.goto(url + "?solo=subscription");
  assert.equal(await page.locator(".picker-grid button").count(), 6);
  await page.getByRole("button", {name: /Iris/}).click();
  assert.match(await page.locator("output").innerText(), /Iris/);
  await page.keyboard.press("Escape");
  assert.ok(await page.getByRole("dialog").isHidden());
  await page.goto(url + "?solo=empty");
  await page.getByRole("button", {name: "从模板添加"}).click();
  const search = page.getByRole("combobox");
  await search.fill("zzz");
  await search.press("Enter");
  assert.ok(await search.isVisible());
  await search.fill("");
  await search.press("ArrowDown");
  await search.press("Enter");
  assert.equal(await page.locator(".choice .section-title span").innerText(), "Northwind");
  await page.keyboard.press("Escape");
  assert.ok(await page.getByRole("dialog").isHidden());
  await page.goto(url + "?solo=fields");
  const proxy = page.locator("#proxy");
  await page.getByRole("button", {name: "保存"}).click();
  assert.ok(await page.getByRole("alert").isVisible());
  assert.equal(await proxy.getAttribute("aria-invalid"), "true");
  const errorBorder = await proxy.evaluate(el => getComputedStyle(el).borderColor);
  await proxy.hover();
  assert.equal(await proxy.evaluate(el => getComputedStyle(el).borderColor), errorBorder);
  await proxy.fill("http://127.0.0.1:7890");
  assert.ok(await page.getByRole("alert").isHidden());
  await proxy.press("Enter");
  assert.ok(await proxy.isHidden());
  const custom = page.getByRole("button", {name: "自定义"});
  await custom.click();
  await proxy.fill("draft");
  await proxy.press("Escape");
  await custom.click();
  assert.equal(await proxy.inputValue(), "http://127.0.0.1:7890");
  await page.goto(url + "?solo=navigation");
  await page.getByRole("tab", {name: "终端"}).press("ArrowRight");
  assert.equal(await page.getByRole("tab", {selected: true}).innerText(), "API");
  await page.goto(url + "?solo=layout");
  await page.locator("[aria-pressed]").click();
  assert.equal(await page.locator(".pane:visible .code-value").last().innerText(), "demo-local-001");
  await page.getByRole("button", {name: "订阅"}).click();
  assert.equal(await page.locator("nav [aria-current]").innerText(), "订阅");
  await page.goto(url + "?solo=guide");
  await page.locator(".cmd").first().click();
  assert.equal(await page.locator(".copy").first().innerText(), "已复制");
  await page.goto(url + "?solo=update");
  await page.getByRole("button", {name: "更新说明"}).click();
  assert.ok(await page.locator("#notes").isVisible());
  await page.getByRole("button", {name: "稍后"}).click();
  assert.ok(await page.locator("aside").isHidden());
  await page.getByRole("button", {name: "重新预览"}).click();
  assert.ok(await page.locator("aside").isVisible() && await page.locator("#notes").isHidden());
  await page.goto(url + "?solo=motion");
  await page.emulateMedia({reducedMotion: "reduce"});
  await page.locator("[aria-pressed]:disabled").waitFor();
  const stage = page.locator(".stage");
  const initial = await stage.getAttribute("aria-expanded");
  await stage.click();
  assert.notEqual(await stage.getAttribute("aria-expanded"), initial);
  const duration = () => page.locator(".surface").evaluate(el => getComputedStyle(el).transitionDuration);
  assert.equal(await duration(), "0s");
  await page.emulateMedia({reducedMotion: "no-preference"});
  await page.locator("[aria-pressed]:enabled").waitFor();
  assert.notEqual(await duration(), "0s");
  console.log(browser.browserType().name(), "offline canvas and interactions passed");
  await page.close();
}

// Use a viewport screenshot: locator screenshots scroll the target into view and
// could hide a regression. Check the actual ink on every side, including the top.
async function checkSourceFocus(page, trigger) {
  assert.ok(await trigger.evaluate(el => el.matches(":focus-visible")));
  const screenshot = await page.screenshot();
  const failures = await trigger.evaluate(async (el, png) => {
    const image = new Image();
    image.src = "data:image/png;base64," + png;
    await image.decode();
    const canvas = document.createElement("canvas");
    canvas.width = image.width;
    canvas.height = image.height;
    const ctx = canvas.getContext("2d");
    ctx.drawImage(image, 0, 0);
    const style = getComputedStyle(el);
    const ink = style.outlineColor.match(/\d+/g).map(Number);
    const offset = parseFloat(style.outlineOffset) + parseFloat(style.outlineWidth) / 2;
    const r = el.getBoundingClientRect();
    const header = document.querySelector("main .page-header").getBoundingClientRect();
    const viewport = el.closest("[data-slot=scroll-area-viewport]").getBoundingClientRect();
    const errors = [];
    if (r.top < header.bottom || r.bottom > viewport.bottom) errors.push("row obscured");
    function sample(x, y) {
      const pixel = ctx.getImageData(Math.floor(x), Math.floor(y), 1, 1).data;
      if (ink.some((channel, i) => Math.abs(pixel[i] - channel) > 8)) errors.push([x, y, ...pixel]);
    }
    for (const fraction of [0.25, 0.5, 0.75]) {
      const x = r.left + r.width * fraction;
      const y = r.top + r.height * fraction;
      sample(x, r.top - offset);
      sample(x, r.bottom + offset);
      sample(r.left - offset, y);
      sample(r.right + offset, y);
    }
    return errors;
  }, screenshot.toString("base64"));
  assert.deepEqual(failures, [], "Source focus ring clipped or obscured: " + JSON.stringify(failures));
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
  if (process.argv.includes("--plugins")) {
    const { checkPlugins } = await import("./plugins.mjs");
    try { await checkPlugins(page, locale, colorScheme); }
    catch (error) {console.error(label, await page.locator("body").innerText());throw error;}
    finally { await page.close(); }
    return;
  }
  if (process.argv.includes("--server")) {
    const { checkServer } = await import("./server.mjs");
    await checkServer(page);
    await page.close();
    return;
  }
  if (process.argv.includes("--i18n")) {
    const en = locale === "en";
    const alert = page.getByRole("alert");
    await page.goto("http://desktop.test/index.html?mode=runtime-error");
    await alert.getByText(en ? "Could not determine the runtime mode" : "无法读取运行模式").waitFor();
    await alert.getByRole("button", {name: en ? "Retry" : "重试"}).waitFor();
    // Before preferences can load, the saved language hint takes priority over the browser.
    await page.evaluate(value => localStorage.setItem("akproxy-language", value), en ? "zh-CN" : "en");
    await page.reload();
    await alert.getByText(en ? "无法读取运行模式" : "Could not determine the runtime mode").waitFor();
    await page.evaluate(() => { window.retry = true; });
    await alert.getByRole("button", {name: en ? "重试" : "Retry"}).click();
    await find("main").waitFor();
    await page.waitForFunction(value => document.documentElement.lang === value, locale);

    const subscriptions = "http://desktop.test/index.html?mode=device#/subscriptions";
    await page.goto(subscriptions);
    await page.getByRole("button", {name: en ? "Reauthorize" : "重新授权", exact: true}).click();
    await page.getByRole("dialog", {name: en ? "Reauthorize Meta" : "重新授权 Meta 账号", exact: true}).waitFor();
    await page.goto("http://desktop.test/index.html?mode=device&case=add#/subscriptions?add=1");
    await page.getByRole("button", {name: "GitHub Copilot"}).click();
    await page.getByRole("dialog", {name: en ? "Authorize GitHub Copilot" : "授权 GitHub Copilot 账号", exact: true}).waitFor();
    console.log(label, "startup, retry and device titles passed");
    await page.close();
    return;
  }
  if (process.argv.includes("--updates")) {
    await page.goto("http://desktop.test/index.html?mode=updates#/settings?tab=about");
    await find(".about-hero").waitFor();
    await page.evaluate(() => {
      window.fixtureUpdate = { state: "ready", readyVersion: "2.0.0-rc.2" };
      dispatchEvent(new CustomEvent("updates:checked"));
    });
    const card = find("[data-slot=update-card]");
    await card.getByRole("button", {name: /^(稍后|Later)$/}).click();
    await card.waitFor({state: "hidden"});
    const restart = find(".about-hero").getByRole("button", {name: /v2\.0\.0-rc\.2/});
    await restart.click();
    await page.waitForFunction(() => window.fixtureRestart === "2.0.0-rc.2");
    await find("#update-channel-stable").click();
    await page.waitForFunction(() => window.fixtureChannel === "stable");
    await restart.waitFor({state: "hidden"});
    assert.ok(await card.isHidden());
    console.log(label, "Later → About restart → channel reset passed");
    await page.close();
    return;
  }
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
      if (content) {
        const scroll = content.closest("[data-slot=scroll-area-viewport]").scrollTop;
        near(box(content).top + scroll, document.querySelectorAll("main .page-row").length === 2 ? 165 : 113, "body");
      }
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
        [group.querySelector("h2"), group.querySelector(".inset-group, .add-sub-grid")]
          .map(el => el.getBoundingClientRect().x)));
      for (const row of starts) {
        assert.equal(row[0], row[1]);
        assert.deepEqual(row, starts[0]);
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
  await scene("source-focus", "dense", "custom", ".source-open", async () => {
    const first = find(".source-open").first();
    const nextRow = find(".source-open").nth(2);
    const header = await find("main .page-header").boundingBox();
    assert.equal(await first.evaluate(el => parseFloat(getComputedStyle(el.closest("li")).scrollMarginTop)), header.height);
    assert.equal((await first.boundingBox()).y, 120);
    assert.ok(Math.abs((await nextRow.boundingBox()).y - 232) < 1);
    await find("input[type=search]").click();
    await key("Tab");
    await checkSourceFocus(page, first);

    // The number of intervening tab stops differs on macOS WebKit and Chromium.
    const previousMenu = find(".source-list [aria-haspopup=menu]").nth(1);
    for (let i = 0; i < 7 && !await previousMenu.evaluate(el => el === document.activeElement); i++) {
      await key("Tab");
    }
    assert.ok(await previousMenu.evaluate(el => el === document.activeElement));
    for (const direction of ["Tab", "Shift+Tab"]) {
      if (direction === "Shift+Tab") await key("Tab");
      await viewport.evaluate(el => el.scrollTop = 145);
      assert.ok((await nextRow.boundingBox()).y < header.y + header.height);
      await key(direction);
      await checkSourceFocus(page, nextRow);
    }
    const scroll = await viewport.evaluate(el => el.scrollTop);
    await key("Enter");
    await find("[role=dialog] ul li").first().waitFor();
    await key("Escape");
    await find("[role=dialog]").waitFor({state: "hidden"});
    await checkSourceFocus(page, nextRow);
    assert.equal(await viewport.evaluate(el => el.scrollTop), scroll);
  });
  await scene("dense", "dense", "custom", ".source-open", async () => {
    assert.equal(await find(".source-open").count(),30);
    assert.equal((await find(".source-list .source-row-content svg").nth(0).boundingBox()).width,22);
    const search = find("input[type=search]");
    await viewport.evaluate(el => el.scrollTop = el.scrollHeight);
    assert.equal((await search.boundingBox()).y,64);
    await search.fill("4102");
    const trigger = find(".source-open");
    await trigger.waitFor();
    assert.equal(await trigger.count(),1);
    await key("Tab");
    await checkSourceFocus(page, trigger);
    await key("Enter");
    const dialog = find("[role=dialog]");
    await dialog.waitFor();
    await dialog.locator("ul li").first().waitFor();
    assert.equal(await dialog.locator("li").count(),3);
    await key("Escape");
    await dialog.waitFor({state:"hidden"});
    await checkSourceFocus(page, trigger);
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
    assert.equal(await tabs.count(),4);
    for (const tab of await tabs.all()) {
      await tab.click();
      await find("[role=tabpanel]:visible:not([inert])").waitFor();
      await geometry();
    }
    await page.evaluate(() => {
      window.fixtureUpdate = { state: "available", latestVersion: "2.0.0" };
      dispatchEvent(new CustomEvent("updates:checked"));
    });
    await find("[data-slot=update-card]").waitFor();
    assert.equal(await find("[role=dialog]").count(), 0);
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
    if (canvasOnly) {
      await checkCanvas(browser);
      continue;
    }
    if (process.argv.includes("--server")) {
      await check(browser, "zh-CN", "light");
      continue;
    }
    if (!process.argv.includes("--plugins") && !process.argv.includes("--updates") && !process.argv.includes("--i18n")) await checkCanvas(browser);
    for (const locale of ["zh-CN", "en"]) {
      await Promise.all(["light", "dark"].map(theme => check(browser, locale, theme)));
    }
  } finally { await browser.close(); }
}
assert.equal(issues.length, 0, issues.join("\n"));
