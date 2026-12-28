import {
  Cube,
  ExternalLink,
  MoreHorizontal,
  Search,
  SquarePen,
  Trash,
} from "kubai-icons-react/duotone";
import { ArrowLeft, ArrowRight, Check, Plus, XIcon } from "kubai-icons-react/line";
import { Browser } from "@wailsio/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FC, type FormEvent, useMemo, useRef, useState } from "react";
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
import { Card } from "@/components/ui/card";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from "@/components/ui/dialog";
import { useCardMorph } from "@/hooks/use-card-morph";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import { toastManager } from "@/components/ui/toast";
import { useDirectory } from "@/app/directory";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "@/components/ui/menu";
import { Tooltip, TooltipPopup, TooltipTrigger } from "@/components/ui/tooltip";
import { PageHeader, ReadStatus } from "@/components/page";
import { RefreshIcon } from "@/components/refresh-button";
import { SourceIcon } from "@/features/source-icon";
import { SourceDetails } from "@/features/source-details";
import { matchesSource } from "@/lib/navigation";
import { api, errorText, type APISource, type ProviderTemplate } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";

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
  const isTitle = size === "title";

  if (failed) {
    return (
      <span
        className={isTitle ? "flex size-6 shrink-0 items-center justify-center text-muted-foreground" : "palette-icon-tile text-muted-foreground"}
        aria-hidden="true"
      >
        <SourceIcon templateId={templateId} size={isTitle ? 24 : 16} />
      </span>
    );
  }

  return (
    <span
      className={isTitle ? "flex size-6 shrink-0 items-center justify-center" : "palette-icon-tile"}
      aria-hidden="true"
    >
      <img
        src={templateLogoURL(templateId)}
        alt={name}
        loading="lazy"
        decoding="async"
        className={isTitle ? "size-6 object-contain dark:invert" : "size-4 object-contain dark:invert"}
        onError={() => setFailed(true)}
      />
    </span>
  );
};

export const APISourcesPanel: FC = () => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const { sources, prefs } = useDirectory();
  const rows = sources.data?.custom;
  const [search, setSearch] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [templateDialogOpen, setTemplateDialogOpen] = useState(false);
  const [templateQuery, setTemplateQuery] = useState("");
  const [activeTemplateId, setActiveTemplateId] = useState<string | null>(null);
  const [selectedTemplateId, setSelectedTemplateId] = useState<string | null>(null);
  const paletteListRef = useRef<HTMLDivElement | null>(null);
  const [templateAPIKey, setTemplateAPIKey] = useState("");
  const [templateError, setTemplateError] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [baseURL, setBaseURL] = useState("");
  const [formError, setFormError] = useState("");
  const [pendingDelete, setPendingDelete] = useState<APISource | null>(null);
  const details = useCardMorph<string>((id) => id);
  const addedId = useRef<string | null>(null);

  const livestream = prefs.data?.prefs.livestream ?? true;

  const closeAdd = () => {
    setDialogOpen(false);
    setApiKey("");
    setBaseURL("");
    setFormError("");
  };

  const templates = useQuery({
    queryKey: ["provider-templates"],
    queryFn: () => api.providerTemplates(false),
    enabled: templateDialogOpen,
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
  const orderedTemplates = useMemo(
    () => (templateQuery.trim() ? filteredTemplates : groupedTemplates.flatMap((section) => section.items)),
    [templateQuery, filteredTemplates, groupedTemplates],
  );
  const effectiveActiveTemplateId =
    activeTemplateId && orderedTemplates.some((item) => item.id === activeTemplateId)
      ? activeTemplateId
      : (orderedTemplates[0]?.id ?? null);

  function selectTemplate(id: string) {
    setSelectedTemplateId(id);
    setTemplateAPIKey("");
    setTemplateError("");
  }

  function moveActiveTemplate(delta: 1 | -1) {
    if (orderedTemplates.length === 0) return;
    const currentIndex = orderedTemplates.findIndex((item) => item.id === effectiveActiveTemplateId);
    const nextIndex = currentIndex === -1
      ? 0
      : (currentIndex + delta + orderedTemplates.length) % orderedTemplates.length;
    const nextItem = orderedTemplates[nextIndex];
    setActiveTemplateId(nextItem.id);
    const el = paletteListRef.current?.querySelector<HTMLElement>(`[data-template-id="${CSS.escape(nextItem.id)}"]`);
    el?.scrollIntoView({ block: "nearest" });
  }

  function renderTemplateRow(item: ProviderTemplate) {
    const added = addedTemplateIds.has(item.id);
    const isActive = effectiveActiveTemplateId === item.id;
    return (
      <button
        key={item.id}
        type="button"
        role="option"
        aria-selected={isActive}
        data-active={isActive ? "true" : undefined}
        data-template-id={item.id}
        className="palette-row"
        onMouseMove={() => {
          if (activeTemplateId !== item.id) {
            setActiveTemplateId(item.id);
          }
        }}
        onClick={() => selectTemplate(item.id)}
      >
        <TemplateLogo templateId={item.id} name={item.name} />
        <div className="flex min-w-0 flex-1 items-baseline gap-2.5">
          <span className="field-label max-w-[48%] shrink-0 truncate">{item.name}</span>
          <span className="caption soft palette-host min-w-0 flex-1 truncate">{displayHost(item.baseUrl)}</span>
        </div>
        <span className="caption soft shrink-0 whitespace-nowrap tabular-nums">
          {t("{count} 个模型", { count: item.modelCount })}
        </span>
        {added ? (
          <Check size={14} trigger="none" className="shrink-0 text-success-foreground" />
        ) : null}
      </button>
    );
  }

  const addSource = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: () => api.addCustomSource(apiKey, baseURL),
    onSuccess: async (created) => {
      addedId.current = created.id;
      setDialogOpen(false);
      setApiKey("");
      setBaseURL("");
      setFormError("");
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
      await client.invalidateQueries({ queryKey: ["api-sources"] });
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
    setActiveTemplateId(null);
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

  const actions = (
    <>
      <Button onClick={openTemplateDialog}>
        <Plus size={15} trigger="auto" />
        {t("从模板添加")}
      </Button>
      <Button variant={rows?.length ? "ghost" : "outline"} onClick={openAddDialog}>
        <SquarePen size={15} trigger="auto" />
        {t("手动添加")}
      </Button>
    </>
  );

  const templateDialog = (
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
        className={selectedTemplate === null ? "max-w-xl overflow-hidden" : undefined}
        showCloseButton={selectedTemplate !== null}
        closeProps={{ "aria-label": t("关闭") }}
      >
        {selectedTemplate === null ? (
          <>
            <DialogTitle className="sr-only">{t("从模板添加")}</DialogTitle>
            <div className="palette-header">
              <Search size={16} trigger="none" className="shrink-0 text-muted-foreground" />
              <input
                autoFocus
                type="search"
                autoComplete="off"
                className="palette-input"
                aria-label={t("从模板添加")}
                placeholder={
                  templates.data
                    ? t("搜索 {count} 家提供商名称、ID 或域名…", { count: templates.data.length })
                    : t("搜索提供商名称、ID 或域名…")
                }
                value={templateQuery}
                onChange={(event) => {
                  setTemplateQuery(event.target.value);
                  setActiveTemplateId(null);
                }}
                onKeyDown={(event) => {
                  if (event.key === "ArrowDown") {
                    event.preventDefault();
                    moveActiveTemplate(1);
                  } else if (event.key === "ArrowUp") {
                    event.preventDefault();
                    moveActiveTemplate(-1);
                  } else if (event.key === "Enter" && effectiveActiveTemplateId) {
                    event.preventDefault();
                    selectTemplate(effectiveActiveTemplateId);
                  }
                }}
              />
              {templateQuery.trim() && templates.data ? (
                <span className="caption soft shrink-0 tabular-nums">
                  {t("{matched} / {total}", { matched: filteredTemplates.length, total: templates.data.length })}
                </span>
              ) : null}
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                data-slot="dialog-close"
                aria-label={t("关闭")}
                onClick={() => setTemplateDialogOpen(false)}
              >
                <XIcon size={15} trigger="none" />
              </Button>
            </div>
            <div className="palette-body" ref={paletteListRef}>
              {templates.isLoading && !templates.data ? (
                <div
                  className="palette-list"
                  aria-busy="true"
                  aria-label={t("正在加载提供商模板…")}
                >
                  {Array.from({ length: 8 }, (_, index) => (
                    <div key={index} className="palette-row pointer-events-none">
                      <Skeleton className="size-7 shrink-0 rounded-md" />
                      <div className="flex min-w-0 flex-1 items-center gap-2.5">
                        <Skeleton className="h-3.5 w-28" />
                        <Skeleton className="h-3 w-36" />
                      </div>
                      <Skeleton className="h-3 w-12 shrink-0" />
                    </div>
                  ))}
                </div>
              ) : templates.isError && !templates.data ? (
                <div className="flex h-full items-center justify-center px-4">
                  <ReadStatus retry={() => void templates.refetch()}>{errorText(templates.error, locale)}</ReadStatus>
                </div>
              ) : orderedTemplates.length === 0 ? (
                <Empty size="panel" className="h-full" role="status" aria-live="polite">
                  <EmptyHeader>
                    <EmptyTitle className="soft">
                      {templateQuery.trim()
                        ? t("没有匹配「{query}」的结果", { query: templateQuery.trim() })
                        : t("未找到匹配的提供商模板")}
                    </EmptyTitle>
                  </EmptyHeader>
                  {templateQuery.trim() ? (
                    <Button type="button" variant="outline" size="sm" onClick={() => setTemplateQuery("")}>
                      {t("清除搜索")}
                    </Button>
                  ) : null}
                </Empty>
              ) : (
                <ScrollArea className="h-full" overscrollContain scrollFade scrollbarGutter>
                  <div className="palette-list" role="listbox" aria-label={t("从模板添加")}>
                    {templateQuery.trim() ? (
                      orderedTemplates.map((item) => renderTemplateRow(item))
                    ) : (
                      groupedTemplates.map((section) => (
                        <div className="palette-group" key={section.label}>
                          <div className="palette-group-label caption soft">{t(section.label)}</div>
                          {section.items.map((item) => renderTemplateRow(item))}
                        </div>
                      ))
                    )}
                  </div>
                </ScrollArea>
              )}
            </div>
            <div className="palette-footer">
              <button
                type="button"
                className="palette-footer-action caption"
                onClick={() => {
                  setTemplateDialogOpen(false);
                  openAddDialog();
                }}
              >
                <span>{t("没找到？手动添加")}</span>
                <ArrowRight size={13} trigger="none" />
              </button>
            </div>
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
                  <span className="caption soft tabular-nums">{t("{count} 个模型", { count: selectedTemplate.modelCount })}</span>
                </div>
                <div className="wrap-anywhere font-mono text-foreground/90">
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
                variant="ghost"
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
  );

  const addDialog = (
    <Dialog
      open={dialogOpen}
      onOpenChange={(open) => {
        if (!open && !addSource.isPending) {
          closeAdd();
        }
      }}
    >
      <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
        <form onSubmit={handleSubmit}>
          <DialogHeader>
            <DialogTitle>{t("手动添加")}</DialogTitle>
            <DialogDescription>
              {t("akproxy 会自动探测模型及其能力")}
            </DialogDescription>
          </DialogHeader>
          <div className="field-stack dialog-body">
            <Field>
              <FieldLabel>API Key</FieldLabel>
              <Input
                type="password"
                autoComplete="off"
                placeholder="sk-..."
                value={apiKey}
                disabled={addSource.isPending}
                onChange={(event) => setApiKey(event.target.value)}
              />
            </Field>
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
              disabled={!apiKey.trim() || !baseURL.trim()}
            >
              {t("探测并添加")}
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
    return <ReadStatus page>{t("正在读取 API 来源…")}</ReadStatus>;
  }
  if (rows.length === 0) {
    return (
      <>
        <Empty>
          <EmptyHeader>
            <EmptyMedia><Cube size={40} trigger="none" /></EmptyMedia>
            <EmptyTitle>{t("接入 API")}</EmptyTitle>
          </EmptyHeader>
          <div className="empty-actions">{actions}</div>
        </Empty>
        {templateDialog}
        {addDialog}
      </>
    );
  }

  const searchable = rows.length > 6;
  const visible = searchable ? rows.filter((item) => matchesSource(item, search)) : rows;

  return (
    <section className="flex flex-col">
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
      {sources.isError && <ReadStatus retry={() => void sources.refetch()}>{errorText(sources.error, locale)}</ReadStatus>}
      {visible.length === 0 && (
        <Empty size="panel" role="status" aria-live="polite">
          <EmptyHeader>
            <EmptyTitle className="soft">
              {search.trim()
                ? t("没有匹配「{query}」的结果", { query: search.trim() })
                : t("没有匹配的结果")}
            </EmptyTitle>
          </EmptyHeader>
          <Button variant="outline" size="sm" onClick={() => setSearch("")}>{t("清除搜索")}</Button>
        </Empty>
      )}
      <ul className="content-grid source-list">
        {visible.map((source) => {
          const isRefreshing = refreshModels.isPending && refreshModels.variables === source.id;
          const isManualCustom = !source.templateId;
          const keyLabel = sourceKeyLabel(source.keyMask, livestream);
          const titleText = maskAccountLabel(source.label || t("API 来源"), livestream);
          const isMorphHidden = details.canMorph && details.activeKey === source.id;
          return (
            <li className="min-w-0" key={source.id} onFocus={(event) => {
              // Native focus scrolling can leave a partially visible row under the sticky header.
              const row = event.currentTarget;
              if (row.contains(event.target) && event.target.matches(":focus-visible")) {
                row.scrollIntoView({ block: "nearest" });
              }
            }} ref={(item) => {
              if (item && addedId.current === source.id) {
                item.scrollIntoView({ block: "nearest" });
                addedId.current = null;
              }
            }}>
              <Card
                data-morph-card={source.id}
                className={isMorphHidden ? "invisible" : undefined}
              >
                <button
                  type="button"
                  data-sound="none"
                  aria-label={t("查看 {name} 的详情", { name: [titleText, keyLabel].filter(Boolean).join(" · ") })}
                  className="source-open focus-outline"
                  onClick={() => details.open(source.id)}
                />
                <div className="card-head-aligned" data-slot="card-header">
                  <span aria-hidden data-morph-icon={source.id} className="card-head-icon">
                    <SourceIcon size={24} templateId={source.templateId} />
                  </span>
                  <div className="min-w-0">
                    <div className="card-title truncate">
                      <span data-morph-title={source.id} className="inline-block max-w-full truncate align-bottom">
                        {titleText}
                      </span>
                    </div>
                    <div className="caption soft mt-0.5 truncate tabular-nums">
                      {source.modelCount === 1 ? t("1 个模型") : t("{count} 个模型", { count: source.modelCount })}
                    </div>
                  </div>
                  <div className="card-head-action-optical relative" data-slot="card-action">
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            data-sound="refresh"
                            aria-label={isManualCustom ? t("重新探测模型") : t("刷新模型")}
                            disabled={refreshModels.isPending}
                            onClick={() => refreshModels.mutate(source.id)}
                          />
                        }
                      >
                        <RefreshIcon
                          size={15}
                          refreshing={isRefreshing}
                          failed={refreshModels.isError && refreshModels.variables === source.id}
                        />
                      </TooltipTrigger>
                      <TooltipPopup>{isManualCustom ? t("重新探测模型") : t("刷新模型")}</TooltipPopup>
                    </Tooltip>
                    <Menu>
                      <MenuTrigger aria-label={t("更多")} className={buttonVariants({ variant: "ghost", size: "icon-sm" })}>
                        <MoreHorizontal size={16} trigger="auto" />
                      </MenuTrigger>
                      <MenuPopup align="end">
                        <MenuItem variant="destructive" data-sound="none" onClick={() => setPendingDelete(source)}>
                          <Trash size={15} trigger="auto" />{t("删除")}
                        </MenuItem>
                      </MenuPopup>
                    </Menu>
                  </div>
                </div>
              </Card>
            </li>
          );
        })}
      </ul>
      <Dialog
        open={details.active !== null}
        onOpenChange={(open) => {
          if (!open) details.close();
        }}
      >
        {details.active ? (() => {
          const source = rows.find((row) => row.id === details.active);
          return (
            <DialogPopup
              morph={details.canMorph}
              className="h-144 max-w-4xl overflow-hidden"
              closeProps={{ "aria-label": t("关闭") }}
            >
              {source ? (
                <SourceDetails
                  key={source.id}
                  source={source}
                  livestream={livestream}
                  refreshing={refreshModels.isPending && refreshModels.variables === source.id}
                  refreshFailed={refreshModels.isError && refreshModels.variables === source.id}
                  onRefresh={() => refreshModels.mutate(source.id)}
                />
              ) : (
                <DialogHeader><DialogTitle>{t("来源不存在")}</DialogTitle></DialogHeader>
              )}
            </DialogPopup>
          );
        })() : null}
      </Dialog>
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
                  pendingDelete ? `${pendingDelete.label} · ${sourceKeyLabel(pendingDelete.keyMask, livestream)}` : "",
                  livestream,
                ),
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogClose render={<Button variant="outline" />}>{t("取消")}</AlertDialogClose>
            <Button
              variant="destructive"
              data-sound="delete"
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
