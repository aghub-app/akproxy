// Standalone specimens. All selection, copy and update feedback is local.
const desktop = document.querySelector("#desktop").textContent;
const marks = {
  relay: '<rect x="1" y="1" width="22" height="22" rx="6" fill="#f5f5ff"/><path d="M6 7h5l3 5h4M6 17h5l3-5" stroke="#525afa" stroke-width="2.4"/><circle cx="6" cy="7" r="2.5" fill="#6e81ff"/><circle cx="6" cy="17" r="2.5" fill="#5761ef"/><circle cx="18" cy="12" r="2.5" fill="#3549db"/>',
  iris: '<path fill="#6667fa" d="M11 2C3 2 2 9 7 11L11 12ZM22 11C22 3 15 2 13 7L12 11ZM13 22C21 22 22 15 17 13L13 12ZM2 13C2 21 9 22 11 17L12 13Z"/>',
  nova: '<path d="M12 0Q13 11 24 12Q13 13 12 24Q11 13 0 12Q11 11 12 0Z" fill="#68a4ff"/><circle cx="19" cy="5" r="3" fill="#ac91fa"/>',
  arc: '<path fill="#e26d42" d="M2 19 9 4h6l7 15h-6l-4-9-4 9Z"/><circle cx="12" cy="18" r="2" fill="#e26d42"/>',
  stack: '<path fill="#0b987b" d="m2 8 10-6 10 6-10 6Z"/><path fill="#19b794" d="m2 12 10 6 10-6v5l-10 6-10-6Z"/>',
  orbit: '<circle cx="12" cy="12" r="7" stroke="#854bcc" stroke-width="4"/><path d="m3 21 18-18" stroke="#bb8afa" stroke-width="3"/>',
  shell: '<rect x="2" y="3" width="20" height="18" rx="5" fill="currentColor"/><path d="m7 9 3 3-3 3m6 0h4" stroke="var(--taste-ground)" stroke-width="2"/>',
};
const paths = {
  trash:"M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7",
  plus: "M12 4v16M4 12h16", close:"m6 6 12 12M6 18 18 6", arrow:"M3 12h17m-7-7 7 7-7 7",
  search:"M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0Zm-2 5 6 6",
  edit:"M12 5H4v15h15v-8M9 15l1-4 9-9 3 3-9 9Z",
  refresh:"M20 5v6h-6M20 11a8 8 0 1 0-1 6", play:"M5 3v18l15-9Z", check:"m4 12 5 5 11-11",
};
const disc = '<circle cx="12" cy="12" r="10.5" opacity=".36"/>';
const screen = '<rect x="2" y="3" width="20" height="18" rx="5" opacity=".24"/>';
const twoTone = {
  terminal: screen+'<path d="m7 8 4 4-4 4m6 0h4" fill="none" stroke="currentColor" stroke-width="2"/>',
  code: screen+'<path d="m10 8-4 4 4 4m4-8 4 4-4 4" fill="none" stroke="currentColor" stroke-width="2"/>',
  plug: '<path d="M4 9h16v3a6 6 0 0 1-6 6h-4a6 6 0 0 1-6-6Z" opacity=".36"/><path d="M9 3v4m6-4v4m-3 13v2" stroke="currentColor" stroke-width="2.5"/>',
  user: disc+'<circle cx="12" cy="9" r="3.6"/><path d="M5.6 19Q12 10 18.4 19A9.6 9.6 0 0 1 5.6 19Z"/>',
  cube: '<path d="m12 1 10 5.5-10 5.4L2 6.5Z" opacity=".35"/><path d="M2 8.5 11 13v10l-9-5Z" opacity=".62"/><path d="M22 8.5 13 13v10l9-5Z"/>',
  gear: '<path d="M9 2h6l1 3 3 2 3 1v7l-3 1-3 3-1 3H9l-1-3-3-3-3-1V8l3-1 3-2Z" opacity=".38"/><circle cx="12" cy="12" r="3.4"/>',
  stop: disc+'<rect x="8" y="8" width="8" height="8" rx="2"/>',
  copy: '<rect x="7" y="2" width="13" height="16" rx="3" opacity=".36"/><rect x="3" y="6" width="13" height="16" rx="3"/>',
  eye: '<path d="M1 12Q12-5 23 12 12 29 1 12Z" opacity=".4"/><circle cx="12" cy="12" r="3.5"/>',
};
function icon(name, size = 16) {
  const shape = twoTone[name] ? `<g fill="currentColor">${twoTone[name]}</g>`
    : marks[name] ?? `<path d="${paths[name]}" stroke="currentColor" stroke-width="1.8"/>`;
  return `<svg aria-hidden="true" viewBox="0 0 24 24" width="${size}" height="${size}" stroke-linejoin="round" stroke-linecap="round" fill="none">${shape}</svg>`;
}
for (const template of document.querySelectorAll("template[data-name]")) {
  const style = document.createElement("style");
  style.textContent = desktop + `
    :host { position:relative;display:block;background:var(--taste-ground);color:var(--taste-ink);font:14px/20px var(--taste-sans) }
    * { box-sizing:border-box }
    [hidden] { display:none!important }
    .pad { padding:24px }
    .row { display:flex;align-items:center;gap:8px }
    .spread { justify-content:space-between }
    button,input { margin:0;padding:0;background:transparent;border:0;font:inherit;color:inherit }
    button,summary { cursor:pointer }
    button:focus-visible,summary:focus-visible { outline:none;text-decoration:underline;text-underline-offset:4px }
    .field-control:focus-visible { border-color:var(--taste-soft) }
    i,.tile { display:inline-grid;place-items:center;flex:none }
    .tile { background:var(--taste-selected);color:var(--taste-soft) }
    .brand-wordmark { font:600 16px/20px "Bricolage Grotesque Variable",var(--taste-sans);letter-spacing:-.025em }
    .feedback { position:absolute;bottom:4px;left:24px;font-size:12px;color:var(--taste-soft) }
    @keyframes pop {from{opacity:0;transform:scale(.96)}}
    @media(prefers-reduced-motion:reduce){*,*:before,*:after{transition:none!important;animation:none!important}}
  `;
  template.content.prepend(style);
  for (const el of template.content.querySelectorAll("[data-icon]")) {
    el.innerHTML = icon(el.dataset.icon, el.dataset.size);
  }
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
function copied(btn) {
  const original = btn.innerHTML;
  if (btn.dataset.copied) return;
  btn.dataset.copied = "true";
  btn.innerHTML = icon("check",14) + "已复制";
  setTimeout(() => {btn.innerHTML = original; delete btn.dataset.copied}, 1400);
}

taste.setup("palette", root => {
  // Nearest neutral on the 1120 × 760 Connect screen. Saturated pixels form the final band.
  const shares = [[96.075,.302,1.176,1.203,.784,.404,.055],[77.385,18.613,.881,1.547,.782,.736,.055]];
  const surfaces = [["ffffff","fafafa","f5f5f5","ebebeb","676767","262626"],["0f0f0f","141414","1d1d1d","222222","8c8c8c","f5f5f5"]];
  root.querySelectorAll("section").forEach((section, i) => {
    const key = document.createElement("div");
    key.className = "key caption";
    const strip = document.createElement("div");
    strip.className = "band";
    const labels = ["画布","面板","选中","描边","次文","正文","额度","成功","错误"];
    [...surfaces[i],"2b7fff","00bc7d","fb2c36"].forEach((hex,j) => {
      const item = document.createElement("span");
      const dot = document.createElement("i");
      dot.style.background = "#"+hex;
      item.append(dot, labels[j]+" #"+hex);
      key.append(item);
      if (j >= shares[i].length) return;
      const part = dot.cloneNode();
      part.style.flex = shares[i][j];
      part.title = (j===6 ? "彩色像素合计" : labels[j])+" "+shares[i][j]+"%";
      strip.append(part);
    });
    section.append(strip,key);
  });
});
taste.setup("buttons", root => {
  for (const btn of root.querySelectorAll("button")) btn.onclick = () => feedback(root,btn.textContent+" · 已触发");
});
taste.setup("navigation", root => {
  const tabs = [...root.querySelectorAll("button")];
  const panels = root.querySelectorAll("[role=tabpanel]");
  for(const tab of tabs) {
    tab.onclick = () => tabs.forEach((btn,i)=>{
      btn.setAttribute("aria-selected",btn===tab);
      btn.tabIndex = btn===tab ? 0 : -1;
      panels[i].hidden = btn!==tab;
    });
    tab.onkeydown = e => {
      if (!["ArrowLeft","ArrowRight"].includes(e.key)) return;
      e.preventDefault();
      const other = tabs.find(t=>t!==tab);
      other.click();
      other.focus();
    };
  }
});
taste.setup("empty", root => {
  const veil = root.querySelector(".veil");
  const empty = root.querySelector(".empty-state");
  const [pick,manual] = empty.querySelectorAll("button");
  const search = root.querySelector(".search");
  const creds = root.querySelector(".credentials");
  const input = search.querySelector("input");
  const list = search.querySelector(".list");
  const host = creds.querySelector("input");
  let last, index = 0;
  const services = [["Acorn","arc"],["Northwind","nova"],["Iris","iris"],["Cirrus","stack"]];
  function highlight(i) {
    index = i;
    [...list.children].forEach((el,n)=>el.setAttribute("aria-selected",n===index));
    input.setAttribute("aria-activedescendant","choice-"+i);
  }
  function render() {
    list.replaceChildren();
    for (const [name,mark] of services) {
      const domain = name.toLowerCase()+".example.test";
      if (!domain.includes(input.value.trim().toLowerCase())) continue;
      const btn = document.createElement("button");
      const n = list.children.length;
      btn.id = "choice-"+n;
      btn.tabIndex = -1;
      btn.className = "option";
      btn.setAttribute("role","option");
      btn.innerHTML = `<span class="tile">${icon(mark,16)}</span><span class="field-label">${name}</span><span class="soft caption">${domain}</span><span class="caption soft count">3 个模型</span>`;
      btn.onpointermove = () => highlight(n);
      btn.onclick = () => select(name,"https://"+domain+"/v1");
      list.append(btn);
    }
    if(list.children.length) highlight(0);
    else {list.textContent="没有匹配的服务";input.removeAttribute("aria-activedescendant");}
  }
  function show(btn) {
    last = btn;
    veil.hidden = false;
    empty.inert = true;
    input.value = "";
    render();
    if(btn===manual) select();
    else back();
  }
  function back() {
    creds.hidden = true;
    search.hidden = false;
    input.focus();
  }
  function select(name="手动添加",url="") {
    search.hidden = true;
    creds.hidden = false;
    creds.querySelector(".section-title span").textContent = name;
    host.value = url;
    host.readOnly = !!url;
    host.placeholder = "https://api.example.test/v1";
    host.focus();
  }
  function close() {
    veil.hidden = true;
    empty.inert = false;
    last.focus();
  }
  pick.onclick = () => show(pick);
  manual.onclick = () => show(manual);
  input.oninput = render;
  input.onkeydown = e => {
    if (e.isComposing || !list.children.length) return;
    if (e.key==="Enter") list.children[index].click();
    if (["ArrowDown","ArrowUp"].includes(e.key)) {
      e.preventDefault();
      highlight((index+(e.key==="ArrowDown"?1:-1)+list.children.length)%list.children.length);
    }
  };
  root.addEventListener("keydown", e=>{ if (!veil.hidden && e.key==="Escape") close(); });
  veil.onclick = e=>{ if (e.target===veil) close(); };
  for (const btn of veil.querySelectorAll("[aria-label=关闭]")) btn.onclick = close;
  search.querySelector("footer button").onclick = () => select();
  creds.querySelector(".actions button").onclick = () => last===manual ? close() : back();
  creds.querySelector(".action-primary").onclick = close;
});
taste.setup("fields", root => {
  const [system,custom,debug] = root.querySelectorAll("button");
  const form = root.querySelector("form");
  const input = root.querySelector("input");
  const info = root.querySelector(".soft");
  const error = root.getElementById("error");
  let saved="";
  function showError(message="") {
    error.hidden = !message;
    error.textContent = message;
    input.setAttribute("aria-invalid",!!message);
  }
  function render(open,focus=false) {
    form.hidden = !open;
    system.setAttribute("aria-pressed",!open&&!saved);
    custom.setAttribute("aria-pressed",open||!!saved);
    custom.setAttribute("aria-expanded",open);
    input.value = saved;
    info.textContent = saved;
    showError();
    if(focus) (open ? input : custom).focus();
  }
  root.addEventListener("pointerdown",e=>{
    if (!form.hidden && !form.contains(e.target) && !custom.contains(e.target)) render(false);
  });
  system.onclick = () => {saved="";render(false)};
  custom.onclick = () => render(true,true);
  debug.onclick = () => toggle(debug,"aria-checked");
  form.querySelector("button").onclick = () => render(false,true);
  form.onkeydown = e=>{ if(e.key==="Escape") render(false,true) };
  input.oninput = () => showError();
  form.onsubmit = e=>{
    e.preventDefault();
    const url = input.value.trim();
    if(!url) return showError("请填写出站代理地址");
    try {
      const value = new URL(url);
      if (!/^https?:$|^socks5h?:$/.test(value.protocol)||!value.hostname||value.port==="0"||
          value.username||value.password||value.search||value.hash||value.pathname.length>1) throw Error();
    } catch {return showError("请填写有效的 HTTP、HTTPS、SOCKS5 或 SOCKS5H 代理地址")}
    saved = url;
    render(false,true);
    feedback(root,"已保存 · 演示");
  };
  render(true);
});
taste.setup("usage", root=>{
  const [btn,remove] = root.querySelectorAll("button");
  const menu = root.querySelector(".menu");
  function close() {menu.hidden=true;btn.setAttribute("aria-expanded",false)}
  btn.onclick = () => {
    if(!menu.hidden) return close();
    menu.hidden=false;
    btn.setAttribute("aria-expanded",true);
    remove.focus();
  };
  remove.onclick=()=>{close();feedback(root,"删除账号需要确认 · 演示");btn.focus()};
  root.addEventListener("keydown",e=>{if(e.key==="Escape"){close();btn.focus()}});
  root.addEventListener("focusout",e=>{if(!root.contains(e.relatedTarget)) close()});
});
taste.setup("motion", root => {
  root.host.classList.add("dark");
  const [pause,stage,next,refresh] = root.querySelectorAll("button");
  const media = matchMedia("(prefers-reduced-motion: reduce)");
  let timer, spin, done;
  function schedule() {
    clearTimeout(timer);
    if(!media.matches && pause.getAttribute("aria-pressed")!=="true") timer=setTimeout(render,3000);
  }
  function render() {
    const expanded = toggle(stage,"aria-expanded");
    stage.classList.toggle("in",expanded);
    stage.querySelector(".models").setAttribute("aria-hidden",!expanded);
    stage.querySelector(".sub").setAttribute("aria-hidden",expanded);
    next.textContent = expanded?"返回":"查看详情";
    schedule();
  }
  function preference() {
    pause.disabled=media.matches;
    if(media.matches) spin?.finish();
    schedule();
  }
  pause.onclick=()=>{toggle(pause,"aria-pressed","继续","暂停");schedule()};
  next.onclick=stage.onclick=render;
  refresh.onclick=async()=>{
    if(refresh.ariaBusy==="true") return;
    clearTimeout(done);
    refresh.ariaBusy="true";
    const slot=refresh.querySelector("i");
    slot.style.color="";
    slot.innerHTML=icon("refresh");
    if(!media.matches) {
      // One simulated request settles after 245°, then slows over the last 115°.
      const coast=115/360*560*1.64;
      const duration=245/360*560+coast;
      spin=slot.animate([{transform:"rotate(0deg)"},{transform:"rotate(245deg)",offset:1-coast/duration,easing:"cubic-bezier(.61,1,.88,1)"},{transform:"rotate(360deg)"}],duration);
      await spin.finished;
    }
    refresh.ariaBusy="false";
    slot.innerHTML=icon("check");
    slot.style.color="#5ee9b5";
    if(!media.matches) slot.animate([{opacity:0,transform:"scale(.86)"},{opacity:1,transform:"none"}],160);
    done=setTimeout(()=>{slot.style.color="";slot.innerHTML=icon("refresh")},1100);
  };
  media.addEventListener("change",preference);
  preference();
  return ()=>{clearTimeout(timer);clearTimeout(done);media.removeEventListener("change",preference)};
});
taste.setup("subscription",root=>{
  const panel=root.querySelector("section");
  const open=root.querySelector(".pad>button");
  const close=()=>{panel.hidden=true;open.hidden=false;open.focus()};
  panel.querySelector("button").onclick=close;
  root.addEventListener("keydown",e=>{if(e.key==="Escape")close()});
  open.onclick=()=>{panel.hidden=false;open.hidden=true;panel.querySelector(".picker-grid button").focus()};
  for(const [name,mark,count] of [["Arc","arc",2],["Shell","shell",0],["Iris","iris",1],["Strata","stack",0],["Orbit","orbit",0],["Nova","nova",0]]) {
    const btn=document.createElement("button");
    btn.innerHTML=`<span class="tile">${icon(mark,20)}</span><span class="field-label">${name}</span><span class="caption soft">${count?"已接入 "+count+" 个":""}</span><i class="soft">${icon("arrow",14)}</i>`;
    btn.onclick=()=>{
      btn.focus({preventScroll:true});
      feedback(root,name+" · 等待授权（演示）");
    };
    panel.querySelector(".picker-grid").append(btn);
  }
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
taste.setup("layout", root=>{
  root.host.classList.add("dark");
  const nav=root.querySelector("nav");
  const tabs=[...nav.querySelectorAll("button")];
  const panes=root.querySelectorAll(".pane");
  const indicator=root.querySelector(".indicator");
  function align() {
    const item=nav.querySelector("[aria-current]");
    const right=nav.clientWidth-item.offsetLeft-item.offsetWidth;
    indicator.style.clipPath=`inset(0 ${right}px 0 ${item.offsetLeft}px round var(--taste-radius))`;
  }
  const observer=new ResizeObserver(align);
  observer.observe(nav);
  align();
  for(const tab of tabs) tab.onclick=()=>{
    indicator.classList.add("ready");
    tabs.forEach((btn,i)=>{
      if(btn===tab) btn.setAttribute("aria-current","page");
      else btn.removeAttribute("aria-current");
      panes[i].hidden=btn!==tab;
    });
    align();
  };
  const [address,show,key]=root.querySelectorAll(".actions button");
  address.onclick=()=>copied(address);
  key.onclick=()=>copied(key);
  show.onclick=()=>{
    const visible=toggle(show,"aria-pressed");
    root.querySelectorAll(".code-value")[1].textContent=visible?"demo-local-001":"••••••••";
    show.innerHTML=icon("eye")+(visible?"隐藏":"显示");
  };
  const stop=root.querySelector("header>button");
  stop.onclick=()=>{
    const running=stop.classList.toggle("action-outline");
    stop.classList.toggle("action-primary",!running);
    stop.innerHTML=running?icon("stop",14)+"停止":icon("play",14)+"启动";
  };
  return ()=>observer.disconnect();
});
taste.setup("guide",root=>{
  for(const [name,mark] of [["Arc Studio","arc"],["Iris","iris"],["Shell","shell"],["Orbit","orbit"]]) {
    const btn=document.createElement("button");
    btn.className="cmd";
    btn.innerHTML=`<span class="tile">${icon(mark,18)}</span><span><span class="field-label row spread">${name}<span class="copy soft">${icon("copy",14)}复制</span></span><code class="code-value">relay ${mark}</code></span>`;
    btn.onclick=()=>copied(btn.querySelector(".copy"));
    root.querySelector(".card-surface").append(btn);
  }
});
taste.setup("update",root=>{
  const [notes,later,restart,again]=root.querySelectorAll("button");
  const card=root.querySelector("aside");
  const body=root.getElementById("notes");
  notes.onclick=()=>{body.hidden=!toggle(notes,"aria-expanded","收起说明","更新说明")};
  function dismiss(){
    if(!body.hidden) notes.click();
    card.hidden=true;
    again.hidden=false;
    again.focus();
  }
  later.onclick=dismiss;
  restart.onclick=()=>{dismiss();feedback(root,"已模拟重启")};
  again.onclick=()=>{again.hidden=true;card.hidden=false;notes.focus()};
});
