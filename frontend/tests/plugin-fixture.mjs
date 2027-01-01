// In-memory Wails surrogate. Nothing here contacts the community or an upstream.
const packages = [
  [
    "opencode-cursor-auth",
    "Cursor",
    "Cursor Pro、Pro+、Ultra 与 Teams，支持工具调用。",
    "Use models included in Cursor Pro, Pro+, Ultra and Teams.",
    "1.1.0",
    "api2.cursor.sh",
    true,
  ],
  [
    "opencode-v0-auth",
    "Vercel v0",
    "通过 v0 官方 Platform API 接入 Mini、Pro、Max 和 Max Fast。",
    "Use Vercel v0 Mini, Pro, Max and Max Fast via the official platform API.",
    "0.1.4",
    "api.v0.dev",
  ],
  [
    "opencode-kiro-auth",
    "Kiro",
    "使用个人或组织账号登录 Kiro。",
    "Sign into Kiro with a personal or organization account.",
    "0.1.62",
    "app.kiro.dev",
  ],
  [
    "opencode-minimax-auth",
    "MiniMax Code",
    "使用 MiniMax 国内站或国际站的编程订阅。",
    "Connect a MiniMax coding subscription.",
    "0.2.27",
    "api.minimaxi.com",
  ],
  [
    "middleware-model-map",
    "模型重定向",
    "把请求转给另一个模型，回复时保留原来的模型名。",
    "Redirect requests to another model and retain the original name in replies.",
    "0.1.2",
    "",
  ],
  [
    "middleware-codex-image-history",
    "Codex 历史图片",
    "减少重复发送的历史图片，保留本轮上传的图片。",
    "Keep images from the current turn and trim history.",
    "0.1.0",
    "",
  ],
  [
    "middleware-system-prompt",
    "系统提示词",
    "为发送给模型的请求添加一段固定提示。",
    "Add a fixed prompt to requests.",
    "0.2.1",
    "",
  ],
  [
    "middleware-fix-tool-args",
    "工具参数修复",
    "修复工具调用中缺少引号、多写逗号等格式问题。",
    "Repair invalid tool arguments.",
    "0.1.7",
    "",
  ],
].map(([slug, name, description, descriptionEN, version, host, installed = false]) => ({
  package: "@magpie-community/" + slug,
  name,
  description,
  descriptionEN,
  version,
  kind: host ? "provider" : "middleware",
  installed,
  enabled: installed,
  loaded: installed,
  local: false,
  auto: false,
  error: "",
  options: "",
  example: slug === "middleware-model-map" ? '{"mapping":{"fast":"gpt-5"},"example_flag":true}' : "",
  services: host
    ? [
        {
          name,
          id: slug.slice(9, -5),
          active: installed,
          account: "",
          models: ["v0-pro", "v0-mini"],
          usage: true,
          methods: [{ type: "api", label: "API Key", prompts: "" }],
        },
      ]
    : [],
}));
const mode = new URLSearchParams(location.search).get("mode");
if (mode === "plugin-layout") {
  const p = packages[0];
  p.package = "@magpie-community/opencode-copilot-auth";
  p.name = "GitHub Copilot";
  p.description = "连接个人或企业账号。";
  p.descriptionEN = "Connect a personal or enterprise account.";
  p.example = JSON.stringify({ rules: ["example"] });
  const mapping = packages.find(pkg => pkg.package.endsWith("/middleware-model-map"));
  mapping.installed = mapping.enabled = mapping.loaded = true;
  mapping.options = JSON.stringify({
    mapping: Object.fromEntries(Array.from({length: 25}, (_, i) => ["fast-" + i, "model-" + i])),
  });
  packages.push({
    ...mapping, name: "Empty Reply", package: "@magpie-community/middleware-empty-reply",
    description: "检测并拦截空回复。", descriptionEN: "Detect and block empty replies.",
    options: "", example: "{}",
  });
  const s = p.services[0];
  s.id = "copilot";
  s.name = p.name;
  s.usage = false;
  s.models = Array.from({length: 95}, (_, i) => "demo-model-" + i);
  s.methods = [
    { type: "oauth", label: "Account", prompts: JSON.stringify([
      {key: "username", type: "input", message: "Account name"},
      {key: "secret", type: "password", message: "Password", required: true},
    ]) },
    { type: "api", label: "Token", keyless: true, dynamic: true, prompts: JSON.stringify([
      {key: "site", type: "select", message: "Deployment", options: [
        {value: "public", label: "GitHub.com"}, {value: "enterprise", label: "GitHub Enterprise"},
      ]},
      {key: "access", type: "password", message: "Access token"},
    ]) },
  ];
}
if (mode === "artwork") {
  packages[0].installed = packages[0].enabled = packages[0].loaded = false;
  const mock = (slug, name, icon) => ({
    ...packages[1],
    package: "@magpie-community/" + slug,
    name, icon, description: "", descriptionEN: "", services: [],
  });
  packages.push(
    mock("inferyard", "InferYard", "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='22' height='22'%3E%3Ccircle cx='11' cy='11' r='10' fill='navy'/%3E%3C/svg%3E"),
    mock("alias", "Alias", "kiro-color"),
    mock("broken", "Broken", "https://raw.githubusercontent.com/example/missing.svg"),
    mock("invalid", "Invalid", "file:///example.svg"),
  );
}
const get = (name) => packages.find((p) => p.package === name);
export async function PluginDirectory(refresh) {
  if (mode === "server") throw Error("Server called desktop-only plugin API");
  if (refresh) window.catalogRequests = (window.catalogRequests ?? 0) + 1;
  if (mode === "offline" && refresh) throw Error("Offline");
  if (mode === "plugins" && !window.catalogRequests)
    return structuredClone(packages.filter(p => p.installed));
  return ["plugins", "plugin-layout", "offline", "artwork"].includes(mode) ? structuredClone(packages) : [];
}
export async function ReviewPlugin(name) {
  await window.beforePluginReview?.();
  const p = get(name);
  return { package: name, version: p.version, kind: p.kind, integrity: "fixture-integrity" };
}
export async function InstallPlugin(grant) {
  if (grant.integrity !== "fixture-integrity") throw Error("Missing approval");
  if (mode === "plugin-layout" && get(grant.package).name === "Vercel v0")
    throw {code: "PLUGIN_ERROR", params: {reason: "plugin_failed"}};
  get(grant.package).installed = true;
  await EnablePlugin(grant.package, true);
}
export async function EnablePlugin(name, value) {
  const p = get(name);
  p.enabled = p.loaded = value;
  for (const item of p.services) item.active = value;
}
export async function SavePlugin(name, options, auto) {
  if (window.failPluginSave) {
    window.failPluginSave = false;
    throw {code: "PLUGIN_ERROR", params: {reason: "plugin_invalid"}};
  }
  Object.assign(get(name), { options, auto });
}
export async function RemovePlugin(name) {
  await EnablePlugin(name, false);
  get(name).installed = false;
}
export async function ForgetPluginAccount(name) {
  get(name).services[0].account = "";
}
export async function PluginLoginFields(name, id, method, inputs) {
  const service = get(name).services.find(s => s.id === id);
  const fields = JSON.parse(service.methods[method].prompts);
  return JSON.stringify(inputs.site === "enterprise" ? fields : fields.slice(0, 1));
}
export async function BeginPluginLogin(_token, name, id, method, key, inputs) {
  const p = get(name);
  if (mode === "plugin-layout") {
    window.pluginLogin = { method, key, inputs };
    p.services[0].account = "studio@example.test";
    return {};
  }
  if (!p.enabled || p.services[0].id !== id || method !== 0 || !key) throw Error("Unexpected sign-in");
  p.services[0].account = "••••••••" + key.slice(-4);
  return { URL: "", Method: "", Instructions: "" };
}
export async function CancelPluginLogin() {}
export async function CompletePluginLogin() {
  throw Error("Unexpected callback");
}
export async function DiscoverPluginModels(name) {
  return get(name).services[0].models;
}
export async function PluginAccountUsage(name, id) {
  return { id, windows: [{ kind: "monthly", used: 22, resetsAt: "" }], plan: "Pro" };
}
