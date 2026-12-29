import { Download, RotateCw, Search } from "kubai-icons-react/duotone";
import { Check, XIcon } from "kubai-icons-react/line";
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
import {
  api,
  errorText,
  type LocalImportBatchResult,
  type LocalImportCandidate,
  type LocalImportItemResult,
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

function originBadgeText(item: LocalImportCandidate): string {
  return item.appType ? `${item.originLabel} · ${item.appType}` : item.originLabel;
}

export function useLocalImport(
  livestream: boolean,
  onImported: (result: LocalImportBatchResult) => Promise<void>,
) {
  const { t, locale } = usePresentation();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [originFilter, setOriginFilter] = useState<string>("all");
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

  const candidates = scan.data?.candidates ?? [];
  const detectedSources = scan.data?.sources ?? [];
  const warnings = scan.data?.warnings ?? [];

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return candidates.filter((item) => {
      if (originFilter !== "all" && item.origin !== originFilter) {
        return false;
      }
      if (!q) return true;
      return (
        item.name.toLowerCase().includes(q) ||
        item.baseUrl.toLowerCase().includes(q) ||
        item.originLabel.toLowerCase().includes(q) ||
        (item.appType ?? "").toLowerCase().includes(q) ||
        item.keyMask.toLowerCase().includes(q)
      );
    });
  }, [candidates, originFilter, query]);

  const selectableVisible = useMemo(
    () => filtered.filter((item) => !item.alreadyAdded && itemResults[item.id]?.status !== "imported"),
    [filtered, itemResults],
  );

  const selectedCount = useMemo(() => {
    let count = 0;
    for (const item of candidates) {
      if (selectedIds.has(item.id) && !item.alreadyAdded && itemResults[item.id]?.status !== "imported") {
        count++;
      }
    }
    return count;
  }, [candidates, selectedIds, itemResults]);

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

  const importMutation = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      const ids = candidates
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
    setQuery("");
    setOriginFilter("all");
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
        <DialogTitle className="sr-only">{t("从本地导入")}</DialogTitle>
        <div className="palette-header">
          <Search size={16} trigger="none" className="shrink-0 text-muted-foreground" />
          <input
            autoFocus
            type="search"
            autoComplete="off"
            className="palette-input"
            aria-label={t("搜索本地供应商")}
            placeholder={
              candidates.length > 0
                ? t("搜索 {count} 个本地供应商（Magpie / CC-Switch）…", { count: candidates.length })
                : t("检索本机 Magpie 与 CC-Switch 供应商…")
            }
            value={query}
            disabled={importMutation.isPending}
            onChange={(event) => setQuery(event.target.value)}
          />
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={t("重新扫描")}
            disabled={scan.isFetching || importMutation.isPending}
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

        {candidates.length > 0 && (
          <div className="flex items-center justify-between gap-2 px-4 py-2">
            <div className="flex items-center gap-1.5">
              {detectedSources.length > 1 && (
                <>
                  <Button
                    type="button"
                    size="xs"
                    variant={originFilter === "all" ? "secondary" : "ghost"}
                    disabled={importMutation.isPending}
                    onClick={() => setOriginFilter("all")}
                  >
                    {t("全部")}
                  </Button>
                  {detectedSources.includes("magpie") && (
                    <Button
                      type="button"
                      size="xs"
                      variant={originFilter === "magpie" ? "secondary" : "ghost"}
                      disabled={importMutation.isPending}
                      onClick={() => setOriginFilter("magpie")}
                    >
                      Magpie
                    </Button>
                  )}
                  {detectedSources.includes("cc-switch") && (
                    <Button
                      type="button"
                      size="xs"
                      variant={originFilter === "cc-switch" ? "secondary" : "ghost"}
                      disabled={importMutation.isPending}
                      onClick={() => setOriginFilter("cc-switch")}
                    >
                      CC-Switch
                    </Button>
                  )}
                </>
              )}
            </div>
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
        )}

        <div className="palette-body">
          {scan.isLoading ? (
            <div className="palette-list" aria-busy="true" aria-label={t("正在扫描本地供应商…")}>
              {Array.from({ length: 6 }, (_, index) => (
                <div key={index} className="palette-row pointer-events-none">
                  <Skeleton className="size-4 shrink-0 rounded-sm" />
                  <div className="flex min-w-0 flex-1 items-center gap-2.5">
                    <Skeleton className="h-3.5 w-28" />
                    <Skeleton className="h-3 w-36" />
                  </div>
                  <Skeleton className="h-4 w-14 shrink-0" />
                </div>
              ))}
            </div>
          ) : scan.isError ? (
            <div className="flex h-full items-center justify-center px-4">
              <ReadStatus retry={rescan}>{errorText(scan.error, locale)}</ReadStatus>
            </div>
          ) : candidates.length === 0 ? (
            <Empty size="panel" className="h-full" role="status" aria-live="polite">
              <EmptyHeader>
                <EmptyMedia><Download size={32} trigger="none" /></EmptyMedia>
                <EmptyTitle className="soft">{t("未发现可导入的本地供应商")}</EmptyTitle>
                <EmptyDescription>
                  {t("支持自动检索本机 Magpie 与 CC-Switch 中带远程地址和 API Key 的供应商。")}
                </EmptyDescription>
              </EmptyHeader>
              <Button type="button" variant="outline" size="sm" onClick={rescan}>
                {t("重新扫描")}
              </Button>
            </Empty>
          ) : filtered.length === 0 ? (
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
              <div className="palette-list" role="listbox" aria-multiselectable="true" aria-label={t("从本地导入")}>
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
                        <Badge size="sm" variant="secondary">{originBadgeText(item)}</Badge>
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
              ? t("已选择 {count} 个供应商", { count: selectedCount })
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
      </DialogPopup>
    </Dialog>
  );

  return { open: openDialog, dialog };
}
