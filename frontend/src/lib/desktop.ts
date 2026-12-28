import * as app from "../../bindings/akproxy/app";
import type {
  AppPrefs, ClientKeyEntry, ProviderTemplate, ServiceSettings as WireServiceSettings,
  Status as WireStatus, SubscriptionUsageEntry,
} from "../../bindings/akproxy/internal/desktop/models";
import { currentLocale, type Locale } from "@/lib/i18n";
import { formatAppError, type AppErrorPayload } from "@/lib/errors";
import { groupSources } from "./navigation";

export type {
  Account, AccountUsage, APISource, APISourceModel, AppPrefs, ClientKeyEntry,
  ProviderTemplate, SubscriptionUsageEntry, UsageWindow,
} from "../../bindings/akproxy/internal/desktop/models";
export { UpdateState, type BuildInfo, type UpdatePrefsStatus } from "../../bindings/akproxy/models";
export type AppError = AppErrorPayload;

export type ServiceSettings = Omit<WireServiceSettings, "listenMode" | "clientApiKeys" | "clientKeyEntries"> & {
  listenMode: "local" | "all" | "custom";
  clientApiKeys: string[];
  clientKeyEntries: ClientKeyEntry[];
};

export type Status = Omit<WireStatus, "action"> & {
  action: "start" | "stop" | "restart";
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
    return groupSources(rows);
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
  saveUpdatePrefs: (input: AppPrefs) => app.SaveUpdatePrefs(input),
  cliStatus: () => app.CLIStatus(),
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
