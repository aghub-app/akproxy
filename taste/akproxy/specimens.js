// Insert shared CSS before canvas.js clones the templates, including in solo mode.
const desktop = document.querySelector("#desktop").textContent;
for (const template of document.querySelectorAll("template[data-name]")) {
  const style = document.createElement("style");
  style.textContent = desktop + `
    :host { display:block; background:var(--taste-ground);color:var(--taste-ink);font:14px/20px var(--taste-sans) }
    * { box-sizing:border-box }
    .pad { padding:24px }
    .row { display:flex;align-items:center;gap:8px }
    button { font-family:inherit }
    .feedback { position:absolute;bottom:4px;left:24px;font-size:12px;color:var(--taste-soft) }
    :host { position:relative }
  `;
  template.content.prepend(style);
}
function feedback(root, text) {
  const output = root.querySelector("output") ?? document.createElement("output");
  output.className = "feedback";
  root.append(output);
  output.textContent = text;
  clearTimeout(output.timeout);
  output.timeout = setTimeout(() => output.remove(), 1600);
}
function toggle(btn, attr, on, off) {
  const next = btn.getAttribute(attr) !== "true";
  btn.setAttribute(attr, String(next));
  if (on) btn.textContent = next ? on : off;
  return next;
}
taste.setup("palette", root => {
  const shares = [[96.5,1.3,.9,.7,.7],[96.3,1.3,.9,.8,.7]];
  const buckets = [["fff","f1f0f1","cccccf","323232","98999a"],["0f0f0f","1d1d1e","e5e5e6","49494c","818182"]];
  root.querySelectorAll("section").forEach((section, i) => {
    const key = document.createElement("div");
    key.className = "key caption";
    const strip = document.createElement("div");
    strip.className = "band";
    buckets[i].forEach((hex, j) => {
      const part = document.createElement("i");
      part.style.cssText = `--share:${shares[i][j]};--paint:#${hex}`;
      strip.append(part);
    });
    const colors = ["ground","ink","soft","panel","selected"].map(role =>
      getComputedStyle(section).getPropertyValue("--taste-"+role).trim());
    colors.push("#00bc7d","#2b7fff","#ff2c38");
    colors.forEach((color,j) => {
      const item = document.createElement("span");
      const dot = document.createElement("i");
      dot.style.background = color;
      item.append(dot, ["底色","正文","说明","分组","选中","运行","额度","停止"][j]+" "+color);
      key.append(item);
    });
    section.append(strip,key);
  });
});
taste.setup("buttons", root => {
  root.querySelectorAll("button").forEach(btn => btn.onclick = () => feedback(root,btn.textContent+" · 已触发"));
});
taste.setup("navigation", root => {
  const items = root.querySelectorAll("button");
  for (const btn of items) btn.onclick = () => {
    items.forEach(item => item.removeAttribute("aria-current"));
    btn.setAttribute("aria-current","page");
  };
});
taste.setup("empty", root => {
  for (const btn of root.querySelectorAll("button")) btn.onclick = () =>
    feedback(root,btn === root.querySelector("button") ? "选择提供商模板" : "输入 API Key 和 Base URL");
});
taste.setup("layout", root => {
  root.host.classList.add("dark");
  const [address,show,key] = root.querySelectorAll("button");
  show.onclick = () => root.querySelectorAll(".code-value")[1].textContent =
    toggle(show,"aria-pressed","隐藏密钥","显示密钥") ? "demo-local-001" : "••••••••";
  address.onclick = () => feedback(root,"已复制地址 · 演示");
  key.onclick = () => feedback(root,"已复制密钥 · 演示");
});
function more(root) {
  const btn = root.querySelector("[aria-expanded]");
  btn.onclick = () => {
    if (!toggle(btn,"aria-expanded")) return root.querySelector(".menu").remove();
    const item = document.createElement("button");
    item.className = "menu action action-outline action-standard";
    item.style.cssText = "position:absolute;right:40px;margin-top:46px;color:#d63532";
    item.textContent = "删除账号…";
    item.onclick = () => { btn.click(); feedback(root,"删除前需确认 · 演示"); btn.focus(); };
    btn.after(item);
    item.focus();
  };
  root.addEventListener("keydown", e => {
    if (e.key === "Escape" && root.querySelector(".menu")) { btn.click(); btn.focus(); }
  });
}
taste.setup("usage", more);
taste.setup("subscription", root => {
  more(root);
  const [back,pin,add,refresh] = root.querySelectorAll("button");
  pin.onclick = () => toggle(pin,"aria-pressed","已固定","固定到侧栏");
  add.onclick = () => feedback(root,"等待授权 · 演示");
  refresh.onclick = () => feedback(root,"额度已刷新");
  back.onclick = () => feedback(root,"返回订阅总览 · 演示");
});
taste.setup("provider", root => {
  root.host.classList.add("dark");
  const open = root.querySelector("[aria-haspopup=dialog]");
  const dialog = root.querySelector("[role=dialog]");
  const disclosure = root.querySelector("[aria-controls]");
  const models = root.getElementById(disclosure.getAttribute("aria-controls"));
  disclosure.onclick = () => { models.hidden = !toggle(disclosure, "aria-expanded"); };
  function close() {
    dialog.hidden = true;
    models.hidden = true;
    disclosure.setAttribute("aria-expanded", "false");
    open.hidden = false;
    open.focus();
  }
  root.querySelector(".close").onclick = close;
  dialog.addEventListener("keydown", event => {
    if (event.key === "Escape") close();
  });
  open.onclick = () => {
    open.hidden = true;
    dialog.hidden = false;
    disclosure.focus();
  };
});
taste.setup("motion", root => {
  root.host.classList.add("dark");
  const [pause,next] = root.querySelectorAll("button");
  const stage = root.querySelector(".stage");
  const media = matchMedia("(prefers-reduced-motion: reduce)");
  let detail = false, timer;
  function schedule() {
    clearTimeout(timer);
    if (!media.matches && pause.getAttribute("aria-pressed") !== "true") timer = setTimeout(render, 2800);
  }
  function render() {
    detail = !detail;
    stage.className = detail ? "stage in" : "stage out";
    stage.firstChild.textContent = detail ? "demo@example.test" : "Atlas";
    stage.lastChild.textContent = detail ? "每周剩余 48%" : "1 个账号";
    next.textContent = detail ? "返回" : "查看账号";
    schedule();
  }
  function preference() { pause.disabled = media.matches; schedule(); }
  pause.onclick = () => { toggle(pause,"aria-pressed","继续","暂停"); schedule(); };
  next.onclick = render;
  media.addEventListener("change",preference);
  preference();
  return () => {clearTimeout(timer);media.removeEventListener("change",preference);};
});
