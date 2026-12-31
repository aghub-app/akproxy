import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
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
  await provider.click();
  assert.equal(await page.getByRole("radio").count(), 2);
  assert.equal(await find.inputValue(), "");
  assert.equal(await page.locator(".plugin-store-card").count(), 3);
  await screenshot("store");
  await find.fill("kiro");
  await gateway.click();
  assert.equal(await find.inputValue(), "model-map");
  await find.fill("");
  await storeCard("系统提示词").waitFor();
  // Measure the grid independent of the category's animated translateY.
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
  await page.getByLabel(title("目标模型", "Target model")).fill("v0-pro");
  await screenshot("mapping");
  await button(title("保存", "Save")).click();
  await dialog.waitFor({ state: "hidden" });
  await page.getByText("模型重定向", { exact: true }).click();
  assert.equal(await page.getByLabel(title("目标模型", "Target model")).inputValue(), "v0-pro");
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await installGateway("系统提示词");
  await setup.click();
  await dialog.locator("textarea").fill("unsaved");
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
  await back.click();
  assert.equal(await find.inputValue(), "model-map");
  await find.fill("");
  assert.equal(await page.locator(".plugin-collection").count(), 2);
  assert.equal(await page.locator(".plugin-entry").count(), 4);
  for (const name of ["模型重定向", "系统提示词", "工具参数修复"]) {
    assert.equal(await page.getByRole("switch", { name: new RegExp(name) }).getAttribute("aria-checked"), "true");
  }
  await store.click();
  assert.equal(await find.inputValue(), "kiro");
  await gateway.click();
  assert.equal(await storeCard("模型重定向").count(), 0);
  await find.fill("model-map");
  await storeCard("模型重定向").click();
  assert.equal(await page.getByLabel(title("目标模型", "Target model")).inputValue(), "v0-pro");
  await page.keyboard.press("Escape");
  await dialog.waitFor({state:"hidden"});
  await go("subscriptions");
  await button(title("添加订阅", "Add subscription")).click();
  await dialog.getByRole("button", { name: "Cursor", exact: true }).waitFor();
  assert.equal(await dialog.locator(".picker-service-item").filter({ hasText: "Vercel v0" }).count(), 0);
  await screenshot("add");
  await dialog.getByRole("searchbox").fill("v0");
  await dialog.locator(".picker-service-item").filter({ hasText: "Vercel v0" }).click();
  await dialog.getByText("@magpie-community/opencode-v0-auth").waitFor();
  await screenshot("install");
  const hosts = dialog.locator(".plugin-source [data-slot=tooltip-trigger]");
  assert.equal(await hosts.innerText(), "api.v0.dev");
  assert.equal(await dialog.getByRole("button", { name: title("编辑", "Edit") }).count(), 0);
  assert.ok(await hosts.evaluate(el => el.scrollWidth <= el.clientWidth && el.tabIndex < 0));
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
  await dialog.locator(".plugin-source [tabindex='0']").waitFor();
  assert.ok(await hosts.evaluate(el => {
    const style = getComputedStyle(el);
    return el.scrollWidth > el.clientWidth && style.textOverflow === "ellipsis" &&
      style.whiteSpace === "nowrap" && el.clientHeight <= parseFloat(style.lineHeight) + 1;
  }));
  await hosts.hover();
  const tooltip = page.locator('[data-slot="tooltip-popup"]');
  await tooltip.waitFor();
  assert.equal((await tooltip.innerText()).trim().split("\n").length, 15);
  await screenshot("scope");
  await dialog.locator("summary").click();
  const footer = dialog.locator('[data-slot="dialog-footer"], .detail-aside');
  const insideWindow = async () => {
    await dialog.evaluate(async (el) => {
      await Promise.all(el.getAnimations().map(a => a.finished.catch(() => {})));
    });
    assert.ok(await footer.evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
  };
  await insideWindow();
  assert.ok(await dialog.locator("textarea").evaluateAll(nodes => nodes.length === 2 && nodes.every(el =>
    el.getBoundingClientRect().bottom <= el.parentElement.getBoundingClientRect().bottom + 1)));
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await store.click();
  await storeCard("Vercel v0").click();
  await button(title("安装并启用", "Install and enable")).click();
  const alert = dialog.getByRole("alert");
  await alert.waitFor();
  assert.ok(await dialog.evaluate(el => {
    const warning = el.querySelector(".plugin-advice");
    const error = el.querySelector("[role=alert]");
    return error.getBoundingClientRect().top - warning.getBoundingClientRect().bottom >= 12 &&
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
  await deployment.click();
  await page.getByRole("option", {name: "GitHub Enterprise"}).click();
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
  await dialog.getByText("demo-model-94", {exact:true}).click();
  await insideWindow();
  assert.ok(await checkLayout());
  assert.deepEqual(await actions.boundingBox(), position);
  await page.setViewportSize(size);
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
  await dialog.getByText(/local files|本机文件/).waitFor();
  assert.ok(await button(title("安装并启用", "Install and enable")).isDisabled());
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
