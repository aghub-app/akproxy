import {
  Cube,
  ExternalLink,
  MoreHorizontal,
  RotateCw,
  Search,
  SquarePen,
  Trash,
} from "kubai-icons-react/duotone";
import { ArrowLeft, Check, Plus } from "kubai-icons-react/line";
import { Browser } from "@wailsio/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FC, type FormEvent, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogPopup,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardAction, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogCreateHandle,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { ScrollArea } from "@/components/ui/scroll-area";
import { toastManager } from "@/components/ui/toast";
import { Badge, defaultUsageOptions, UsageBars } from "@/features/accounts";
import { useNavigate } from "react-router";
import { useDirectory } from "@/app/directory";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "@/components/ui/menu";
import { PageHeader, ReadStatus } from "@/components/page";
import { SubscriptionAddPage, SubscriptionHeader } from "@/features/subscriptions";
import { SourceIcon } from "@/features/source-icon";
import { SourceDetails } from "@/features/source-details";
import { matchesSource } from "@/lib/navigation";
import type { KeySubscription } from "@/lib/providers";
import { api, errorText, type APISource, type ProviderTemplate } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";

type APISourcePageKind = KeySubscription | "custom";

export type CatalogGuide = {
  title: string;
  consoleLabel: string;
  consoleURL: string;
  keyPlaceholder: string;
  steps: string[];
};

export const catalogGuides: Record<"opencode-go" | "commandcode", CatalogGuide> = {
  "opencode-go": {
    title: "添加 OpenCode Go 账号",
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

const vendorTemplateIds = new Set([
  "deepseek", "minimax", "minimax-cn", "alibaba", "alibaba-cn", "qwen",
  "zhipuai", "zhipuai-coding-plan", "moonshotai", "moonshotai-cn", "moonshot",
  "volcengine", "mistral", "cohere", "perplexity", "groq", "cerebras",
  "ollama", "ollama-cloud", "stepfun", "baichuan", "yi", "xai",
]);

const relayTemplateIds = new Set([
  "openrouter", "siliconflow", "siliconflow-cn", "fireworks", "fireworks-ai",
  "togetherai", "together", "nvidia", "poe", "novita-ai", "deepinfra",
  "replicate", "baseten", "chutes", "vercel", "cloudflare-workers-ai",
  "huggingface", "helicone", "requesty", "302ai", "aihubmix", "zenmux", "abacus",
]);

function groupTemplates(items: ProviderTemplate[]): { label: string; items: ProviderTemplate[] }[] {
  const vendors: ProviderTemplate[] = [];
  const relays: ProviderTemplate[] = [];
  const others: ProviderTemplate[] = [];
  for (const item of items) {
    if (vendorTemplateIds.has(item.id)) vendors.push(item);
    else if (relayTemplateIds.has(item.id)) relays.push(item);
    else others.push(item);
  }
  return [
    { label: "官方厂商", items: vendors },
    { label: "聚合与中转", items: relays },
    { label: "其他提供商", items: others },
  ].filter((group) => group.items.length > 0);
}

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

const TemplateLogo: FC<{ templateId: string; name: string; size?: "title" | "md" }> = ({
  templateId,
  name,
  size = "md",
}) => {
  const [failed, setFailed] = useState(false);
  const boxClass = size === "title" ? "size-6" : "size-6";
  const imgClass = size === "title" ? "size-6" : "size-5";

  if (failed) {
    return (
      <span
        className={`flex shrink-0 items-center justify-center text-muted-foreground ${boxClass}`}
        aria-hidden="true"
      >
        <SourceIcon templateId={templateId} size={size === "title" ? 24 : 18} />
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
  const navigate = useNavigate();
  const { sources, prefs } = useDirectory();
  const rows = sources.data?.[page];
  const [search, setSearch] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [templateDialogOpen, setTemplateDialogOpen] = useState(false);
  const [templateQuery, setTemplateQuery] = useState("");
  const [selectedTemplateId, setSelectedTemplateId] = useState<string | null>(null);
  const [templateAPIKey, setTemplateAPIKey] = useState("");
  const [templateError, setTemplateError] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [baseURL, setBaseURL] = useState("");
  const [formError, setFormError] = useState("");
  const [pendingDelete, setPendingDelete] = useState<APISource | null>(null);
  const [details] = useState(() => DialogCreateHandle<string>());
  const addedId = useRef<string | null>(null);

  const isCustom = page === "custom";
  const supportsUsage = page === "opencode-go" || page === "commandcode";
  const guide = !isCustom ? catalogGuides[page] : null;

  const usageEnabled = prefs.data?.prefs.usageEnabled ?? false;
  const livestream = prefs.data?.prefs.livestream ?? true;
  const usageOptions = prefs.data?.prefs ?? defaultUsageOptions;

  const group = rows ?? [];
  const searchable = isCustom && group.length > 6;
  const visible = searchable ? group.filter((item) => matchesSource(item, search)) : group;
  const first = !isCustom && rows?.length === 0;
  const closingFirstRef = useRef(false);
  useEffect(() => {
    if (!first) {
      closingFirstRef.current = false;
      return;
    }
    if (closingFirstRef.current) return;
    setDialogOpen(true);
  }, [first]);
  const closeAdd = () => {
    if (first) closingFirstRef.current = true;
    setDialogOpen(false);
    setApiKey("");
    setBaseURL("");
    setFormError("");
  };

  const templates = useQuery({
    queryKey: ["provider-templates"],
    queryFn: () => api.providerTemplates(false),
    enabled: isCustom && templateDialogOpen,
    staleTime: 5 * 60_000,
  });

  const selectedTemplate = templates.data?.find((item) => item.id === selectedTemplateId) ?? null;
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

  const addedTemplateIds = useMemo(
    () => new Set((rows ?? []).map((item) => item.templateId).filter((id): id is string => Boolean(id))),
    [rows],
  );
  const groupedTemplates = useMemo(
    () => groupTemplates(filteredTemplates),
    [filteredTemplates],
  );

  const hasSources = (rows?.length ?? 0) > 0;
  const usage = useQuery({
    queryKey: ["account-usage", page],
    queryFn: () => api.accountUsage(page),
    enabled: supportsUsage && hasSources && usageEnabled,
    staleTime: 60_000,
    refetchOnMount: false,
  });
  const usageByID = new Map((usageEnabled ? usage.data ?? [] : []).map((item) => [item.id, item]));

  const refreshUsage = useMutation({
    mutationFn: () => api.accountUsage(page),
    onSuccess: (data) => {
      client.setQueryData(["account-usage", page], data);
    },
  });

  const addSource = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      if (isCustom) {
        return api.addCustomSource(apiKey, baseURL);
      }
      return api.addCatalogSource(page, apiKey);
    },
    onSuccess: async (created) => {
      addedId.current = created.id;
      setDialogOpen(false);
      setApiKey("");
      setBaseURL("");
      setFormError("");
      setSearch("");
      await client.refetchQueries({ queryKey: ["api-sources"] });
      if (supportsUsage) void client.invalidateQueries({ queryKey: ["account-usage", page] });
      await client.invalidateQueries({ queryKey: ["home"] });
      await client.invalidateQueries({ queryKey: ["status"] });
      toastManager.add({
        title: t("添加成功，已同步 {count} 个模型", { count: created.modelCount }),
        type: "success",
      });
    },
    onError: (error) => {
      setFormError(errorText(error, locale));
    },
  });

  const addTemplateSource = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      if (!selectedTemplate) {
        throw new Error("未选择提供商模板");
      }
      return api.addTemplateSource(selectedTemplate.id, templateAPIKey);
    },
    onSuccess: async (created) => {
      addedId.current = created.id;
      setTemplateDialogOpen(false);
      setSelectedTemplateId(null);
      setTemplateQuery("");
      setTemplateAPIKey("");
      setTemplateError("");
      setSearch("");
      await client.refetchQueries({ queryKey: ["api-sources"] });
      await client.invalidateQueries({ queryKey: ["home"] });
      await client.invalidateQueries({ queryKey: ["status"] });
      toastManager.add({
        title: t("添加成功，已同步 {count} 个模型", { count: created.modelCount }),
        type: "success",
      });
    },
    onError: (error) => {
      setTemplateError(errorText(error, locale));
    },
  });

  const refreshModels = useMutation({
    mutationFn: (id: string) => api.refreshAPISource(id),
    onSuccess: async (updated) => {
      await client.refetchQueries({ queryKey: ["api-sources"] });
      void client.invalidateQueries({ queryKey: ["api-source-detail", updated.id] });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
      toastManager.add({
        title: t("模型已更新（{count} 个）", { count: updated.modelCount }),
        type: "success",
      });
    },
  });

  const removeSource = useMutation({
    mutationFn: (id: string) => api.deleteAPISource(id),
    onSuccess: async () => {
      setPendingDelete(null);
      if (supportsUsage && rows?.length === 1) void navigate("/subscriptions", { replace: true });
      await client.invalidateQueries({ queryKey: ["api-sources"] });
      if (supportsUsage) void client.invalidateQueries({ queryKey: ["account-usage", page] });
      await client.invalidateQueries({ queryKey: ["home"] });
      await client.invalidateQueries({ queryKey: ["status"] });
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
    setSelectedTemplateId(null);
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

  const emptyActions = isCustom ? (
    <>
      <Button onClick={openTemplateDialog}>
        <Plus size={15} trigger="auto" />
        {t("从模板添加")}
      </Button>
      <Button variant="outline" onClick={openAddDialog}>
        <SquarePen size={15} trigger="auto" />
        {t("手动添加")}
      </Button>
    </>
  ) : (
    <Button onClick={openAddDialog}>
      <Plus size={15} trigger="auto" />
      {t("添加账号")}
    </Button>
  );

  const actions = (
    <>
      {isCustom ? (
        <>
          <Button onClick={openTemplateDialog}>
            <Plus size={15} trigger="auto" />
            {t("从模板添加")}
          </Button>
          <Button variant="ghost" onClick={openAddDialog}>
            <SquarePen size={15} trigger="auto" />
            {t("手动添加")}
          </Button>
        </>
      ) : (
        <Button onClick={openAddDialog}>
          <Plus size={15} trigger="auto" />
          {t("添加账号")}
        </Button>
      )}
      {supportsUsage && prefs.isError && hasSources ? (
        <Button variant="outline" onClick={() => void prefs.refetch()}>
          {t("重试读取用量设置")}
        </Button>
      ) : null}
      {supportsUsage && hasSources && usageEnabled ? (
        <Button
          variant="ghost"
          loading={refreshUsage.isPending}
          onClick={() => refreshUsage.mutate()}
        >
          <RotateCw size={15} trigger="auto" />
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
          setTemplateAPIKey("");
          setTemplateError("");
        }
      }}
    >
      <DialogPopup
        className={selectedTemplate === null ? "max-w-xl" : undefined}
        closeProps={{ "aria-label": t("关闭") }}
      >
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
            <div className="dialog-body flex flex-col gap-3">
              <InputGroup>
                <InputGroupAddon align="inline-start">
                  <Search size={15} trigger="none" className="text-muted-foreground" />
                </InputGroupAddon>
                <InputGroupInput
                  autoFocus
                  type="search"
                  autoComplete="off"
                  placeholder={t("搜索提供商名称、ID 或域名…")}
                  value={templateQuery}
                  onChange={(event) => setTemplateQuery(event.target.value)}
                />
              </InputGroup>
              <div className="h-92 overflow-hidden">
                {templates.isLoading && !templates.data ? (
                  <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
                    {t("正在加载提供商模板…")}
                  </div>
                ) : templates.isError && !templates.data ? (
                  <div className="flex h-full items-center justify-center px-4">
                    <ReadStatus retry={() => void templates.refetch()}>{errorText(templates.error, locale)}</ReadStatus>
                  </div>
                ) : filteredTemplates.length === 0 ? (
                  <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
                    {t("未找到匹配的提供商模板")}
                  </div>
                ) : (
                  <ScrollArea className="h-full" overscrollContain scrollFade>
                    <div className="py-1">
                      {templateQuery.trim() ? (
                        <div className="template-list">
                          {filteredTemplates.map((item) => {
                            const added = addedTemplateIds.has(item.id);
                            return (
                              <button
                                key={item.id}
                                type="button"
                                className={`template-row focus-outline ${added ? "template-row-done" : ""}`}
                                onClick={() => {
                                  setSelectedTemplateId(item.id);
                                  setTemplateAPIKey("");
                                  setTemplateError("");
                                }}
                              >
                                <TemplateLogo templateId={item.id} name={item.name} />
                                <div className="flex min-w-0 flex-1 items-baseline gap-2">
                                  <span className="field-label shrink-0">{item.name}</span>
                                  <span className="caption soft min-w-0 truncate">{displayHost(item.baseUrl)}</span>
                                </div>
                                <span className="caption soft shrink-0 tabular-nums">
                                  {t("{count} 个模型", { count: item.modelCount })}
                                </span>
                                {added ? (
                                  <Check size={14} trigger="none" className="shrink-0 text-success-foreground" />
                                ) : null}
                              </button>
                            );
                          })}
                        </div>
                      ) : (
                        <>
                          {groupedTemplates.map((section) => (
                            <div className="template-group" key={section.label}>
                              <div className="template-group-label caption soft">{t(section.label)}</div>
                              <div className="template-list">
                                {section.items.map((item) => {
                                  const added = addedTemplateIds.has(item.id);
                                  return (
                                    <button
                                      key={item.id}
                                      type="button"
                                      className={`template-row focus-outline ${added ? "template-row-done" : ""}`}
                                      onClick={() => {
                                        setSelectedTemplateId(item.id);
                                        setTemplateAPIKey("");
                                        setTemplateError("");
                                      }}
                                    >
                                      <TemplateLogo templateId={item.id} name={item.name} />
                                      <div className="flex min-w-0 flex-1 items-baseline gap-2">
                                        <span className="field-label shrink-0">{item.name}</span>
                                        <span className="caption soft min-w-0 truncate">{displayHost(item.baseUrl)}</span>
                                      </div>
                                      <span className="caption soft shrink-0 tabular-nums">
                                        {t("{count} 个模型", { count: item.modelCount })}
                                      </span>
                                      {added ? (
                                        <Check size={14} trigger="none" className="shrink-0 text-success-foreground" />
                                      ) : null}
                                    </button>
                                  );
                                })}
                              </div>
                            </div>
                          ))}
                        </>
                      )}
                    </div>
                  </ScrollArea>
                )}
              </div>
            </div>
            <DialogFooter className="sm:justify-between">
              <Button
                type="button"
                variant="ghost"
                onClick={() => {
                  setTemplateDialogOpen(false);
                  openAddDialog();
                }}
              >
                {t("没找到？手动添加")}
              </Button>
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
              <DialogTitle className="flex items-center gap-2">
                <TemplateLogo
                  key={selectedTemplate.id}
                  templateId={selectedTemplate.id}
                  name={selectedTemplate.name}
                  size="title"
                />
                <span className="min-w-0 wrap-anywhere">{selectedTemplate.name}</span>
              </DialogTitle>
              <DialogDescription>
                {t("填入 API Key 即可接入，密钥仅保存在本机。")}
              </DialogDescription>
            </DialogHeader>
            <div className="field-stack dialog-body">
              <div className="form-notes">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-medium text-foreground">Base URL</span>
                  <span className="caption soft">{t("{count} 个模型", { count: selectedTemplate.modelCount })}</span>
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
                          notifyAppError(error, { client, locale }),
                        );
                      }}
                    >
                      <ExternalLink size={15} trigger="auto" />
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
                <p role="alert" className="text-xs wrap-anywhere text-destructive-foreground">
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
                  setSelectedTemplateId(null);
                  setTemplateError("");
                }}
              >
                <ArrowLeft size={15} trigger="auto" />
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
          closeAdd();
        }
      }}
      onOpenChangeComplete={(open) => {
        if (!open && closingFirstRef.current && first) {
          closingFirstRef.current = false;
          void navigate("/subscriptions/add", { replace: true });
        }
      }}
    >
      <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
        <form onSubmit={handleSubmit}>
          <DialogHeader>
            <DialogTitle>{isCustom ? t("手动添加") : t(guide?.title ?? "添加账号")}</DialogTitle>
            <DialogDescription>
              {isCustom
                ? t("akproxy 会自动探测模型及其能力")
                : t("使用订阅附带的 API Key，添加后即可使用。")}
            </DialogDescription>
          </DialogHeader>
          <div className="field-stack dialog-body">
            {guide ? (
              <div className="form-notes">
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
                        notifyAppError(error, { client, locale }),
                      );
                    }}
                  >
                    <ExternalLink size={15} trigger="auto" />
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
              <p role="alert" className="text-xs wrap-anywhere text-destructive-foreground">
                {formError}
              </p>
            ) : null}
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={addSource.isPending}
              onClick={closeAdd}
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

  if (sources.isError && !rows?.length) {
    return <ReadStatus page retry={() => void sources.refetch()}>{errorText(sources.error, locale)}</ReadStatus>;
  }
  if (!rows) {
    return <ReadStatus page>{t(isCustom ? "正在读取 API 来源…" : "正在读取账号…")}</ReadStatus>;
  }
  if (first) return <><SubscriptionAddPage />{addDialog}</>;
  if (rows.length === 0) {
    return (
      <>
        <Empty>
          <EmptyHeader>
            <EmptyMedia><Cube size={40} trigger="none" /></EmptyMedia>
            <EmptyTitle>{t("接入 API")}</EmptyTitle>
          </EmptyHeader>
          <div className="empty-actions">{emptyActions}</div>
        </Empty>
        {templateDialog}
        {addDialog}
      </>
    );
  }

  return (
    <section className="flex flex-col">
      {isCustom ? (
        <PageHeader>
          {actions}
          {searchable && (
            <div className="relative ml-auto w-72 shrink-0">
              <Search size={15} trigger="none" className="pointer-events-none absolute top-1/2 left-3 z-10 -translate-y-1/2 text-muted-foreground" />
              <Input type="search" autoComplete="off" value={search}
                aria-label={t("搜索名称、域名或密钥尾号")} placeholder={t("搜索名称、域名或密钥尾号")}
                onChange={(event) => {
                  setSearch(event.target.value);
                  event.target.closest('[data-slot="scroll-area-viewport"]')?.scrollTo(0, 0);
                }} />
            </div>
          )}
        </PageHeader>
      ) : <SubscriptionHeader page={page}>{actions}</SubscriptionHeader>}
      {sources.isError && <ReadStatus retry={() => void sources.refetch()}>{errorText(sources.error, locale)}</ReadStatus>}
      {visible.length === 0 && (
        <div className="flex flex-col items-center gap-3 py-16 text-sm text-muted-foreground" role="status">
          {t("没有匹配的结果")}
          <Button variant="outline" size="sm" onClick={() => setSearch("")}>{t("清除搜索")}</Button>
        </div>
      )}
      <ul className={isCustom ? "content-grid source-list" : "content-grid"}>
        {visible.map((source) => {
          const plan = usageByID.get(source.id)?.plan;
          const isRefreshing = refreshModels.isPending && refreshModels.variables === source.id;
          const isManualCustom = isCustom && !source.templateId;
          const keyLabel = sourceKeyLabel(source.keyMask, livestream);
          const titleText = maskAccountLabel(source.label || (isCustom ? t("API 来源") : source.keyMask), livestream);
          return (
            <li className="min-w-0" key={source.id} onFocus={(event) => {
              // Native focus scrolling can leave a partially visible row under the sticky header.
              const row = event.currentTarget;
              if (isCustom && row.contains(event.target) && event.target.matches(":focus-visible")) {
                row.scrollIntoView({ block: "nearest" });
              }
            }} ref={(item) => {
              if (item && addedId.current === source.id) {
                item.scrollIntoView({ block: "nearest" });
                addedId.current = null;
              }
            }}>
              <Card>
                {isCustom && (
                  <DialogTrigger
                    handle={details}
                    payload={source.id}
                    aria-label={t("查看 {name} 的详情", { name: [titleText, keyLabel].filter(Boolean).join(" · ") })}
                    className="source-open focus-outline"
                  />
                )}
                {isCustom ? (
                  <div className="card-head-aligned" data-slot="card-header">
                    <span aria-hidden className="card-head-icon">
                      <SourceIcon size={24} templateId={source.templateId} />
                    </span>
                    <div className="min-w-0">
                      <div className="card-title truncate" title={titleText}>{titleText}</div>
                      <div className="caption soft mt-0.5 flex items-baseline gap-2">
                        <span className="shrink-0">{source.modelCount === 1 ? t("1 个模型") : t("{count} 个模型", { count: source.modelCount })}</span>
                        {source.keyMask && <span className="truncate font-mono">{keyLabel}</span>}
                      </div>
                    </div>
                    <div className="card-head-action-optical relative" data-slot="card-action">
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={isManualCustom ? t("重新探测模型") : t("刷新模型")}
                        title={isManualCustom ? t("重新探测模型") : t("刷新模型")}
                        disabled={refreshModels.isPending}
                        onClick={() => refreshModels.mutate(source.id)}
                      >
                        <RotateCw
                          size={15}
                          trigger="auto"
                          className={isRefreshing ? "animate-spin" : undefined}
                        />
                      </Button>
                      <Menu>
                        <MenuTrigger aria-label={t("更多")} className={buttonVariants({ variant: "ghost", size: "icon-sm" })}>
                          <MoreHorizontal size={16} trigger="auto" />
                        </MenuTrigger>
                        <MenuPopup align="end">
                          <MenuItem variant="destructive" onClick={() => setPendingDelete(source)}>
                            <Trash size={15} trigger="auto" />{t("删除")}
                          </MenuItem>
                        </MenuPopup>
                      </Menu>
                    </div>
                  </div>
                ) : (
                  <CardHeader>
                    <div className="min-w-0">
                      <CardTitle>
                        <span title={titleText} className="truncate font-mono">{titleText}</span>
                        {plan ? <Badge>{t(plan)}</Badge> : null}
                      </CardTitle>
                      <div className="source-meta caption soft">
                        <span className="shrink-0">{source.modelCount === 1 ? t("1 个模型") : t("{count} 个模型", { count: source.modelCount })}</span>
                      </div>
                    </div>
                    <CardAction className="relative">
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t("刷新模型")}
                        title={t("刷新模型")}
                        disabled={refreshModels.isPending}
                        onClick={() => refreshModels.mutate(source.id)}
                      >
                        <RotateCw
                          size={15}
                          trigger="auto"
                          className={isRefreshing ? "animate-spin" : undefined}
                        />
                      </Button>
                      <Menu>
                        <MenuTrigger aria-label={t("更多")} className={buttonVariants({ variant: "ghost", size: "icon-sm" })}>
                          <MoreHorizontal size={16} trigger="auto" />
                        </MenuTrigger>
                        <MenuPopup align="end">
                          <MenuItem variant="destructive" onClick={() => setPendingDelete(source)}>
                            <Trash size={15} trigger="auto" />{t("删除")}
                          </MenuItem>
                        </MenuPopup>
                      </Menu>
                    </CardAction>
                  </CardHeader>
                )}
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
      {isCustom && (
        <Dialog handle={details}>
          {({ payload: sourceId }) => {
            const source = rows.find((row) => row.id === sourceId);
            return (
              <DialogPopup className="h-144 max-w-4xl overflow-hidden" closeProps={{ "aria-label": t("关闭") }}>
                {source ? (
                  <SourceDetails
                    key={source.id}
                    source={source}
                    livestream={livestream}
                    refreshing={refreshModels.isPending && refreshModels.variables === source.id}
                    onRefresh={() => refreshModels.mutate(source.id)}
                  />
                ) : (
                  <DialogHeader><DialogTitle>{t("来源不存在")}</DialogTitle></DialogHeader>
                )}
              </DialogPopup>
            );
          }}
        </Dialog>
      )}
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
                  isCustom && pendingDelete ? `${pendingDelete.label} · ${sourceKeyLabel(pendingDelete.keyMask, livestream)}` : pendingDelete?.keyMask ?? "",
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
              <Trash size={15} trigger="auto" />
              {t("删除")}
            </Button>
          </AlertDialogFooter>
        </AlertDialogPopup>
      </AlertDialog>
    </section>
  );
};
