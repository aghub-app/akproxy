// Only imported through the in-memory test build. No Wails bridge or external traffic.
const params = new URLSearchParams(location.search);
const mode = params.get("mode");
const server = mode === "server";
const empty = mode === "empty";
const dense = ["dense", "private", "all"].includes(mode);
const names = ["codex", "grok", "claude", "gemini", "kimi", "devin", "meta", "copilot"];
function count(name) {
  if (server) return name === "claude" ? 1 : 0;
  if (mode === "device") return name === "meta" ? 1 : 0;
  if (empty) return 0;
  if (mode === "all") return 1;
  if (name === "codex") return dense ? 12 : 1;
  return dense && ["claude", "gemini"].includes(name) ? 1 : 0;
}
const groups = Object.fromEntries(names.map(name => [name,
  Array.from({length: count(name)}, (_, i) => ({
    id: name + i, provider: name, needsReauthorization: server || mode === "device" || (dense && i === 1),
    label: (dense && !i ? "design-platform-international-preview-team" : "studio" + (i || "")) + "@example.test",
  })),
]));
const templates = ["DeepSeek", "OpenRouter", "Qwen", "Mistral", "Fireworks", "Ollama", "Moonshot"]
  .map(name => ({
    name, id: name.toLowerCase(), modelCount: 3,
    baseUrl: `https://${name.toLowerCase()}.example.test/v1`, keyPlaceholder: "demo-…",
  }));
const sources = Array.from({length: dense ? 30 : 0}, (_, i) => {
  const template = templates[i % templates.length];
  const manual = i % 3 === 2;
  return {
    id: "src" + i, page: "custom", templateId: manual ? undefined : template.id,
    label: i === 2 ? "international-research-team@gateway.example.test" : manual ? `gateway-${i}.example.test` : template.name,
    keyMask: "demo…" + (4100 + i), baseUrl: template.baseUrl, protocol: "openai",
    modelCount: 3, updatedAt: "2026-10-10T08:00:00Z",
  };
});
if (dense) {
  for (const page of ["opencode-go", "commandcode"]) {
    sources.push({...sources[0], id: page, page, templateId: undefined, label: "demo…5271"});
  }
}
const clientKeys = ["demo-local-000000000000000000000000000001", "demo-other-000000000000000000000000000002"];
const running = !empty && mode !== "stopped";
const status = {running, allInterfaces: server && !params.has("bound"), action: running ? "stop" : "start", address: "http://127.0.0.1:8317", error: "", restartRequired: false};
const prefs = {
  usageEnabled: true, usagePercentMode: "left", usageResetMode: "exact", usageShowExtra: true, usageShowResets: true,
  autoCheck: true, autoUpdate: true, updateChannel: mode === "updates" ? "rc" : "stable", checkIntervalHours: 24, theme: "system", language: "system",
  livestream: mode === "private", soundEnabled: false, sidebarPins: dense ? ["codex", "src0", "claude", "src2"] : [],
};

export const Status = async () => status;
export const Home = async () => ({status, clientKeys, hasCredentials: !empty, publicUrl: params.get("publicUrl") ?? undefined});
export const HomeModels = async () => ["demo-chat", "demo-reason"];
export const SubscriptionAccounts = () => Object.assign(Promise.resolve(groups), {cancel() {}});
export const SubscriptionAccountDetail = async (page, id) => ({
  id, page, provider: page === "grok" ? "xai" : page,
  label: (groups[page]?.find(a => a.id === id)?.label) || "demo…5271",
  authKind: page === "opencode-go" || page === "commandcode" ? "api-key" : "oauth",
  needsReauthorization: false,
  updatedAt: "2026-10-10T08:00:00Z",
  modelDetails: [
    { id: "demo-chat", name: "Demo Chat", contextLimit: 1048576, outputLimit: 65536, reasoning: false, inputModalities: ["text", "image"] },
    { id: "demo-reason", name: "Demo Reason", contextLimit: 200000, outputLimit: 128000, reasoning: true, inputModalities: ["text"] },
  ],
});
export const AccountUsage = async page => (groups[page] || sources.filter(s => s.page === page))
  .map(({id}, i) => ({
    id, plan: i ? "Business Plus" : "Pro", error: "", extra: null, resetCredits: null,
    windows: [{kind: "5h", used: 24, resetsAt: "", durationSeconds: 18000},
      {kind: "weekly", used: 52, resetsAt: "", durationSeconds: 604800}],
  }));
export const APISources = async () => {
  if (mode === "error" && !window.retry) throw Error("Offline");
  return sources;
};
export const APISourceDetail = async id => ({
  source: sources.find(s => s.id === id),
  models: ["demo-chat", "demo-reason", "demo-mini"],
  modelDetails: [
    { id: "demo-chat", name: "Demo Chat", contextLimit: 1048576, outputLimit: 65536, reasoning: false, inputModalities: ["text", "image"] },
    { id: "demo-reason", name: "Demo Reason", contextLimit: 200000, outputLimit: 128000, reasoning: true, inputModalities: ["text"] },
    { id: "demo-mini" },
  ],
});
export const ProviderTemplates = async () => templates;
export const UpdatePrefStatus = async () => ({
  prefs, platform: "macOS · arm64", lastCheckAt: "", lastCheckResult: "", latestVersion: "",
  state: "", readyVersion: "", releaseNotes: "", ...window.fixtureUpdate,
});
export const ApplyUpdate = async () => {
  if (mode !== "updates" || window.fixtureUpdate?.state !== "ready") blocked();
  window.fixtureRestart = window.fixtureUpdate.readyVersion;
};
export const SaveUpdatePrefs = async next => {
  if (mode !== "updates") blocked();
  window.fixtureChannel = next.updateChannel;
  window.fixtureUpdate = { state: "checking", prefs: next };
  dispatchEvent(new CustomEvent("updates:prefs"));
  return UpdatePrefStatus();
};
export const BuildInfo = async () => {
  if (mode === "runtime-error" && !window.retry) throw Error("Offline");
  return {version: "1.0.0", revision: "", mode: server ? "server" : "desktop"};
};
export const CLIStatus = async () => ({enabled: true, error: ""});
export const SetPresentation = async () => {};
export const ServiceSettings = async () => ({
  listenMode: "local", port: 8317, customHost: "", clientApiKeys: clientKeys,
  proxyMode: "system", proxyUrl: "", routingStrategy: "round-robin", debug: false,
});
export const Events = {On(name, fn) {
  const cb = e => fn({data: e.detail});
  addEventListener(name, cb);
  return () => removeEventListener(name, cb);
}};
export const Clipboard = {SetText: async value => { window.fixtureCopy = value; }};

function blocked() { throw Error("Unexpected side effect in visual test"); }
export function Login(site) {
  if (mode !== "device" || !["meta", "copilot"].includes(site)) blocked();
  dispatchEvent(new CustomEvent("login:" + site + "-code", {
    detail: { code: "demo-1234", url: "https://example.test/device" },
  }));
  return new Promise(() => {}); // Keep the device prompt open until the test navigates away.
}
export function ReauthorizeAccount(id) {
  if (id !== "meta0") blocked();
  return Login("meta");
}
export const Browser = {OpenURL: blocked};
export {
  blocked as AddCatalogSource, blocked as AddCustomSource, blocked as AddTemplateSource,
  blocked as CancelLogin, blocked as CheckUpdates,
  blocked as DeleteAPISource, blocked as DeleteAccount, blocked as DownloadPendingUpdate,
  blocked as RefreshAPISource,
  blocked as Restart, blocked as SaveService,
  blocked as Start, blocked as Stop,
};

// The server fixture exposes only prompts and progress through the four RPCs.
let serial = 0;
export async function BeginRemoteLogin(site, reauthorize) {
  if (!server || window.login) blocked();
  const id = String(++serial);
  const device = ["meta", "copilot", "kimi", "kimi-ai", "grok", "codex"].includes(site);
  window.login = { id, site, reauthorize, phase: device ? "device" : "callback" };
  return id;
}
export async function RemoteLoginStatus(id) {
  if (window.login?.id !== id) return {phase: "expired"};
  const {phase, site} = window.login;
  if (phase === "device") return {phase, code: site + "-1234", url: "https://example.test/device"};
  if (phase === "callback") return {phase, url: "https://example.test/auth/" + id, redirect: "http://localhost:9999/cb"};
  window.login = null;
  return {phase};
}
export async function CancelRemoteLogin(id) {
  if (window.login?.id === id) window.login = null;
}
export async function SubmitRemoteCallback(id, address) {
  if (id !== window.login?.id) return "LOGIN_EXPIRED";
  if (address !== "http://localhost:9999/cb?code=fixture") return "INVALID_CALLBACK";
  window.login.phase = "complete";
  return "";
}
export * from "./plugin-fixture.mjs";
