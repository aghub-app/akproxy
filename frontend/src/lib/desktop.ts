import { setRuntimeMode } from "./runtime";
import * as app from "../../bindings/akproxy/app";
import type {
  AppPrefs, ClientKeyEntry, ProviderTemplate, ServiceSettings as WireServiceSettings,
  Status as WireStatus, SubscriptionUsageEntry,
} from "../../bindings/akproxy/internal/desktop/models";
import { currentLocale, type Locale } from "@/lib/i18n";
import { formatAppError, type AppErrorPayload } from "@/lib/errors";
import { normalizeService } from "./service-settings";
import { groupSources } from "./navigation";

export type {
  Account, AccountUsage, APISource, APISourceModel, AppPrefs, ClientKeyEntry,
  LocalImportBatchResult, LocalImportCandidate, LocalImportItemResult, LocalImportOrigin, LocalImportScanResult,
  LocalSubscriptionCandidate, LocalSubscriptionImportResult, LocalSubscriptionScanResult,
  ProviderTemplate, SubscriptionUsageEntry, UsageWindow,
} from "../../bindings/akproxy/internal/desktop/models";
export { UpdateState, type BuildInfo, type UpdatePrefsStatus } from "../../bindings/akproxy/models";
export type AppError = AppErrorPayload;

export type ServiceSettings = Omit<WireServiceSettings, "listenMode" | "proxyMode" | "clientApiKeys" | "clientKeyEntries"> & {
  listenMode: "local" | "all" | "custom";
  proxyMode: "system" | "custom";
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
  scanLocalSubscriptions: () => app.ScanLocalSubscriptions(),
  importLocalSubscriptions: (ids: string[]) => app.ImportLocalSubscriptions(ids),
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
  scanLocalProviders: () => app.ScanLocalProviders(),
  importLocalProviders: (ids: string[]) => app.ImportLocalProviders(ids),
  addCatalogSource: (page: string, apiKey: string) => app.AddCatalogSource(page, apiKey),
  refreshAPISource: (id: string) => app.RefreshAPISource(id),
  deleteAPISource: (id: string) => app.DeleteAPISource(id),
  buildInfo: async () => {
    const info = await app.BuildInfo();
    setRuntimeMode(info.mode);
    return info;
  },
  beginRemoteLogin: app.BeginRemoteLogin,
  remoteLoginStatus: app.RemoteLoginStatus,
  submitRemoteCallback: app.SubmitRemoteCallback,
  cancelRemoteLogin: app.CancelRemoteLogin,
  checkUpdates: () => app.CheckUpdates(),
  applyUpdate: () => app.ApplyUpdate(),
  updatePrefStatus: () => app.UpdatePrefStatus(),
  saveUpdatePrefs: (input: AppPrefs) => app.SaveUpdatePrefs(input),
  cliStatus: () => app.CLIStatus(),
  setPresentation: (language: "zh-CN" | "en", dark: boolean) => app.SetPresentation(language, dark),
  downloadPendingUpdate: () => app.DownloadPendingUpdate(),
};
