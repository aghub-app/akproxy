import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";

async function checkStoreTransition(page, button, direction) {
  await page.evaluate(() => {
    const start = document.startViewTransition.bind(document);
    document.startViewTransition = update => {
      delete document.startViewTransition;
      const transition = start(update);
      window.storeAnimations = transition.ready.then(() => document.getAnimations()
        .filter(a => /^::view-transition-(old|new)\(page-content\)$/.test(a.effect?.pseudoElement))
        .map(a => a.animationName).sort());
      return transition;
    };
  });
  await button.click();
  assert.deepEqual(await page.evaluate(() => window.storeAnimations), [
    `vt-${direction}-in`, `vt-${direction}-out`,
  ]);
  await page.waitForFunction(() => !document.documentElement.dataset.viewTransition);
}

async function checkInstalledMorph(page, dialog) {
  // Observe the native snapshots at ready, even on a fast or loaded runner.
  await page.evaluate(() => {
    const start = document.startViewTransition.bind(document);
    window.pluginMorphs = [];
    document.startViewTransition = (update) => {
      const transition = start(update);
      const direction = document.documentElement.dataset.cardTransition;
      void transition.ready.then(() => {
        const groups = document.getAnimations().map(a => a.effect?.pseudoElement);
        const shared = ["surface", "icon", "title"].filter(part =>
          groups.includes(`::view-transition-group(card-morph-${part})`));
        window.pluginMorphs.push([direction, shared]);
      }, () => window.pluginMorphs.push([direction, "skipped"]));
      return transition;
    };
  });
  const settled = () => page.waitForFunction(() => !document.querySelector("[data-card-transition], [data-vt-card-active]"));
  for (const name of ["Cursor", "模型重定向"]) {
    const row = page.locator(".plugin-left").filter({ hasText: name });
    await row.click();
    await dialog.waitFor();
    await settled();
    assert.equal(await dialog.locator("[data-morph-modal-title]").innerText(), name);
    assert.equal(await row.isVisible(), false);
    assert.equal(await page.locator(".plugin-entry:visible").count(), 3);
    await page.keyboard.press("Escape");
    await dialog.waitFor({ state: "hidden" });
    await settled();
    assert.equal(await row.isVisible(), true);
    assert.deepEqual(await page.evaluate(() => window.pluginMorphs.splice(0)), [
      ["open", ["surface", "icon", "title"]], ["close", ["surface", "icon", "title"]],
    ]);
  }
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.locator(".plugin-left").filter({ hasText: "Cursor" }).click();
  await dialog.waitFor();
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await page.emulateMedia({ reducedMotion: "no-preference" });
  assert.deepEqual(await page.evaluate(() => {
    delete document.startViewTransition;
    return window.pluginMorphs;
  }), []);
}

export async function checkPlugins(page, locale, theme) {
  const b = page.context().browser().browserType().name();
  const en = locale === "en";
  const title = (zh, english) => (en ? english : zh);
  const screenshot = async (name) => {
    if (process.env.PLUGIN_SCREENSHOTS && b === "chromium") {
      const dir = process.env.PLUGIN_SCREENSHOTS;
      await mkdir(dir, { recursive: true });
      await page.evaluate(async () => {
        await document.fonts.ready;
        // Let the dialog attach and start its opening animation before sampling.
        await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
        await Promise.all(
          document
            .getAnimations()
            .filter((a) => a.effect?.getTiming().iterations === 1)
            .map((a) => a.finished.catch(() => {})),
        );
      });
      await page.screenshot({ path: dir + "/" + name + "-" + locale + "-" + theme + ".png" });
    }
  };
  const button = (name) => page.getByRole("button", { name, exact: true });
  const dialog = page.locator('[data-slot="dialog-popup"]');
  const go = (path) =>
    page
      .locator('a[href="#/' + path + '"]')
      .first()
      .click();
  const store = button(title("插件商城", "Plugin store"));
  const back = button(title("已安装", "Installed"));
  const find = page.locator(".plugin-tools").getByRole("searchbox");
  const gateway = page.getByRole("radio", { name: title("网关重写", "Gateway rewrites") });
  const provider = page.getByRole("radio", { name: title("供应商", "Providers") });
  const storeCard = (name) => page.locator(".plugin-store-card").filter({ hasText: name });
  await page.goto("https://desktop.test/index.html?mode=plugins#/plugins");
  await store.waitFor();
  assert.equal(await page.getByRole("radio").count(), 0);
  assert.equal(await page.locator(".plugin-entry").count(), 1);
  assert.equal(await page.evaluate(() => window.catalogRequests ?? 0), 0);
  await screenshot("plugins");
  // With no cached community list, a miss should carry the query into the
  // right category once discovery completes.
  await find.fill("model-map");
  await button(title("去商城搜索", "Search the store")).click();
  await storeCard("模型重定向").waitFor();
  assert.equal(await gateway.getAttribute("aria-checked"), "true");
  assert.equal(await find.inputValue(), "model-map");
  assert.equal(await page.locator(".plugin-store-card").count(), 1);
  const indicator = page.locator(".plugin-category .selection-indicator");
  const results = page.locator(".plugin-browser");
  const clip = async () => indicator.evaluate(async el => {
    await Promise.allSettled(el.getAnimations().map(a => a.finished));
    return getComputedStyle(el).clipPath;
  });
  const gatewayClip = await clip();
  assert.notEqual(gatewayClip, "none");
  await indicator.evaluate(el => {
    el.addEventListener("transitionrun", e => {
      if (e.propertyName === "clip-path") el.dataset.moved = "yes";
    }, { once: true });
  });
  await provider.click();
  assert.equal(await page.getByRole("radio").count(), 2);
  const providerClip = await clip();
  assert.notEqual(providerClip, gatewayClip);
  assert.equal(await indicator.getAttribute("data-moved"), "yes");
  assert.equal(await results.evaluate(el => getComputedStyle(el).transform), "none");
  // Arrow keys move focus immediately. Moving on to search must not restart the fade.
  await provider.press("ArrowRight");
  assert.equal(await gateway.getAttribute("aria-checked"), "true");
  assert.equal(await indicator.evaluate(el => el.getAnimations().length), 0);
  await find.focus();
  assert.equal(await results.evaluate(el => el.getAnimations().length), 0);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await provider.click();
  assert.equal(await indicator.evaluate(el => el.getAnimations().length), 0);
  assert.equal(await clip(), providerClip);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  assert.equal(await find.inputValue(), "");
  assert.equal(await page.locator(".plugin-store-card").count(), 3);
  await screenshot("store");
  // A known catalog description is not a successful package review.
  await page.evaluate(() => {
    window.beforePluginReview = () => new Promise((resolve, reject) => {
      window.failReview = () => reject({ code: "PLUGIN_ERROR", params: { reason: "plugin_timeout" } });
      window.passReview = resolve;
    });
  });
  await storeCard("Kiro").click();
  const spinner = dialog.getByRole("status").locator("svg");
  const install = button(title("安装并启用", "Install and enable"));
  const reviewInfo = dialog.locator('[data-slot="dialog-description"], .plugin-source, .plugin-advice');
  const footerTop = () => dialog.locator('[data-slot="dialog-footer"]').evaluate(el => el.offsetTop);
  await spinner.waitFor();
  const top = await footerTop();
  assert.equal(await reviewInfo.count(), 0);
  assert.ok(await install.isDisabled());
  assert.notEqual(await spinner.evaluate(el => getComputedStyle(el).animationName), "none");
  await screenshot("review-pending");
  await page.evaluate(() => window.failReview());
  await dialog.getByRole("alert").waitFor();
  assert.equal(await reviewInfo.count(), 0);
  assert.ok(await install.isDisabled());
  assert.equal(await footerTop(), top);
  await screenshot("review-failed");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await button(title("重试", "Retry")).click();
  await spinner.waitFor();
  assert.equal(await spinner.evaluate(el => getComputedStyle(el).animationName), "none");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  assert.equal(await reviewInfo.count(), 0);
  await page.evaluate(() => {
    delete window.beforePluginReview;
    window.passReview();
  });
  await dialog.locator(".plugin-advice").waitFor();
  assert.equal(await reviewInfo.count(), 3);
  assert.ok(await install.isEnabled());
  assert.equal(await footerTop(), top);
  await screenshot("review-ready");
  await button(title("取消", "Cancel")).click();
  await dialog.waitFor({ state: "hidden" });
  const shelf = await results.elementHandle();
  await find.fill("no-such-package");
  await page.locator(".plugin-empty").waitFor();
  await find.fill("kiro");
  assert.ok(await results.evaluate((el, previous) => el === previous, shelf));
  await shelf.dispose();
  await gateway.click();
  assert.equal(await find.inputValue(), "model-map");
  await find.fill("");
  await storeCard("系统提示词").waitFor();
  // Both columns remain stationary throughout the fade.
  const cells = await page.locator(".plugin-store-card").evaluateAll((cards) =>
    cards.map(el => ({ top: el.offsetTop, left: el.offsetLeft, right: el.offsetLeft + el.offsetWidth,
      overflow: el.scrollWidth - el.clientWidth })),
  );
  assert.equal(cells[0].top, cells[1].top);
  assert.ok(cells[0].right < cells[1].left);
  assert.deepEqual(cells.filter(cell => cell.overflow > 0), []);
  const setup = button(title("去配置", "Configure"));
  async function installGateway(name) {
    const card = storeCard(name);
    const index = () => card.evaluate(el => [...el.parentElement.children].indexOf(el));
    const before = await index();
    await card.click();
    await dialog.locator(".plugin-advice").waitFor();
    assert.doesNotMatch(await dialog.innerText(), /读写文件|read and write files/);
    assert.equal(await dialog.locator('input, textarea, summary, [role="switch"], [role="combobox"]').count(), 0);
    await button(title("安装并启用", "Install and enable")).click();
    await dialog.waitFor({ state: "hidden" });
    await card.getByText(title("已安装", "Installed"), {exact: true}).waitFor();
    assert.equal(await index(), before);
    assert.equal(await page.getByRole("switch").count(), 0);
  }
  await installGateway("模型重定向");
  await setup.click();
  const original = page.getByLabel(title("原模型", "Original model"));
  assert.equal(await original.inputValue(), "");
  await original.fill("fast");
  const target = page.getByLabel(title("目标模型", "Target model"));
  const addMapping = button(title("添加映射", "Add mapping"));
  const save = button(title("保存", "Save"));
  const cancel = button(title("取消", "Cancel"));
  const uninstall = button(title("卸载", "Uninstall"));
  const auto = dialog.getByRole("switch", { name: title("自动更新", "Automatic updates") });
  const checkPosition = async (height = 576) => {
    // Use layout coordinates so card morphs and popup scale don't affect the measurement.
    const box = await dialog.evaluate(el => ({
      top: el.offsetTop, height: el.offsetHeight, viewport: innerHeight,
    }));
    assert.equal(box.height, Math.min(height, box.viewport - 32));
    assert.ok(Math.abs(box.top * 2 + box.height - box.viewport) <= 1, JSON.stringify(box));
  };
  const checkColumns = async () => {
    await checkPosition();
    assert.ok(await dialog.evaluate(el => {
      const left = el.querySelector(".detail-aside").getBoundingClientRect();
      const right = el.querySelector(".detail-layout > section").getBoundingClientRect();
      const footer = el.querySelector("[data-slot=dialog-footer]").getBoundingClientRect();
      return left.right < right.left && Math.abs(left.top - right.top) <= 5 &&
        left.bottom <= footer.top && right.bottom <= footer.top && footer.bottom <= innerHeight &&
        el.scrollWidth <= el.clientWidth;
    }));
  };
  await target.fill("v0-pro");
  for (const [from, to] of [["default", "gpt-5.2"], ["claude-sonnet-*", "claude-sonnet-4-5"]]) {
    await addMapping.click();
    await page.waitForFunction(() => document.activeElement === [...document.querySelectorAll(".mapping-row")].at(-1).querySelector("input"));
    await original.last().fill(from);
    await target.last().fill(to);
  }
  await dialog.getByRole("heading", { name: title("模型映射", "Model mapping") }).click();
  await screenshot("mapping");
  await checkColumns();
  await original.last().fill("fast");
  await save.click();
  await dialog.getByRole("alert").waitFor();
  assert.equal(await original.last().getAttribute("aria-invalid"), "true");
  await screenshot("mapping-error");
  await original.last().fill("claude-sonnet-*");
  await target.last().clear();
  await save.click();
  assert.equal(await target.last().getAttribute("aria-invalid"), "true");
  await target.last().fill("claude-sonnet-4-5");
  const moreOptions = title("其他参数", "Other options");
  await dialog.locator("summary").filter({ hasText: moreOptions }).click();
  const extraOptions = dialog.getByRole("textbox", { name: moreOptions, exact: true });
  assert.equal(await extraOptions.inputValue(), "");
  await extraOptions.fill('{"mapping":{}}');
  await save.click();
  await dialog.getByRole("alert").waitFor();
  await extraOptions.fill('{"example_flag":false}');
  await auto.click();
  await page.evaluate(() => { window.failPluginSave = true; });
  await save.click();
  await dialog.getByRole("alert").getByText(/插件格式或配置无效|Invalid plugin or configuration/).waitFor();
  assert.equal(await target.last().inputValue(), "claude-sonnet-4-5");
  assert.equal(await auto.getAttribute("aria-checked"), "true");
  await save.click();
  await dialog.waitFor({ state: "hidden" });
  await page.getByText("模型重定向", { exact: true }).click();
  assert.equal(await target.first().inputValue(), "v0-pro");
  assert.equal(await auto.getAttribute("aria-checked"), "true");
  assert.equal(await dialog.getByRole("radio").count(), 0);
  await dialog.locator("summary").filter({ hasText: moreOptions }).click();
  assert.deepEqual(JSON.parse(await extraOptions.inputValue()), {example_flag:false});
  await original.first().fill("unsaved");
  await uninstall.click();
  await cancel.click();
  assert.equal(await original.first().inputValue(), "unsaved");
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await installGateway("系统提示词");
  await setup.click();
  await dialog.locator("textarea").fill(title("请始终用简体中文回复，保留代码里的原始标识符。", "Keep identifiers unchanged when explaining code."));
  await screenshot("prompt");
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await storeCard("系统提示词").click();
  assert.equal(await dialog.locator("textarea").inputValue(), "");
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await installGateway("工具参数修复");
  const success = page.locator('[data-slot="toast-root"]').filter({ hasText: "工具参数修复" });
  await success.waitFor();
  assert.equal(await success.locator('[data-slot="toast-action"]').count(), 0);
  await screenshot("gateway");
  await storeCard("工具参数修复").click();
  await dialog.getByRole("radio", {name: title("关闭", "Close"), exact: true}).click();
  await screenshot("mode");
  await cancel.click();
  await dialog.waitFor({ state: "hidden" });
  await checkStoreTransition(page, back, "back");
  assert.equal(await find.inputValue(), "model-map");
  await find.fill("");
  assert.equal(await page.locator(".plugin-collection").count(), 2);
  assert.equal(await page.locator(".plugin-entry").count(), 4);
  await checkInstalledMorph(page, dialog);
  for (const name of ["模型重定向", "系统提示词", "工具参数修复"]) {
    assert.equal(await page.getByRole("switch", { name: new RegExp(name) }).getAttribute("aria-checked"), "true");
  }
  await checkStoreTransition(page, store, "enter");
  assert.equal(await find.inputValue(), "kiro");
  await gateway.click();
  assert.equal(await storeCard("模型重定向").count(), 0);
  await find.fill("model-map");
  await storeCard("模型重定向").click();
  assert.equal(await original.first().inputValue(), "fast");
  assert.equal(await target.first().inputValue(), "v0-pro");
  await page.keyboard.press("Escape");
  await dialog.waitFor({state:"hidden"});
  await go("subscriptions");
  await button(title("添加订阅", "Add subscription")).click();
  await dialog.getByRole("button", { name: "Cursor", exact: true }).waitFor();
  assert.equal(await dialog.locator(".picker-service-item").filter({ hasText: "Vercel v0" }).count(), 0);
  await screenshot("add");
  await dialog.getByRole("button", { name: title("更多订阅服务", "More subscription services"), exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  await page.waitForURL(/#\/plugins$/);
  await storeCard("Vercel v0").waitFor();
  assert.equal(await provider.getAttribute("aria-checked"), "true");
  assert.equal(await storeCard("Cursor").count(), 0);
  await back.click();
  await page.locator(".plugin-entry").first().waitFor();
  await go("subscriptions");
  await button(title("添加订阅", "Add subscription")).click();
  await dialog.getByRole("button", { name: "Cursor", exact: true }).waitFor();
  await dialog.getByRole("searchbox").fill("v0");
  await dialog.locator(".picker-service-item").filter({ hasText: "Vercel v0" }).click();
  await dialog.getByText("@magpie-community/opencode-v0-auth").waitFor();
  await checkPosition(360);
  await screenshot("install");
  assert.equal(await dialog.locator(".plugin-source [data-slot=tooltip-trigger], textarea").count(), 0);
  assert.match(await dialog.innerText(), /读写文件|read and write files/);
  await button(title("返回", "Back")).click();
  assert.equal(await dialog.getByRole("searchbox").inputValue(), "v0");
  await dialog.locator(".picker-service-item").filter({ hasText: "Vercel v0" }).click();
  await button(title("安装并继续", "Install and continue")).click();
  await dialog.locator('input[type="password"]').fill("demo-key-w9a2");
  await screenshot("login");
  await button(title("添加", "Add")).click();
  await dialog.waitFor({ state: "hidden" });
  const card = page.locator(".subscription-grid li").filter({ hasText: "w9a2" });
  await card.getByText(/78%/).waitFor();
  assert.doesNotMatch(await card.innerText(), /插件|plugin/i);
  await screenshot("connected");
  await go("plugins");
  await page.getByRole("switch", { name: /Vercel v0/ }).click();
  await dialog.getByText(title("停用", "Disable"), { exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  await go("subscriptions");
  await card.getByText(title("插件已停用", "Plugin disabled")).waitFor();
  await card.getByRole("button", { name: title("启用", "Enable"), exact: true }).click();
  await dialog.getByText(title("启用", "Enable"), { exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  await card.getByText(/78%/).waitFor();
  await go("plugins");
  await page.locator(".plugin-left").filter({ hasText: "Vercel v0" }).click();
  await dialog.waitFor();
  // Optionless plugins must not render a settings tab or empty JSON box.
  assert.equal(await dialog.getByRole("radio").count(), 0);
  assert.equal(await dialog.getByLabel(title("插件配置", "Plugin settings")).count(), 0);
  const management = dialog.locator(".detail-aside");
  const advanced = management.getByRole("button", {name: title("高级", "Advanced"), exact: true});
  assert.equal(await advanced.count(), 0);
  assert.equal(await management.locator("textarea").count(), 0);
  assert.equal(await dialog.locator("section").count(), 0);
  await checkPosition(368);
  await screenshot("optionless");
  assert.equal(await dialog.getByText(/Allowed hosts|允许访问的域名/).count(), 0);
  await button(title("卸载", "Uninstall")).click();
  await dialog.getByText(title("卸载", "Uninstall"), { exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  await go("subscriptions");
  await card.getByText(title("插件已卸载", "Plugin uninstalled")).waitFor();
  await card.getByRole("button", { name: title("重新安装", "Reinstall") }).click();
  await button(title("安装并继续", "Install and continue")).click();
  await dialog.waitFor({ state: "hidden" });
  await card.getByText(/78%/).waitFor();
  await card.locator(".source-open").click();
  await dialog.getByText("v0-pro", { exact: true }).first().waitFor();
  await dialog.getByText(title("删除", "Delete"), { exact: true }).click();
  await dialog.getByText(title("删除", "Delete"), { exact: true }).click();
  await card.waitFor({ state: "detached" });
  const size = page.viewportSize();
  await page.setViewportSize({width: 820, height: 555});
  await page.goto("https://desktop.test/index.html?mode=plugin-layout#/plugins");
  await page.locator(".plugin-left").filter({hasText: "GitHub Copilot"}).click();
  const footer = dialog.locator('[data-slot="dialog-footer"], .detail-aside').last();
  const insideWindow = async () => {
    await dialog.evaluate(async (el) => {
      await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
      await Promise.all(el.getAnimations().map(a => a.finished.catch(() => {})));
    });
    assert.ok(await footer.evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
  };
  await insideWindow();
  await checkColumns();
  const unlock = management.getByRole("switch", {name: title("解除旧版域名限制", "Remove legacy host restrictions")});
  assert.equal(await unlock.count(), 0);
  const json = dialog.locator(".plugin-editor").getByLabel(title("插件配置", "Plugin settings"));
  assert.equal(await json.inputValue(), "");
  await screenshot("provider-settings");
  assert.equal(await dialog.locator("textarea").count(), 1);
  await json.fill("[]");
  await save.click();
  assert.equal(await json.getAttribute("aria-invalid"), "true");
  await json.fill('{"timeout": 30}');
  await save.click();
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".plugin-left").filter({hasText: "GitHub Copilot"}).click();
  assert.deepEqual(JSON.parse(await json.inputValue()), {timeout: 30});
  assert.equal(await unlock.count(), 0);
  await cancel.click();
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".plugin-left").filter({hasText: "Empty Reply"}).click();
  await insideWindow();
  await checkPosition(368);
  assert.equal(await dialog.locator("section, textarea, input:not([type=checkbox])").count(), 0);
  assert.ok((await dialog.boundingBox()).width <= 448);
  assert.equal(await advanced.count(), 0);
  await screenshot("compact");
  await cancel.click();
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".plugin-left").filter({hasText: "模型重定向"}).click();
  await insideWindow();
  await checkColumns();
  const fields = dialog.locator(".plugin-fields");
  assert.ok(await fields.evaluate(el => el.scrollHeight > el.clientHeight));
  await addMapping.click();
  await original.last().fill("new");
  await save.click();
  await dialog.getByRole("alert").waitFor();
  await insideWindow();
  await checkColumns();
  await screenshot("long-mapping");
  await fields.evaluate(el => { el.scrollTop = 0; });
  await save.click();
  await page.waitForFunction(() => document.activeElement?.getAttribute("aria-invalid") === "true"
    && document.querySelector(".plugin-fields").scrollTop > 0);
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await store.click();
  await storeCard("Vercel v0").click();
  await button(title("安装并启用", "Install and enable")).click();
  const alert = dialog.getByRole("alert");
  await alert.waitFor();
  await checkPosition(360);
  assert.ok(await dialog.evaluate(el => {
    const warning = el.querySelector(".plugin-advice");
    const error = el.querySelector("[role=alert]");
    const footer = el.querySelector("[data-slot=dialog-footer]");
    return error.getBoundingClientRect().top - warning.getBoundingClientRect().bottom >= 12 &&
      error.getBoundingClientRect().bottom <= footer.getBoundingClientRect().top &&
      error.querySelector("svg") && getComputedStyle(error.querySelector("p")).color !== getComputedStyle(warning).color;
  }));
  await screenshot("error");
  await page.keyboard.press("Escape");
  await dialog.waitFor({state: "hidden"});
  await go("subscriptions");
  await button(title("添加订阅", "Add subscription")).click();
  await dialog.getByRole("searchbox").fill("github");
  const choices = dialog.locator(".picker-service-item").filter({hasText: "GitHub Copilot"});
  await choices.getByText(title("内置", "Built-in")).waitFor();
  await screenshot("same");
  await choices.getByText(title("Magpie 社区", "Magpie community")).click();
  await dialog.getByLabel("Account name").fill("demo");
  const secret = dialog.getByLabel("Password");
  assert.equal(await secret.getAttribute("type"), "password");
  assert.ok(await dialog.locator('[type=submit]').isDisabled());
  await secret.fill("test-value");
  await dialog.getByRole("combobox").click();
  await page.getByRole("option", {name: "Token"}).click();
  const deployment = dialog.getByRole("combobox", {name: "Deployment"});
  await deployment.getByText("GitHub.com").waitFor();
  assert.equal(await dialog.getByLabel("Access token").count(), 0);
  await screenshot("form-public");
  await deployment.click();
  await page.getByRole("option", {name: "GitHub Enterprise"}).click();
  await dialog.getByLabel("Access token").waitFor();
  assert.ok(await deployment.evaluate(el => {
    const field = el.closest("form").querySelector('[data-slot="input-control"]');
    const a = el.getBoundingClientRect(), b = field.getBoundingClientRect();
    return Math.abs(a.width - b.width) < 1 && Math.abs(a.height - b.height) < 1 &&
      getComputedStyle(el).borderRadius === getComputedStyle(field).borderRadius;
  }));
  assert.equal(await dialog.locator('input[data-slot="input"]').count(), 1);
  const access = dialog.getByLabel("Access token");
  assert.equal(await access.getAttribute("type"), "password");
  assert.equal(await access.inputValue(), "");
  await screenshot("form");
  await access.fill("dummy");
  await dialog.locator('[type=submit]').click();
  await dialog.waitFor({state: "hidden"});
  assert.deepEqual(await page.evaluate(() => window.pluginLogin), {method: 1, key: "", inputs: {site: "enterprise", access: "dummy"}});
  await page.locator(".subscription-grid li").filter({hasText: "GitHub Copilot"}).locator(".source-open").click();
  await dialog.getByText("demo-model-0", {exact:true}).waitFor();
  await insideWindow();
  await checkPosition();
  const checkLayout = () => dialog.evaluate(el => {
    const aside = el.querySelector(".detail-aside").getBoundingClientRect();
    const models = el.querySelector(".detail-layout > section").getBoundingClientRect();
    const [first, second] = [...el.querySelectorAll(".model-tile")].map(x => x.getBoundingClientRect());
    return aside.right < models.left && Math.abs(aside.top - models.top) < 1 &&
      first.right < second.left && first.top === second.top && !el.querySelector(".detail-usage") &&
      el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight;
  });
  assert.ok(await checkLayout());
  await screenshot("models");
  const actions = dialog.locator(".detail-aside button").first();
  const position = await actions.boundingBox();
  await dialog.getByRole("searchbox").fill("demo-model-94");
  assert.equal(await dialog.locator(".model-tile").count(), 1);
  await dialog.getByRole("searchbox").fill("");
  // Near the bottom ModelList loads the next page and removes "Show more".
  await dialog.locator("section [data-slot=scroll-area-viewport]").evaluate(el => {
    el.scrollTop = el.scrollHeight;
  });
  await page.locator('[data-slot="toast-root"]').first().waitFor({ state: "hidden", timeout: 8000 });
  await dialog.getByText("demo-model-94", {exact:true}).click();
  await insideWindow();
  assert.ok(await checkLayout());
  assert.deepEqual(await actions.boundingBox(), position);
  await page.setViewportSize(size);
  for (const [mode, route] of [["one", "subscriptions"], ["dense", "custom"]]) {
    await page.goto("https://desktop.test/index.html?mode=" + mode + "#/" + route);
    await page.locator(".source-open").first().click();
    await dialog.locator(".detail-layout").waitFor();
    await checkPosition();
    await screenshot(route);
  }
  await page.goto("https://desktop.test/index.html?mode=artwork#/plugins");
  await back.waitFor();
  await back.click();
  await button(title("浏览插件商城", "Browse plugin store")).click();
  const tile = (name) => page.locator('.plugin-tile[data-kind="' + name + '"]');
  await tile("alias").locator("svg").waitFor();
  await tile("inferyard").locator("img").evaluate((el) => el.decode());
  await tile("invalid").getByText("I", { exact: true }).waitFor();
  await tile("broken").scrollIntoViewIfNeeded();
  await tile("broken").getByText("B", { exact: true }).waitFor();
  await tile("broken").click();
  await dialog.getByText("@magpie-community/broken").waitFor();
  assert.ok(await button(title("安装并启用", "Install and enable")).isEnabled());
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await tile("inferyard").click();
  await dialog.getByText("@magpie-community/inferyard").waitFor();
  assert.ok(await button(title("安装并启用", "Install and enable")).isEnabled());
  await page.goto("https://desktop.test/index.html?mode=offline#/plugins");
  await store.click();
  await page
    .getByText(title("插件目录暂时无法更新", "Could not refresh the plugin directory"), { exact: true })
    .waitFor();
  await storeCard("Vercel v0").waitFor();
  await back.click();
  await page.locator(".plugin-entry").first().waitFor();
  assert.equal(await page.getByRole("alert").count(), 0);
  await page.goto("https://desktop.test/index.html?mode=server#/plugins");
  await page.waitForURL(/#\/$/);
  assert.equal(await page.locator('a[href="#/plugins"]').count(), 0);
  console.log("PASS", b, locale, theme);
}
