import { ArrowsClockwiseIcon, ArrowSquareOutIcon, TrashIcon } from "@phosphor-icons/react";
import { Browser } from "@wailsio/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FC, type FormEvent, useState } from "react";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogPopup,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { toastManager } from "@/components/ui/toast";
import { Badge, defaultUsageOptions, UsageBars } from "@/features/accounts";
import { ProviderEmpty } from "@/features/provider-empty";
import { api, errorText, type APISource } from "@/lib/desktop";
import { maskAccountLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";

export type APISourcePageKind = "opencode-go" | "commandcode" | "custom";

type CatalogGuide = {
  title: string;
  addButton: string;
  consoleLabel: string;
  consoleURL: string;
  keyPlaceholder: string;
  steps: string[];
};

const catalogGuides: Record<"opencode-go" | "commandcode", CatalogGuide> = {
  "opencode-go": {
    title: "添加 OpenCode Go 账号",
    addButton: "添加 OpenCode Go 账号",
    consoleLabel: "打开 OpenCode Console",
    consoleURL: "https://opencode.ai/v2/docs/console/go/",
    keyPlaceholder: "OPENCODE_API_KEY",
    steps: [
      "打开 OpenCode Console 并登录账号，确认已开通 OpenCode Go 订阅。",
      "进入控制台「API Keys」页面，点击创建一把新的 API Key。",
      "复制生成的 Key，粘贴到下方输入框并提交校验。",
    ],
  },
  commandcode: {
    title: "添加 Command Code Goat 账号",
    addButton: "添加 Command Code Goat 账号",
    consoleLabel: "打开 Command Code Studio",
    consoleURL: "https://studio.commandcode.ai",
    keyPlaceholder: "CMD_API_KEY",
    steps: [
      "打开 Command Code Studio 并登录账号，确认已订阅 GOAT 或更高套餐。",
      "进入「Settings / API Keys」页面，创建一把新的 API Key。",
      "复制生成的 Key，粘贴到下方输入框并提交校验。",
    ],
  },
};

function protocolLabel(protocol: string): string {
  switch (protocol) {
    case "anthropic":
      return "Anthropic";
    case "multi":
      return "OpenAI + Anthropic";
    default:
      return "OpenAI";
  }
}

export const APISourcesPanel: FC<{ page: APISourcePageKind }> = ({ page }) => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [apiKey, setApiKey] = useState("");
  const [baseURL, setBaseURL] = useState("");
  const [formError, setFormError] = useState("");
  const [pendingDelete, setPendingDelete] = useState<APISource | null>(null);
  const [refreshingID, setRefreshingID] = useState<string | null>(null);

  const isCustom = page === "custom";
  const supportsUsage = page === "opencode-go" || page === "commandcode";
  const guide = !isCustom ? catalogGuides[page] : null;

  const prefs = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const usageEnabled = prefs.data?.prefs.usageEnabled ?? false;
  const livestream = prefs.data?.prefs.livestream === true;
  const usageOptions = prefs.data?.prefs ?? defaultUsageOptions;

  const sources = useQuery({
    queryKey: ["api-sources", page],
    queryFn: () => api.apiSources(page),
    staleTime: 60_000,
    refetchOnMount: false,
  });

  const hasSources = (sources.data?.length ?? 0) > 0;
  const usage = useQuery({
    queryKey: ["account-usage", page],
    queryFn: () => api.accountUsage(page),
    enabled: supportsUsage && hasSources && usageEnabled,
    staleTime: 60_000,
    refetchOnMount: false,
  });
  const usageByID = new Map((usage.data ?? []).map((item) => [item.id, item]));

  const refreshUsage = useMutation({
    mutationFn: () => api.accountUsage(page),
    onSuccess: (data) => {
      client.setQueryData(["account-usage", page], data);
    },
    onError: (error) => toastManager.add({ title: errorText(error, locale), type: "error" }),
  });

  const addSource = useMutation({
    mutationFn: async () => {
      if (isCustom) {
        return api.addCustomSource(apiKey, baseURL);
      }
      return api.addCatalogSource(page, apiKey);
    },
    onSuccess: async (created) => {
      setDialogOpen(false);
      setApiKey("");
      setBaseURL("");
      setFormError("");
      await client.refetchQueries({ queryKey: ["api-sources", page] });
      if (supportsUsage) {
        await client.refetchQueries({ queryKey: ["account-usage", page] });
      }
      await client.invalidateQueries({ queryKey: ["home"] });
      await client.invalidateQueries({ queryKey: ["status"] });
      toastManager.add({
        title: t("添加成功，已同步 {count} 个模型", { count: created.modelCount }),
        type: "success",
      });
    },
    onError: (error) => {
      const msg = errorText(error, locale);
      setFormError(msg);
      toastManager.add({ title: msg, type: "error" });
    },
  });

  const refreshModels = useMutation({
    mutationFn: (id: string) => api.refreshAPISource(id),
    onMutate: (id) => {
      setRefreshingID(id);
    },
    onSuccess: async (updated) => {
      await client.refetchQueries({ queryKey: ["api-sources", page] });
      toastManager.add({
        title: t("模型已更新（{count} 个）", { count: updated.modelCount }),
        type: "success",
      });
    },
    onError: (error) => {
      toastManager.add({ title: errorText(error, locale), type: "error" });
    },
    onSettled: () => {
      setRefreshingID(null);
    },
  });

  const removeSource = useMutation({
    mutationFn: (id: string) => api.deleteAPISource(id),
    onSuccess: async () => {
      setPendingDelete(null);
      await client.invalidateQueries({ queryKey: ["api-sources", page] });
      if (supportsUsage) {
        await client.invalidateQueries({ queryKey: ["account-usage", page] });
      }
      await client.invalidateQueries({ queryKey: ["home"] });
      await client.invalidateQueries({ queryKey: ["status"] });
    },
    onError: (error) => {
      toastManager.add({ title: errorText(error, locale), type: "error" });
    },
  });

  function openAddDialog() {
    setApiKey("");
    setBaseURL("");
    setFormError("");
    setDialogOpen(true);
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setFormError("");
    addSource.mutate();
  }

  const addLabel = isCustom ? t("添加自定义 API") : t(guide?.addButton ?? "添加账号");

  const actions = (
    <>
      <Button onClick={openAddDialog}>{addLabel}</Button>
      {supportsUsage && prefs.isError && hasSources ? (
        <Button variant="outline" onClick={() => void prefs.refetch()}>
          {t("重试读取用量设置")}
        </Button>
      ) : null}
      {supportsUsage && hasSources && usageEnabled ? (
        <Button
          variant="outline"
          loading={refreshUsage.isPending}
          onClick={() => refreshUsage.mutate()}
        >
          <ArrowsClockwiseIcon weight="duotone" />
          {t("刷新额度")}
        </Button>
      ) : null}
    </>
  );

  const addDialog = (
    <Dialog
      open={dialogOpen}
      onOpenChange={(open) => {
        if (!open && !addSource.isPending) {
          setDialogOpen(false);
          setFormError("");
        }
      }}
    >
      <DialogPopup>
        <form onSubmit={handleSubmit}>
          <DialogHeader>
            <DialogTitle>{isCustom ? t("添加自定义 API") : t(guide?.title ?? "添加账号")}</DialogTitle>
            <DialogDescription>
              {isCustom
                ? t("输入 API Key 与 Base URL，应用会自动并发探测 OpenAI 与 Anthropic 兼容接口并注册模型。")
                : t("按以下步骤获取 API Key，提交后会自动校验并同步 models.dev 最新模型。")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-4 px-6 pb-6">
            {guide ? (
              <div className="flex flex-col gap-2 rounded-lg border bg-muted/40 p-3 text-xs text-muted-foreground">
                <ol className="list-decimal space-y-1.5 pl-4">
                  {guide.steps.map((step) => (
                    <li key={step}>{t(step)}</li>
                  ))}
                </ol>
                <div className="pt-1">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      void Browser.OpenURL(guide.consoleURL).catch((error: unknown) =>
                        toastManager.add({ title: errorText(error, locale), type: "error" }),
                      );
                    }}
                  >
                    <ArrowSquareOutIcon weight="duotone" />
                    {t(guide.consoleLabel)}
                  </Button>
                </div>
              </div>
            ) : null}
            <Field>
              <FieldLabel>API Key</FieldLabel>
              <Input
                type="password"
                autoComplete="off"
                placeholder={guide ? guide.keyPlaceholder : "sk-..."}
                value={apiKey}
                disabled={addSource.isPending}
                onChange={(event) => setApiKey(event.target.value)}
              />
            </Field>
            {isCustom ? (
              <Field>
                <FieldLabel>Base URL</FieldLabel>
                <Input
                  type="text"
                  autoComplete="off"
                  placeholder="https://api.example.com/v1"
                  value={baseURL}
                  disabled={addSource.isPending}
                  onChange={(event) => setBaseURL(event.target.value)}
                />
              </Field>
            ) : null}
            {formError ? (
              <p role="alert" className="text-xs text-red-600 dark:text-red-400">
                {formError}
              </p>
            ) : null}
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={addSource.isPending}
              onClick={() => setDialogOpen(false)}
            >
              {t("取消")}
            </Button>
            <Button
              type="submit"
              loading={addSource.isPending}
              disabled={!apiKey.trim() || (isCustom && !baseURL.trim())}
            >
              {isCustom ? t("探测并添加") : t("校验并添加")}
            </Button>
          </DialogFooter>
        </form>
      </DialogPopup>
    </Dialog>
  );

  if (sources.isError && !sources.data) {
    return (
      <div role="alert" className="flex flex-col items-start gap-3">
        <p>{errorText(sources.error, locale)}</p>
        <Button variant="outline" onClick={() => void sources.refetch()}>
          {t("重试")}
        </Button>
      </div>
    );
  }
  if (!sources.data) {
    return <p className="text-muted-foreground text-sm">{t("正在读取账号…")}</p>;
  }
  if (sources.data.length === 0) {
    return (
      <>
        <ProviderEmpty page={page}>{actions}</ProviderEmpty>
        {addDialog}
      </>
    );
  }

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap gap-2">{actions}</div>
      <ul className="grid grid-cols-2 items-start gap-3">
        {sources.data.map((source) => {
          const plan = usageByID.get(source.id)?.plan;
          const isRefreshing = refreshingID === source.id;
          const titleText = maskAccountLabel(source.label || source.keyMask, livestream);
          return (
            <li className="min-w-0" key={source.id}>
              <Card className="h-full">
                <CardHeader className="p-4">
                  <CardTitle className="flex min-w-0 items-center gap-2 text-base leading-snug">
                    <span className="min-w-0 flex-1 truncate">{titleText}</span>
                    {plan ? <Badge>{t(plan)}</Badge> : null}
                  </CardTitle>
                  <CardAction className="flex items-center gap-1">
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={isCustom ? t("重新探测模型") : t("刷新模型")}
                      title={isCustom ? t("重新探测模型") : t("刷新模型")}
                      disabled={isRefreshing}
                      onClick={() => refreshModels.mutate(source.id)}
                    >
                      <ArrowsClockwiseIcon
                        weight="duotone"
                        className={isRefreshing ? "animate-spin" : undefined}
                      />
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t("删除")}
                      title={t("删除")}
                      onClick={() => setPendingDelete(source)}
                    >
                      <TrashIcon weight="duotone" />
                    </Button>
                  </CardAction>
                </CardHeader>
                <div className="flex flex-wrap items-center gap-1.5 px-4 pb-4 text-xs text-muted-foreground">
                  {isCustom ? <Badge>{protocolLabel(source.protocol)}</Badge> : null}
                  <Badge>{t("{count} 个模型", { count: source.modelCount })}</Badge>
                  {isCustom && source.keyMask ? (
                    <span className="truncate font-mono">{maskAccountLabel(source.keyMask, livestream)}</span>
                  ) : null}
                </div>
                {supportsUsage && usageEnabled ? (
                  <UsageBars
                    failed={usage.isError}
                    loading={usage.isLoading}
                    usage={usageByID.get(source.id)}
                    options={usageOptions}
                  />
                ) : null}
              </Card>
            </li>
          );
        })}
      </ul>
      {addDialog}
      <AlertDialog
        open={pendingDelete !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingDelete(null);
          }
        }}
      >
        <AlertDialogPopup>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("删除这个来源？")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("{account} 会从配置中移除。正在运行的服务也不再使用它。", {
                account: maskAccountLabel(
                  pendingDelete?.label || pendingDelete?.keyMask || "",
                  livestream,
                ),
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogClose render={<Button variant="outline" />}>{t("取消")}</AlertDialogClose>
            <Button
              variant="destructive"
              loading={removeSource.isPending}
              onClick={() => {
                if (pendingDelete) {
                  removeSource.mutate(pendingDelete.id);
                }
              }}
            >
              <TrashIcon weight="duotone" />
              {t("删除")}
            </Button>
          </AlertDialogFooter>
        </AlertDialogPopup>
      </AlertDialog>
    </section>
  );
};
