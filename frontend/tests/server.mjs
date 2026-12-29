import assert from "node:assert/strict";

// Exercise the renderer over insecure HTTP, without touching the user's
// clipboard, opening a real OAuth tab, or talking to any provider.
export async function checkServer(page) {
  const button = name => page.getByRole("button", {name, exact: true});
  const dialog = page.getByRole("dialog").last();
  const input = page.locator("#callback-address");
  const base = "http://desktop.test/index.html?mode=server#/";
  const copied = () => page.evaluate(() => window.webCopy);
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", {value: undefined});
    document.execCommand = action => {
      if (action !== "copy" || !(document.activeElement instanceof HTMLTextAreaElement)) return false;
      window.webCopy = document.activeElement.value;
      return true;
    };
    window.open = (...args) => { window.openArgs = args; };
  });
  await page.goto(base);
  await page.locator(".doc-kv-row").first().waitFor();
  assert.equal(await page.getByRole("tab", {name: "API", exact: true}).getAttribute("aria-selected"), "true");
  await page.locator(".doc-kv-row").first().getByRole("button").last().click();
  assert.equal(await copied(), "http://desktop.test:8317/v1");
  assert.equal(await page.locator("textarea").count(), 0);
  await page.goto(base + "settings?tab=about");
  await page.getByText(/Server ·/).waitFor();
  assert.doesNotMatch(await page.locator("body").innerText(), /检查更新|上次检查|更新通道|自动更新/);

  await page.goto(base + "subscriptions");
  await button("重新授权").click();
  await input.waitFor();
  assert.match(await dialog.innerText(), /重新授权 Claude 账号[\s\S]*原账号 studio@example.test/);
  assert.equal(await button("返回").count(), 0);
  assert.equal(await page.evaluate(() => window.login.site), "claude0");
  await button("取消").click();
  await button("添加订阅").click();
  await dialog.getByRole("button", {name: /^Claude/}).click();
  await input.waitFor();
  assert.equal(await dialog.evaluate(el => el.offsetWidth), 448);
  assert.ok(await button("完成登录").isDisabled());
  await button("复制链接").click();
  const url = await copied();
  assert.match(url, /^https:\/\/example\.test\/auth\//);
  assert.ok(!(await dialog.innerText()).includes(url));
  await button("打开授权页").click();
  assert.deepEqual(await page.evaluate(() => window.openArgs), [url, "_blank", "noopener,noreferrer"]);
  await input.fill("wrong link");
  await button("完成登录").click();
  await dialog.getByRole("alert").waitFor();
  assert.equal(await input.inputValue(), "wrong link");
  await page.evaluate(() => { window.login.phase = "expired"; });
  await button("重新生成").click();
  await page.waitForFunction(() => document.querySelector("#callback-address")?.value === "");
  await button("复制链接").click();
  assert.notEqual(await copied(), url);
  await input.fill("http://localhost:9999/cb?code=fixture");
  await button("完成登录").click();
  await input.waitFor({state: "detached"});

  await button("添加订阅").click();
  for (const [name, site] of [["Meta","meta"], ["GitHub Copilot","copilot"], ["Grok","grok"], ["Codex","codex"], ["Kimi","kimi"]]) {
    await dialog.getByRole("button", {name, exact: true}).click();
    if (site === "kimi") await button("登录").click();
    await page.getByText(site + "-1234", {exact: true}).waitFor();
    await button("复制验证码").click();
    assert.equal(await copied(), site + "-1234");
    if (site === "kimi") {
      await dialog.getByText("国际站").click();
      await page.getByText("kimi-ai-1234", {exact: true}).waitFor();
    }
    await button("返回").click();
    await page.locator(".picker-grid").waitFor();
    assert.equal(await page.evaluate(() => window.login), null);
  }
  assert.equal(await page.evaluate(() => window.fixtureCopy), undefined);
  console.log(page.context().browser().browserType().name(), "server interactions passed");
}
