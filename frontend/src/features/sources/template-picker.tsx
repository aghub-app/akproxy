import { ExternalLink, Search } from "kubai-icons-react/duotone";
import { ArrowLeft, ArrowRight, Check, XIcon } from "kubai-icons-react/line";
import { openExternalURL } from "@/lib/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FC, type FormEvent, useMemo, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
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
import { Skeleton } from "@/components/ui/skeleton";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { ReadStatus } from "@/components/page";
import { SourceIcon } from "@/features/source-icon";
import { api, errorText, type APISource, type ProviderTemplate } from "@/lib/desktop";
import type { TranslationKey } from "@/lib/i18n";
import { notifyAppError } from "@/lib/error-toast";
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

function groupTemplates(items: ProviderTemplate[]) {
  const vendors: ProviderTemplate[] = [];
  const relays: ProviderTemplate[] = [];
  const others: ProviderTemplate[] = [];
  for (const item of items) {
    if (vendorTemplateIds.has(item.id)) vendors.push(item);
    else if (relayTemplateIds.has(item.id)) relays.push(item);
    else others.push(item);
  }
  const groups: { label: TranslationKey; items: ProviderTemplate[] }[] = [
    { label: "官方厂商", items: vendors },
    { label: "聚合与中转", items: relays },
    { label: "其他提供商", items: others },
  ];
  return groups.filter((group) => group.items.length > 0);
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

export function useTemplatePicker(
  rows: APISource[] | undefined,
  onCreated: (source: APISource) => Promise<void>,
  openManual: () => void,
) {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const [templateDialogOpen, setTemplateDialogOpen] = useState(false);
  const [templateQuery, setTemplateQuery] = useState("");
  const [activeTemplateId, setActiveTemplateId] = useState<string | null>(null);
  const [selectedTemplateId, setSelectedTemplateId] = useState<string | null>(null);
  const paletteListRef = useRef<HTMLDivElement | null>(null);
  const [templateAPIKey, setTemplateAPIKey] = useState("");
  const [templateError, setTemplateError] = useState("");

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

  const addTemplateSource = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      if (!selectedTemplate) {
        throw new Error(t("未选择提供商模板"));
      }
      return api.addTemplateSource(selectedTemplate.id, templateAPIKey);
    },
    onSuccess: async (created) => {
      setTemplateDialogOpen(false);
      setSelectedTemplateId(null);
      setTemplateQuery("");
      setTemplateAPIKey("");
      setTemplateError("");
      await onCreated(created);
    },
    onError: (error) => {
      setTemplateError(errorText(error, locale));
    },
  });

  function openTemplateDialog() {
    setTemplateQuery("");
    setActiveTemplateId(null);
    setSelectedTemplateId(null);
    setTemplateAPIKey("");
    setTemplateError("");
    setTemplateDialogOpen(true);
  }

  function handleTemplateSubmit(event: FormEvent) {
    event.preventDefault();
    setTemplateError("");
    addTemplateSource.mutate();
  }

  const dialog = (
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
                  <ReadStatus error={templates.error} retry={() => void templates.refetch()} />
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
                  openManual();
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
                        void openExternalURL(selectedTemplate.doc!).catch((error: unknown) =>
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

  return { open: openTemplateDialog, dialog };
}
