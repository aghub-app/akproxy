import { Download, RotateCw, Search } from "kubai-icons-react/duotone";
import { ArrowLeft, ArrowRight, Check, XIcon } from "kubai-icons-react/line";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogPopup, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import { ReadStatus } from "@/components/page";
import { LocalOriginIcon } from "@/features/local-origin-icon";
import {
  api,
  errorText,
  type LocalImportBatchResult,
  type LocalImportCandidate,
  type LocalImportItemResult,
  type LocalImportOrigin,
} from "@/lib/desktop";
import { sourceKeyLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";

function displayHost(rawURL: string): string {
  try {
    return new URL(rawURL).host;
  } catch {
    return rawURL;
  }
}

export function useLocalImport(
  livestream: boolean,
  onImported: (result: LocalImportBatchResult) => Promise<void>,
) {
  const { t, locale } = usePresentation();
  const [open, setOpen] = useState(false);
  const [selectedOriginId, setSelectedOriginId] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [itemResults, setItemResults] = useState<Record<string, LocalImportItemResult>>({});
  const [submitError, setSubmitError] = useState("");

  const scan = useQuery({
    queryKey: ["local-provider-scan"],
    queryFn: () => api.scanLocalProviders(),
    enabled: open,
    staleTime: 0,
    gcTime: 0,
  });

  const origins = useMemo<LocalImportOrigin[]>(
    () => scan.data?.origins ?? [],
    [scan.data],
  );
  const candidates = useMemo<LocalImportCandidate[]>(
    () => scan.data?.candidates ?? [],
    [scan.data],
  );
  const warnings = useMemo<string[]>(
    () => scan.data?.warnings ?? [],
    [scan.data],
  );

  const selectedOrigin = useMemo(
    () => (selectedOriginId ? origins.find((origin) => origin.id === selectedOriginId) ?? null : null),
    [origins, selectedOriginId],
  );

  const originCandidates = useMemo(
    () => (selectedOrigin ? candidates.filter((item) => item.origin === selectedOrigin.id) : []),
    [candidates, selectedOrigin],
  );

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return originCandidates;
    return originCandidates.filter((item) => (
      item.name.toLowerCase().includes(q) ||
      item.baseUrl.toLowerCase().includes(q) ||
      (item.appType ?? "").toLowerCase().includes(q) ||
      item.keyMask.toLowerCase().includes(q)
    ));
  }, [originCandidates, query]);

  const selectableVisible = useMemo(
    () => filtered.filter((item) => !item.alreadyAdded && itemResults[item.id]?.status !== "imported"),
    [filtered, itemResults],
  );

  const selectedCount = useMemo(() => {
    let count = 0;
    for (const item of originCandidates) {
      if (selectedIds.has(item.id) && !item.alreadyAdded && itemResults[item.id]?.status !== "imported") {
        count++;
      }
    }
    return count;
  }, [originCandidates, selectedIds, itemResults]);

  const allVisibleSelected =
    selectableVisible.length > 0 && selectableVisible.every((item) => selectedIds.has(item.id));

  function toggleOne(id: string) {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function toggleAllVisible() {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (allVisibleSelected) {
        for (const item of selectableVisible) next.delete(item.id);
      } else {
        for (const item of selectableVisible) next.add(item.id);
      }
      return next;
    });
  }

  function chooseOrigin(originId: string) {
    setSelectedOriginId(originId);
    setQuery("");
    setSelectedIds(new Set());
    setSubmitError("");
  }

  function backToOrigins() {
    setSelectedOriginId(null);
    setQuery("");
    setSelectedIds(new Set());
    setSubmitError("");
  }

  const importMutation = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      const ids = originCandidates
        .filter((item) => selectedIds.has(item.id) && !item.alreadyAdded && itemResults[item.id]?.status !== "imported")
        .map((item) => item.id);
      return api.importLocalProviders(ids);
    },
    onSuccess: async (batch) => {
      const nextResults: Record<string, LocalImportItemResult> = { ...itemResults };
      const nextSelected = new Set(selectedIds);
      for (const item of batch.items ?? []) {
        nextResults[item.id] = item;
        if (item.status === "imported" || item.status === "skipped") {
          nextSelected.delete(item.id);
        }
      }
      setItemResults(nextResults);
      setSelectedIds(nextSelected);
      setSubmitError("");
      await onImported(batch);
      if (batch.failed === 0) {
        setOpen(false);
      }
    },
    onError: (error) => {
      setSubmitError(errorText(error, locale));
    },
  });

  function openDialog() {
    setSelectedOriginId(null);
    setQuery("");
    setSelectedIds(new Set());
    setItemResults({});
    setSubmitError("");
    setOpen(true);
  }

  function rescan() {
    setSelectedIds(new Set());
    setItemResults({});
    setSubmitError("");
    void scan.refetch();
  }

  const busy = scan.isFetching || importMutation.isPending;

  const dialog = (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !importMutation.isPending) {
          setOpen(false);
        }
      }}
    >
      <DialogPopup
        className="max-w-xl overflow-hidden"
        showCloseButton={false}
        closeProps={{ "aria-label": t("关闭") }}
      >
        <DialogTitle className="sr-only">
          {selectedOrigin ? selectedOrigin.label : t("从本地导入")}
        </DialogTitle>

        {selectedOrigin ? (
          <>
            <div className="palette-header">
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t("返回来源列表")}
                disabled={importMutation.isPending}
                onClick={backToOrigins}
              >
                <ArrowLeft size={15} trigger="none" />
              </Button>
              <span aria-hidden className="flex shrink-0 items-center">
                <LocalOriginIcon originId={selectedOrigin.id} label={selectedOrigin.label} size={18} />
              </span>
              <span className="field-label shrink-0">{selectedOrigin.label}</span>
              <Search size={15} trigger="none" className="shrink-0 text-muted-foreground" />
              <input
                autoFocus
                type="search"
                autoComplete="off"
                className="palette-input"
                aria-label={t("搜索本地供应商")}
                placeholder={t("搜索 {source} 中的供应商…", { source: selectedOrigin.label })}
                value={query}
                disabled={importMutation.isPending}
                onChange={(event) => setQuery(event.target.value)}
              />
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t("重新扫描")}
                disabled={busy}
                onClick={rescan}
              >
                <RotateCw size={14} trigger="none" className={scan.isFetching ? "animate-spin" : undefined} />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                data-slot="dialog-close"
                aria-label={t("关闭")}
                disabled={importMutation.isPending}
                onClick={() => setOpen(false)}
              >
                <XIcon size={15} trigger="none" />
              </Button>
            </div>

            <div className="flex items-center justify-between gap-2 px-4 py-2">
              <span className="caption soft tabular-nums">
                {t("发现 {count} 项，已选 {selected} 项", {
                  count: filtered.length,
                  selected: selectedCount,
                })}
              </span>
              {selectableVisible.length > 0 && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  disabled={importMutation.isPending}
                  onClick={toggleAllVisible}
                >
                  {allVisibleSelected ? t("取消全选") : t("全选可导入")}
                </Button>
              )}
            </div>

            <div className="palette-body">
              {filtered.length === 0 ? (
                <Empty size="panel" className="h-full" role="status" aria-live="polite">
                  <EmptyHeader>
                    <EmptyTitle className="soft">
                      {t("没有匹配「{query}」的结果", { query: query.trim() })}
                    </EmptyTitle>
                  </EmptyHeader>
                  <Button type="button" variant="outline" size="sm" onClick={() => setQuery("")}>
                    {t("清除搜索")}
                  </Button>
                </Empty>
              ) : (
                <ScrollArea className="h-full" overscrollContain scrollFade scrollbarGutter>
                  <div className="palette-list" role="listbox" aria-multiselectable="true" aria-label={selectedOrigin.label}>
                    {filtered.map((item) => {
                      const res = itemResults[item.id];
                      const isImported = item.alreadyAdded || res?.status === "imported" || res?.status === "skipped";
                      const isChecked = isImported || selectedIds.has(item.id);
                      const masked = sourceKeyLabel(item.keyMask, livestream);

                      return (
                        <div
                          key={item.id}
                          role="option"
                          aria-selected={isChecked}
                          className="palette-row cursor-pointer flex-col items-stretch gap-1 py-2.5"
                          onClick={() => {
                            if (!isImported && !importMutation.isPending) {
                              toggleOne(item.id);
                            }
                          }}
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <Checkbox
                              checked={isChecked}
                              disabled={isImported || importMutation.isPending}
                              aria-label={item.name}
                              onClick={(event) => event.stopPropagation()}
                              onCheckedChange={() => {
                                if (!isImported && !importMutation.isPending) {
                                  toggleOne(item.id);
                                }
                              }}
                            />
                            <div className="flex min-w-0 flex-1 items-baseline gap-2">
                              <span className="field-label max-w-[44%] shrink-0 truncate">{item.name}</span>
                              <span className="caption soft min-w-0 flex-1 truncate">{displayHost(item.baseUrl)}</span>
                            </div>
                            {item.appType ? (
                              <Badge size="sm" variant="secondary">{item.appType}</Badge>
                            ) : null}
                            {masked ? (
                              <span className="caption soft shrink-0 font-mono">{masked}</span>
                            ) : null}
                            {isImported ? (
                              <span className="inline-flex shrink-0 items-center gap-1 text-xs text-success-foreground">
                                <Check size={13} trigger="none" />
                                {t("已添加")}
                              </span>
                            ) : item.disabled ? (
                              <Badge size="sm" variant="outline">{t("已停用")}</Badge>
                            ) : null}
                          </div>
                          {res?.status === "failed" && res.error ? (
                            <p role="alert" className="pl-7 text-xs wrap-anywhere text-destructive-foreground">
                              {errorText(res.error, locale)}
                            </p>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                </ScrollArea>
              )}
            </div>

            {(warnings.length > 0 || submitError) && (
              <div className="px-4 py-2 text-xs text-destructive-foreground">
                {submitError || warnings.map((warning) => errorText(warning, locale)).join(locale === "en" ? "; " : "；")}
              </div>
            )}

            <div className="palette-footer justify-between">
              <span className="caption soft tabular-nums">
                {selectedCount > 0
                  ? t("已选择 {count} 项", { count: selectedCount })
                  : t("勾选后将自动探测模型并导入")}
              </span>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={importMutation.isPending}
                  onClick={() => setOpen(false)}
                >
                  {t("取消")}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  loading={importMutation.isPending}
                  disabled={selectedCount === 0}
                  onClick={() => importMutation.mutate()}
                >
                  {selectedCount > 0
                    ? t("导入所选（{count}）", { count: selectedCount })
                    : t("导入所选")}
                </Button>
              </div>
            </div>
          </>
        ) : (
          <>
            <div className="palette-header">
              <Download size={16} trigger="none" className="shrink-0 text-muted-foreground" />
              <span className="field-label min-w-0 flex-1 truncate">{t("从本地导入")}</span>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t("重新扫描")}
                disabled={busy}
                onClick={rescan}
              >
                <RotateCw size={14} trigger="none" className={scan.isFetching ? "animate-spin" : undefined} />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                data-slot="dialog-close"
                aria-label={t("关闭")}
                disabled={importMutation.isPending}
                onClick={() => setOpen(false)}
              >
                <XIcon size={15} trigger="none" />
              </Button>
            </div>

            <div className="palette-body">
              {scan.isLoading ? (
                <div className="palette-list" aria-busy="true" aria-label={t("正在扫描本地工具配置…")}>
                  {Array.from({ length: 4 }, (_, index) => (
                    <div key={index} className="palette-row pointer-events-none py-2.5">
                      <Skeleton className="size-8 shrink-0 rounded-lg" />
                      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                        <Skeleton className="h-3.5 w-28" />
                        <Skeleton className="h-3 w-40" />
                      </div>
                    </div>
                  ))}
                </div>
              ) : scan.isError ? (
                <div className="flex h-full items-center justify-center px-4">
                  <ReadStatus retry={rescan}>{errorText(scan.error, locale)}</ReadStatus>
                </div>
              ) : origins.length === 0 ? (
                <Empty size="panel" className="h-full" role="status" aria-live="polite">
                  <EmptyHeader>
                    <EmptyMedia><Download size={32} trigger="none" /></EmptyMedia>
                    <EmptyTitle className="soft">{t("未检测到可导入的本地工具配置")}</EmptyTitle>
                    <EmptyDescription>
                      {t("检测到本机已安装工具的可导入配置时将显示在此处。")}
                    </EmptyDescription>
                  </EmptyHeader>
                  <Button type="button" variant="outline" size="sm" onClick={rescan}>
                    {t("重新扫描")}
                  </Button>
                </Empty>
              ) : (
                <ScrollArea className="h-full" overscrollContain scrollFade scrollbarGutter>
                  <div className="palette-list" role="list" aria-label={t("选择本地来源")}>
                    {origins.map((origin) => (
                      <button
                        key={origin.id}
                        type="button"
                        className="picker-service-item"
                        onClick={() => chooseOrigin(origin.id)}
                      >
                        <span aria-hidden className="picker-icon-tile">
                          <LocalOriginIcon originId={origin.id} label={origin.label} size={24} />
                        </span>
                        <span className="flex min-w-0 flex-1 flex-col">
                          <span className="field-label truncate">{origin.label}</span>
                          <span className="caption soft tabular-nums">
                            {origin.importableCount > 0
                              ? t("发现 {count} 项，{importable} 项可导入", {
                                count: origin.count,
                                importable: origin.importableCount,
                              })
                              : t("发现 {count} 项，均已添加", { count: origin.count })}
                          </span>
                        </span>
                        <ArrowRight size={15} trigger="none" className="picker-item-arrow" />
                      </button>
                    ))}
                  </div>
                </ScrollArea>
              )}
            </div>

            {warnings.length > 0 && (
              <div className="px-4 py-2 text-xs text-destructive-foreground">
                {warnings.map((warning) => errorText(warning, locale)).join(locale === "en" ? "; " : "；")}
              </div>
            )}

            <div className="palette-footer justify-between">
              <span className="caption soft tabular-nums">
                {origins.length > 0 ? t("已检测到 {count} 个本地来源", { count: origins.length }) : ""}
              </span>
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={importMutation.isPending}
                onClick={() => setOpen(false)}
              >
                {t("取消")}
              </Button>
            </div>
          </>
        )}
      </DialogPopup>
    </Dialog>
  );

  return { open: openDialog, dialog };
}
