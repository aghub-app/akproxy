import {
  ArrowLeftIcon,
  ArrowsClockwiseIcon,
  ArrowSquareOutIcon,
  CaretRightIcon,
  CubeIcon,
  MagnifyingGlassIcon,
  TrashIcon,
} from "@phosphor-icons/react";
import { Browser } from "@wailsio/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FC, type FormEvent, useMemo, useState } from "react";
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
import { ScrollArea } from "@/components/ui/scroll-area";
import { toastManager } from "@/components/ui/toast";
import { Badge, defaultUsageOptions, UsageBars } from "@/features/accounts";
import { ProviderEmpty } from "@/features/provider-empty";
import { api, errorText, type APISource, type ProviderTemplate } from "@/lib/desktop";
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
    consoleURL: "https://opencode.ai/console",
    keyPlaceholder: "oc_sk_...",
    steps: [
      "打开 OpenCode Console 选择工作区，确认已开通 OpenCode Go 订阅，从账号菜单进入「API keys」（所有者或管理员也可在侧边栏打开「API › API keys」）。",
      "点击「Create API key」并填写名称（如出现「For」选项请保持选择「Me」），按需调整有效期或权限后点击「Create」。",
      "完整密钥仅在创建后显示一次，立即复制生成的 Key，粘贴到下方输入框并提交校验。",
    ],
  },
  commandcode: {
    title: "添加 Command Code Goat 账号",
    addButton: "添加 Command Code Goat 账号",
    consoleLabel: "打开 Command Code API keys",
    consoleURL: "https://commandcode.ai/settings/keys",
    keyPlaceholder: "CMD_API_KEY",
    steps: [
      "打开 Command Code「API keys」页面并登录账号，确认已订阅 GOAT 或更高套餐。",
      "在「User API Keys」卡片右上角点击「Generate API key」生成一把新的 API Key。",
      "复制生成的 Key，粘贴到下方输入框并提交校验。",
    ],
  },
};

function displayHost(rawURL: string): string {
  try {
    return new URL(rawURL).host;
  } catch {
    return rawURL;
  }
}

function templateLogoURL(templateId: string): string {
  return `https://models.dev/logos/${encodeURIComponent(templateId)}.svg`;
}

const TemplateLogo: FC<{ templateId: string; name: string; size?: "sm" | "md" }> = ({
  templateId,
  name,
  size = "md",
}) => {
  const [failed, setFailed] = useState(false);
  const boxClass = size === "sm" ? "size-5 rounded" : "size-8 rounded-lg border bg-background/80";
  const imgClass = size === "sm" ? "size-4" : "size-4.5";

  if (failed) {
    return (
      <span
        className={`flex shrink-0 items-center justify-center text-muted-foreground ${boxClass}`}
        aria-hidden="true"
      >
        <CubeIcon className={imgClass} weight="duotone" />
      </span>
    );
  }

  return (
    <span
      className={`flex shrink-0 items-center justify-center ${boxClass}`}
      aria-hidden="true"
    >
      <img
        src={templateLogoURL(templateId)}
        alt={name}
        loading="lazy"
        decoding="async"
        className={`${imgClass} object-contain dark:invert`}
        onError={() => setFailed(true)}
      />
    </span>
  );
};

export const APISourcesPanel: FC<{ page: APISourcePageKind }> = ({ page }) => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [templateDialogOpen, setTemplateDialogOpen] = useState(false);
  const [templateQuery, setTemplateQuery] = useState("");
  const [selectedTemplate, setSelectedTemplate] = useState<ProviderTemplate | null>(null);
  const [templateAPIKey, setTemplateAPIKey] = useState("");
  const [templateError, setTemplateError] = useState("");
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

  const templates = useQuery({
    queryKey: ["provider-templates"],
    queryFn: () => api.providerTemplates(false),
    enabled: isCustom && templateDialogOpen,
    staleTime: 5 * 60_000,
  });

  const filteredTemplates = useMemo(() => {
    const items = templates.data ?? [];
    const q = templateQuery.trim().toLowerCase();
    if (!q) {
      return items;
    }
    return items.filter(
      (item) =>
        item.name.toLowerCase().includes(q) ||
        item.id.toLowerCase().includes(q) ||
        item.baseUrl.toLowerCase().includes(q),
    );
  }, [templates.data, templateQuery]);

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

  const addTemplateSource = useMutation({
    mutationFn: async () => {
      if (!selectedTemplate) {
        throw new Error("未选择提供商模板");
      }
      return api.addTemplateSource(selectedTemplate.id, templateAPIKey);
    },
    onSuccess: async (created) => {
      setTemplateDialogOpen(false);
      setSelectedTemplate(null);
      setTemplateQuery("");
      setTemplateAPIKey("");
      setTemplateError("");
      await client.refetchQueries({ queryKey: ["api-sources", page] });
      await client.invalidateQueries({ queryKey: ["home"] });
      await client.invalidateQueries({ queryKey: ["status"] });
      toastManager.add({
        title: t("添加成功，已同步 {count} 个模型", { count: created.modelCount }),
        type: "success",
      });
    },
    onError: (error) => {
      const msg = errorText(error, locale);
      setTemplateError(msg);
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

  function openTemplateDialog() {
    setTemplateQuery("");
    setSelectedTemplate(null);
    setTemplateAPIKey("");
    setTemplateError("");
    setTemplateDialogOpen(true);
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setFormError("");
    addSource.mutate();
  }

  function handleTemplateSubmit(event: FormEvent) {
    event.preventDefault();
    setTemplateError("");
    addTemplateSource.mutate();
  }

  const addLabel = isCustom ? t("手动添加") : t(guide?.addButton ?? "添加账号");

  const emptyActions = isCustom ? (
    <div className="flex flex-col items-center gap-2">
      <Button className="min-w-36" onClick={openTemplateDialog}>
        {t("从模板添加")}
      </Button>
      <Button className="min-w-36" variant="outline" onClick={openAddDialog}>
        {t("手动添加")}
      </Button>
    </div>
  ) : (
    <Button onClick={openAddDialog}>{addLabel}</Button>
  );

  const actions = (
    <>
      {isCustom ? (
        <>
          <Button onClick={openTemplateDialog}>{t("从模板添加")}</Button>
          <Button variant="outline" onClick={openAddDialog}>
            {t("手动添加")}
          </Button>
        </>
      ) : (
        <Button onClick={openAddDialog}>{addLabel}</Button>
      )}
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

  const templateDialog = isCustom ? (
    <Dialog
      open={templateDialogOpen}
      onOpenChange={(open) => {
        if (!open && !addTemplateSource.isPending) {
          setTemplateDialogOpen(false);
          setTemplateError("");
        }
      }}
    >
      <DialogPopup className="max-w-lg">
        {selectedTemplate === null ? (
          <>
            <DialogHeader>
              <DialogTitle>{t("从模板添加")}</DialogTitle>
              <DialogDescription>
                {templates.data
                  ? t("先搜索供应商（{count} 家）", { count: filteredTemplates.length })
                  : t("先搜索供应商")}
              </DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-3 px-6 pb-5">
              <div className="relative">
                <MagnifyingGlassIcon
                  className="pointer-events-none absolute start-3 top-1/2 z-10 size-4 -translate-y-1/2 text-muted-foreground"
                  weight="duotone"
                />
                <Input
                  autoFocus
                  type="text"
                  autoComplete="off"
                  className="ps-7"
                  placeholder={t("搜索提供商名称、ID 或域名…")}
                  value={templateQuery}
                  onChange={(event) => setTemplateQuery(event.target.value)}
                />
              </div>
              <div className="h-72 overflow-hidden rounded-lg border bg-muted/20">
                {templates.isLoading && !templates.data ? (
                  <div className="flex h-full items-center justify-center text-xs text-muted-foreground">
                    {t("正在加载提供商模板…")}
                  </div>
                ) : templates.isError && !templates.data ? (
                  <div className="flex h-full flex-col items-center justify-center gap-2 px-4 text-center text-xs text-muted-foreground">
                    <p>{errorText(templates.error, locale)}</p>
                    <Button size="sm" variant="outline" onClick={() => void templates.refetch()}>
                      {t("重试")}
                    </Button>
                  </div>
                ) : filteredTemplates.length === 0 ? (
                  <div className="flex h-full items-center justify-center text-xs text-muted-foreground">
                    {t("未找到匹配的提供商模板")}
                  </div>
                ) : (
                  <ScrollArea className="h-full" overscrollContain scrollFade>
                    <div className="flex flex-col gap-0.5 p-1.5">
                      {filteredTemplates.map((item) => (
                        <button
                          key={item.id}
                          type="button"
                          className="flex w-full items-center justify-between gap-3 rounded-md px-3 py-2 text-left transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                          onClick={() => {
                            setSelectedTemplate(item);
                            setTemplateAPIKey("");
                            setTemplateError("");
                          }}
                        >
                          <div className="flex min-w-0 flex-1 items-center gap-3">
                            <TemplateLogo templateId={item.id} name={item.name} />
                            <div className="min-w-0 flex-1">
                              <div className="truncate text-sm font-medium text-foreground">
                                {item.name}
                              </div>
                              <div className="truncate font-mono text-xs text-muted-foreground">
                                {displayHost(item.baseUrl)}
                              </div>
                            </div>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5">
                            <Badge>{t("{count} 个模型", { count: item.modelCount })}</Badge>
                            <CaretRightIcon
                              className="size-3.5 text-muted-foreground"
                              weight="bold"
                            />
                          </div>
                        </button>
                      ))}
                    </div>
                  </ScrollArea>
                )}
              </div>
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setTemplateDialogOpen(false)}
              >
                {t("取消")}
              </Button>
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={handleTemplateSubmit}>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2.5">
                <TemplateLogo
                  key={selectedTemplate.id}
                  templateId={selectedTemplate.id}
                  name={selectedTemplate.name}
                  size="sm"
                />
                <span className="truncate">{selectedTemplate.name}</span>
              </DialogTitle>
              <DialogDescription>
                {t("填入 API Key 即可接入，密钥仅保存在本机。")}
              </DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-4 px-6 pb-6">
              <div className="flex flex-col gap-2 rounded-lg border bg-muted/40 p-3 text-xs text-muted-foreground">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-medium text-foreground">Base URL</span>
                  <Badge>{t("{count} 个模型", { count: selectedTemplate.modelCount })}</Badge>
                </div>
                <div className="break-all font-mono text-foreground/90">
                  {selectedTemplate.baseUrl}
                </div>
                {selectedTemplate.doc ? (
                  <div className="pt-1">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        void Browser.OpenURL(selectedTemplate.doc!).catch((error: unknown) =>
                          toastManager.add({ title: errorText(error, locale), type: "error" }),
                        );
                      }}
                    >
                      <ArrowSquareOutIcon weight="duotone" />
                      {t("官方文档")}
                    </Button>
                  </div>
                ) : null}
              </div>
              <Field>
                <FieldLabel>API Key</FieldLabel>
                <Input
                  autoFocus
                  type="password"
                  autoComplete="off"
                  placeholder={selectedTemplate.keyPlaceholder || "sk-..."}
                  value={templateAPIKey}
                  disabled={addTemplateSource.isPending}
                  onChange={(event) => setTemplateAPIKey(event.target.value)}
                />
              </Field>
              {templateError ? (
                <p role="alert" className="text-xs text-red-600 dark:text-red-400">
                  {templateError}
                </p>
              ) : null}
            </div>
            <DialogFooter className="sm:justify-between">
              <Button
                type="button"
                variant="outline"
                disabled={addTemplateSource.isPending}
                onClick={() => {
                  setSelectedTemplate(null);
                  setTemplateError("");
                }}
              >
                <ArrowLeftIcon weight="bold" />
                {t("返回")}
              </Button>
              <div className="flex flex-col-reverse gap-2 sm:flex-row">
                <Button
                  type="button"
                  variant="outline"
                  disabled={addTemplateSource.isPending}
                  onClick={() => setTemplateDialogOpen(false)}
                >
                  {t("取消")}
                </Button>
                <Button
                  type="submit"
                  loading={addTemplateSource.isPending}
                  disabled={!templateAPIKey.trim()}
                >
                  {t("校验并添加")}
                </Button>
              </div>
            </DialogFooter>
          </form>
        )}
      </DialogPopup>
    </Dialog>
  ) : null;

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
                ? t("akproxy 会自动探测模型及其能力")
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
        <ProviderEmpty page={page}>{emptyActions}</ProviderEmpty>
        {templateDialog}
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
          const isManualCustom = isCustom && !source.templateId;
          const titleText = maskAccountLabel(source.label || source.keyMask, livestream);
          return (
            <li className="min-w-0" key={source.id}>
              <Card className="h-full">
                <CardHeader className="p-4">
                  <CardTitle className="flex min-w-0 items-center gap-2 text-base leading-snug">
                    {source.templateId ? (
                      <TemplateLogo
                        key={source.templateId}
                        templateId={source.templateId}
                        name={source.label}
                        size="sm"
                      />
                    ) : null}
                    <span className="min-w-0 flex-1 truncate">{titleText}</span>
                    {plan ? <Badge>{t(plan)}</Badge> : null}
                  </CardTitle>
                  <CardAction className="flex items-center gap-1">
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={isManualCustom ? t("重新探测模型") : t("刷新模型")}
                      title={isManualCustom ? t("重新探测模型") : t("刷新模型")}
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
      {templateDialog}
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
