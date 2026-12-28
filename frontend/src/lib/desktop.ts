import * as app from "../../bindings/akproxy/app";
import type {
  AppPrefs as WireAppPrefs,
  ServiceSettings as WireServiceSettings,
} from "../../bindings/akproxy/internal/desktop/models";
import type { BuildInfo as WireBuildInfo, UpdatePrefsStatus as WireUpdatePrefsStatus } from "../../bindings/akproxy/models";
import { currentLocale, type Locale } from "@/lib/i18n";
import { formatAppError, type AppErrorPayload } from "@/lib/errors";

export type AppError = AppErrorPayload;

export type AppPrefs = WireAppPrefs;

export type UpdatePrefsStatus = WireUpdatePrefsStatus;
export type BuildInfo = WireBuildInfo;

export type ClientKeyEntry = {
  key: string;
  label: string;
  createdAt: string;
};

export type ServiceSettings = {
  listenMode: "local" | "all" | "custom";
  customHost: string;
  port: number;
  clientApiKeys: string[];
  clientKeyEntries: ClientKeyEntry[];
  proxyUrl: string;
  routingStrategy: string;
  debug: boolean;
};

export type Account = {
  id: string;
  provider: string;
  label: string;
  needsReauthorization: boolean;
};

export type APISource = {
  id: string;
  page: string;
  templateId?: string;
  label: string;
  keyMask: string;
  baseUrl: string;
  protocol: string;
  modelCount: number;
  updatedAt: string;
};

export type ProviderTemplate = {
  id: string;
  name: string;
  baseUrl: string;
  doc?: string;
  keyPlaceholder: string;
  modelCount: number;
};

export type UsageWindow = {
  kind: string;
  used: number;
  resetsAt: string;
  durationSeconds: number;
};

export type AccountUsage = {
  id: string;
  plan: string;
  windows: UsageWindow[] | null;
  extra?: { amount: number; currency: string; kind: string } | null;
  resetCredits?: number | null;
  error: string;
};

export type SubscriptionUsageEntry = {
  service: string;
  name: string;
  label: string;
  usage: AccountUsage;
};

export type Status = {
  running: boolean;
  action: "start" | "stop" | "restart";
  address: string;
  allInterfaces: boolean;
  restartRequired: boolean;
  savedAddress: string;
  error: string;
  errorDetail?: AppError | null;
  loginActive: boolean;
};

export function rawErrorText(error: unknown): string {
  if (error instanceof Error && error.message) {
    return error.message;
  }
  if (typeof error === "string" && error) {
    return error;
  }
  return "操作失败";
}

export function errorText(error: unknown, locale: Locale = currentLocale()): string {
  return formatAppError(error, locale).title;
}

export const api = {
  home: () => app.Home(),
  homeModels: async () => (await app.HomeModels()) ?? [],
  status: async (): Promise<Status> => {
    const status = await app.Status();
    if (status.action !== "start" && status.action !== "stop" && status.action !== "restart") {
      throw new Error("服务返回了未知的控制动作");
    }
    return { ...status, action: status.action };
  },
  service: async () => normalizeService(await app.ServiceSettings()),
  saveService: (input: ServiceSettings) => app.SaveService(input),
  start: () => app.Start(),
  stop: () => app.Stop(),
  restart: () => app.Restart(),
  switchToAvailablePort: () => app.SwitchToAvailablePort(),
  login: (provider: string) => app.Login(provider),
  reauthorizeAccount: (id: string) => app.ReauthorizeAccount(id),
  cancelLogin: () => app.CancelLogin(),
  subscriptionAccounts: async () => {
    const groups = await app.SubscriptionAccounts();
    if (!groups) throw new Error("读取账号失败");
    return groups;
  },
  subscriptionAccountDetail: (page: string, id: string) => app.SubscriptionAccountDetail(page, id),
  accountUsage: async (page: string) => (await app.AccountUsage(page)) ?? [],
  allSubscriptionUsage: async (): Promise<SubscriptionUsageEntry[]> =>
    (await app.AllSubscriptionUsage()) ?? [],
  showMainWindow: () => app.ShowMainWindow(),
  quitApp: () => app.QuitApp(),
  resizeTrayWindow: (height: number) => app.ResizeTrayWindow(height),
  deleteAccount: (id: string) => app.DeleteAccount(id),
  apiSources: async () => {
    const rows = await app.APISources("all");
    if (!rows) throw new Error("读取 API 上游列表失败");
    return {
      "opencode-go": rows.filter((row) => row.page === "opencode-go"),
      commandcode: rows.filter((row) => row.page === "commandcode"),
      custom: rows.filter((row) => row.page === "custom"),
    };
  },
  apiSourceDetail: (id: string) => app.APISourceDetail(id),
  providerTemplates: async (forceRefresh = false): Promise<ProviderTemplate[]> =>
    (await app.ProviderTemplates(forceRefresh)) ?? [],
  addTemplateSource: (templateId: string, apiKey: string) =>
    app.AddTemplateSource(templateId, apiKey),
  addCustomSource: (apiKey: string, baseUrl: string) => app.AddCustomSource(apiKey, baseUrl),
  addCatalogSource: (page: string, apiKey: string) => app.AddCatalogSource(page, apiKey),
  refreshAPISource: (id: string) => app.RefreshAPISource(id),
  deleteAPISource: (id: string) => app.DeleteAPISource(id),
  buildInfo: () => app.BuildInfo(),
  checkUpdates: () => app.CheckUpdates(),
  applyUpdate: () => app.ApplyUpdate(),
  updatePrefStatus: () => app.UpdatePrefStatus(),
  saveSidebarPins: (ids: string[]) => app.SaveSidebarPins(ids),
  saveUpdatePrefs: (input: AppPrefs) => app.SaveUpdatePrefs(input),
  cliStatus: () => app.CLIStatus(),
  setCLIEnabled: (enabled: boolean) => app.SetCLIEnabled(enabled),
  setPresentation: (language: "zh-CN" | "en", dark: boolean) => app.SetPresentation(language, dark),
  downloadPendingUpdate: () => app.DownloadPendingUpdate(),
};

function normalizeService(input: WireServiceSettings): ServiceSettings {
  const keys = input.clientApiKeys ?? [];
  const entries = (input.clientKeyEntries && input.clientKeyEntries.length > 0)
    ? input.clientKeyEntries.map((item) => ({
        key: item.key ?? "",
        label: item.label ?? "",
        createdAt: item.createdAt ?? "",
      }))
    : keys.map((key) => ({ key, label: "", createdAt: "" }));
  return {
    ...input,
    listenMode: input.listenMode === "all" || input.listenMode === "custom" ? input.listenMode : "local",
    customHost: input.customHost ?? "",
    clientApiKeys: keys,
    clientKeyEntries: entries,
    proxyUrl: input.proxyUrl ?? "",
    routingStrategy: input.routingStrategy || "round-robin",
  };
}
