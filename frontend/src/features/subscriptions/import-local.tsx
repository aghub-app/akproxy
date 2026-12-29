import { Download, RotateCw, Search } from "kubai-icons-react/duotone";
import { ArrowLeft, ArrowRight, Check, XIcon } from "kubai-icons-react/line";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { useDirectory } from "@/app/directory";
import { ReadStatus } from "@/components/page";
import { LocalOriginIcon } from "@/features/local-origin-icon";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogPopup, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import { toastManager } from "@/components/ui/toast";
import {
  api,
  errorText,
  type LocalImportOrigin,
  type LocalSubscriptionCandidate,
} from "@/lib/desktop";
import { maskAccountLabel } from "@/lib/livestream";
import { subscriptions } from "@/lib/providers";
import { usePresentation } from "@/presentation";

const serviceById = new Map<string, (typeof subscriptions)[number]>(
  subscriptions.map((service) => [service.id, service]),
);

export function ImportLocalSubscriptions({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const { prefs } = useDirectory();
  const livestream = prefs.data?.prefs.livestream ?? true;

  const [selectedOriginId, setSelectedOriginId] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [submitError, setSubmitError] = useState("");

  const scan = useQuery({
    queryKey: ["local-subscription-scan"],
    queryFn: () => api.scanLocalSubscriptions(),
    enabled: open,
    staleTime: 0,
    gcTime: 0,
  });

  const origins = useMemo<LocalImportOrigin[]>(
    () => scan.data?.origins ?? [],
    [scan.data],
  );
  const candidates = useMemo<LocalSubscriptionCandidate[]>(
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
    () => (selectedOrigin ? candidates.filter((item) => item.source === selectedOrigin.id) : []),
    [candidates, selectedOrigin],
  );

  const showSearch = originCandidates.length > 6;

  const filtered = useMemo(() => {
    if (!showSearch) return originCandidates;
    const q = query.trim().toLowerCase();
    if (!q) return originCandidates;
    return originCandidates.filter((item) => {
      const service = serviceById.get(item.serviceId);
      const serviceLabel = service?.label ?? item.serviceId;
      return (
        item.label.toLowerCase().includes(q) ||
        serviceLabel.toLowerCase().includes(q) ||
        item.plan.toLowerCase().includes(q)
      );
    });
  }, [originCandidates, query, showSearch]);

  const selectableVisible = useMemo(
    () => filtered.filter((item) => !item.alreadyAdded),
    [filtered],
  );

  const selectedList = useMemo(
    () => originCandidates
      .filter((item) => !item.alreadyAdded && selectedIds.has(item.id))
      .map((item) => item.id),
    [originCandidates, selectedIds],
  );

  const allVisibleSelected =
    selectableVisible.length > 0 && selectableVisible.every((item) => selectedIds.has(item.id));

  const importMutation = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: (ids: string[]) => api.importLocalSubscriptions(ids),
    onSuccess: async (result) => {
      const importedCount = result.imported?.length ?? 0;
      const skippedCount = result.skipped?.length ?? 0;
      if (importedCount > 0) {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["accounts"] }),
          client.invalidateQueries({ queryKey: ["home"] }),
          client.invalidateQueries({ queryKey: ["home", "models"] }),
          client.invalidateQueries({ queryKey: ["account-usage"] }),
        ]);
      }
      if (importedCount > 0 && skippedCount > 0) {
        toastManager.add({
          title: t("已导入 {count} 个账号，跳过 {skipped} 个已存在账号", {
            count: importedCount,
            skipped: skippedCount,
          }),
          type: "success",
        });
      } else if (importedCount > 0) {
        toastManager.add({
          title: t("已导入 {count} 个账号", { count: importedCount }),
          type: "success",
        });
      } else {
        toastManager.add({
          title: t("所选账号均已存在，未重复导入"),
          type: "info",
        });
      }
      closeDialog();
    },
    onError: (error) => {
      setSubmitError(errorText(error, locale));
    },
  });

  function closeDialog() {
    setSelectedOriginId(null);
    setQuery("");
    setSelectedIds(new Set());
    setSubmitError("");
    onOpenChange(false);
  }

  function chooseOrigin(originId: string) {
    setSelectedOriginId(originId);
    setQuery("");
    setSubmitError("");
    const next = new Set<string>();
    for (const item of candidates) {
      if (item.source === originId && !item.alreadyAdded) {
        next.add(item.id);
      }
    }
    setSelectedIds(next);
  }

  function backToOrigins() {
    setSelectedOriginId(null);
    setQuery("");
    setSelectedIds(new Set());
    setSubmitError("");
  }

  function rescan() {
    setSelectedIds(new Set());
    setSubmitError("");
    void scan.refetch();
  }

  function toggleCandidate(id: string) {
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

  const busy = scan.isFetching || importMutation.isPending;

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !importMutation.isPending) {
          closeDialog();
        }
      }}
    >
      <DialogPopup
        className="max-w-xl overflow-hidden"
        showCloseButton={false}
        closeProps={{ "aria-label": t("关闭") }}
      >
        <DialogTitle className="sr-only">
          {selectedOrigin ? selectedOrigin.label : t("导入本地订阅")}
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
              {showSearch ? (
                <>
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
                    aria-label={t("搜索本地订阅账号")}
                    placeholder={t("搜索 {source} 中的订阅账号…", { source: selectedOrigin.label })}
                    value={query}
                    disabled={importMutation.isPending}
                    onChange={(event) => setQuery(event.target.value)}
                  />
                </>
              ) : (
                <span className="flex min-w-0 flex-1 items-center gap-2">
                  <span aria-hidden className="flex shrink-0 items-center">
                    <LocalOriginIcon originId={selectedOrigin.id} label={selectedOrigin.label} size={18} />
                  </span>
                  <span className="field-label min-w-0 flex-1 truncate">{selectedOrigin.label}</span>
                </span>
              )}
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
                onClick={closeDialog}
              >
                <XIcon size={15} trigger="none" />
              </Button>
            </div>

            <div className="flex items-center justify-between gap-2 px-4 py-2">
              <span className="caption soft tabular-nums">
                {t("发现 {count} 项，已选 {selected} 项", {
                  count: filtered.length,
                  selected: selectedList.length,
                })}
              </span>
              {selectableVisible.length > 0 && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  disabled={busy}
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
                    {filtered.map((candidate) => {
                      const service = serviceById.get(candidate.serviceId);
                      const Icon = service?.icon;
                      const isChecked = candidate.alreadyAdded || selectedIds.has(candidate.id);
                      const meta = [
                        service?.label ?? candidate.serviceId,
                        candidate.plan ? t(candidate.plan) : "",
                      ].filter(Boolean).join(" · ");

                      return (
                        <div
                          key={candidate.id}
                          role="option"
                          aria-selected={isChecked}
                          className="palette-row cursor-pointer py-2.5"
                          onClick={() => {
                            if (!candidate.alreadyAdded && !busy) {
                              toggleCandidate(candidate.id);
                            }
                          }}
                        >
                          <Checkbox
                            checked={isChecked}
                            disabled={candidate.alreadyAdded || busy}
                            aria-label={maskAccountLabel(candidate.label, livestream)}
                            onClick={(event) => event.stopPropagation()}
                            onCheckedChange={() => {
                              if (!candidate.alreadyAdded && !busy) {
                                toggleCandidate(candidate.id);
                              }
                            }}
                          />
                          {Icon ? (
                            <span aria-hidden className="picker-icon-tile">
                              <Icon size={20} />
                            </span>
                          ) : null}
                          <div className="flex min-w-0 flex-1 flex-col">
                            <span className="field-label truncate">
                              {maskAccountLabel(candidate.label, livestream)}
                            </span>
                            <span className="caption soft truncate">{meta}</span>
                          </div>
                          {candidate.alreadyAdded ? (
                            <span className="inline-flex shrink-0 items-center gap-1 text-xs text-success-foreground">
                              <Check size={13} trigger="none" />
                              {t("已添加")}
                            </span>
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
                {selectedList.length > 0
                  ? t("已选择 {count} 项", { count: selectedList.length })
                  : t("选择要导入的订阅账号")}
              </span>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={importMutation.isPending}
                  onClick={closeDialog}
                >
                  {t("取消")}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  loading={importMutation.isPending}
                  disabled={busy || selectedList.length === 0}
                  onClick={() => importMutation.mutate(selectedList)}
                >
                  {selectedList.length > 0
                    ? t("导入所选（{count}）", { count: selectedList.length })
                    : t("导入所选")}
                </Button>
              </div>
            </div>
          </>
        ) : (
          <>
            <div className="palette-header">
              <Download size={16} trigger="none" className="shrink-0 text-muted-foreground" />
              <span className="field-label min-w-0 flex-1 truncate">{t("导入本地订阅")}</span>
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
                onClick={closeDialog}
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
                onClick={closeDialog}
              >
                {t("取消")}
              </Button>
            </div>
          </>
        )}
      </DialogPopup>
    </Dialog>
  );
}
