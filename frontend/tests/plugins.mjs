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
  await page.goto("https://desktop.test/index.html?mode=plugins#/plugins");
  await page.locator(".plugin-entry").first().waitFor();
  assert.equal(await page.getByRole("radio").count(), 2);
  assert.equal(await page.locator(".plugin-entry").count(), 4);
  await screenshot("plugins");
  await page.getByText(title("网关重写", "Gateway rewrites"), { exact: true }).click();
  await page.getByText("模型重定向", { exact: true }).click();
  await page.getByLabel(title("目标模型", "Target model")).fill("v0-pro");
  await screenshot("mapping");
  await button(title("保存", "Save")).click();
  await dialog.waitFor({ state: "hidden" });
  await page.getByText("模型重定向", { exact: true }).click();
  assert.equal(await page.getByLabel(title("目标模型", "Target model")).inputValue(), "v0-pro");
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  await screenshot("gateway");
  await go("subscriptions");
  await button(title("添加订阅", "Add subscription")).click();
  await dialog.getByRole("button", { name: "Cursor", exact: true }).waitFor();
  assert.equal(await dialog.locator(".picker-service-item").filter({ hasText: "Vercel v0" }).count(), 0);
  await screenshot("add");
  await dialog.getByRole("searchbox").fill("v0");
  await dialog.locator(".picker-service-item").filter({ hasText: "Vercel v0" }).click();
  await dialog.getByText("@magpie-community/opencode-v0-auth").waitFor();
  await screenshot("install");
  await button(title("编辑", "Edit")).click();
  assert.equal(await dialog.locator("textarea").inputValue(), "api.v0.dev");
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
  await page.goto("https://desktop.test/index.html?mode=artwork#/plugins");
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
  await page
    .getByText(title("插件目录暂时无法更新", "Could not refresh the plugin directory"), { exact: true })
    .waitFor();
  await page.locator(".plugin-entry").first().waitFor();
  await page.goto("https://desktop.test/index.html?mode=server#/plugins");
  await page.waitForURL(/#\/$/);
  assert.equal(await page.locator('a[href="#/plugins"]').count(), 0);
  console.log("PASS", b, locale, theme);
}
