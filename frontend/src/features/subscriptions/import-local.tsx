import { Download } from "kubai-icons-react/duotone";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { useDirectory } from "@/app/directory";
import { ReadStatus } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from "@/components/ui/dialog";
import { toastManager } from "@/components/ui/toast";
import { api, errorText, type LocalSubscriptionCandidate } from "@/lib/desktop";
import { maskAccountLabel } from "@/lib/livestream";
import { subscriptions } from "@/lib/providers";
import { cn } from "@/lib/utils";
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

  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());

  const scan = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: () => api.scanLocalSubscriptions(),
    onSuccess: (data) => {
      const next = new Set<string>();
      for (const candidate of data.candidates ?? []) {
        if (!candidate.alreadyAdded) {
          next.add(candidate.id);
        }
      }
      setSelectedIds(next);
    },
  });

  const importMutation = useMutation({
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
      onOpenChange(false);
    },
  });

  const runScan = scan.mutate;
  const resetScan = scan.reset;
  useEffect(() => {
    if (open) {
      runScan();
    } else {
      resetScan();
      setSelectedIds(new Set());
    }
  }, [open, runScan, resetScan]);

  const candidates = useMemo<LocalSubscriptionCandidate[]>(
    () => scan.data?.candidates ?? [],
    [scan.data],
  );
  const importableIds = useMemo(
    () => candidates.filter((item) => !item.alreadyAdded).map((item) => item.id),
    [candidates],
  );
  const selectedList = useMemo(
    () => importableIds.filter((id) => selectedIds.has(id)),
    [importableIds, selectedIds],
  );
  const allSelected = importableIds.length > 0 && selectedList.length === importableIds.length;

  function toggleCandidate(id: string) {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
  }

  function toggleAll() {
    if (allSelected) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(importableIds));
    }
  }

  const busy = scan.isPending || importMutation.isPending;

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!importMutation.isPending) onOpenChange(nextOpen);
      }}
    >
      <DialogPopup className="max-w-lg" closeProps={{ "aria-label": t("关闭") }}>
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Download size={20} trigger="none" />
            <span>{t("导入本地订阅")}</span>
          </DialogTitle>
          <DialogDescription>
            {t("从本机 Magpie 登录记录中扫描并选择导入受支持的 OAuth 订阅账号。")}
          </DialogDescription>
        </DialogHeader>

        <div className="dialog-body flex flex-col gap-3">
          {scan.isPending ? (
            <ReadStatus>{t("正在扫描本机订阅登录…")}</ReadStatus>
          ) : scan.isError ? (
            <ReadStatus retry={() => scan.mutate()}>{errorText(scan.error, locale)}</ReadStatus>
          ) : !scan.data?.found ? (
            <div className="flex flex-col gap-1 py-4 text-center">
              <p className="body-copy">{t("未检测到本机 Magpie 登录记录")}</p>
              <p className="caption soft">
                {t("仅读取本机 ~/.config/magpie/logins.json 中的受支持 OAuth 订阅。")}
              </p>
            </div>
          ) : candidates.length === 0 ? (
            <div className="flex flex-col gap-1 py-4 text-center">
              <p className="body-copy">{t("未发现可导入的订阅账号")}</p>
              <p className="caption soft">
                {t("目前支持导入具备完整 OAuth 令牌的 Codex 与 Grok 订阅。")}
              </p>
            </div>
          ) : (
            <>
              <div className="flex items-center justify-between gap-2">
                <span className="caption soft tabular-nums">
                  {t("发现 {count} 个账号，已选 {selected} 个", {
                    count: candidates.length,
                    selected: selectedList.length,
                  })}
                </span>
                {importableIds.length > 1 ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={busy}
                    onClick={toggleAll}
                  >
                    {allSelected ? t("取消全选") : t("全选")}
                  </Button>
                ) : null}
              </div>

              <ul className="flex max-h-72 flex-col gap-1.5 overflow-y-auto">
                {candidates.map((candidate) => {
                  const service = serviceById.get(candidate.serviceId);
                  const Icon = service?.icon;
                  const checked = !candidate.alreadyAdded && selectedIds.has(candidate.id);
                  const meta = [
                    service?.label ?? candidate.serviceId,
                    candidate.plan ? t(candidate.plan) : "",
                    "Magpie",
                  ].filter(Boolean).join(" · ");

                  return (
                    <li key={candidate.id}>
                      <label
                        className={cn(
                          "flex items-center gap-3 rounded-lg px-3 py-2.5 transition-colors",
                          candidate.alreadyAdded
                            ? "opacity-60"
                            : "cursor-pointer hover:bg-accent/50",
                          checked && "bg-accent/40",
                        )}
                      >
                        <Checkbox
                          checked={checked}
                          disabled={candidate.alreadyAdded || busy}
                          onCheckedChange={() => toggleCandidate(candidate.id)}
                        />
                        {Icon ? (
                          <span aria-hidden className="picker-icon-tile">
                            <Icon size={20} />
                          </span>
                        ) : null}
                        <span className="flex min-w-0 flex-1 flex-col">
                          <span className="field-label truncate">
                            {maskAccountLabel(candidate.label, livestream)}
                          </span>
                          <span className="caption soft truncate">{meta}</span>
                        </span>
                        {candidate.alreadyAdded ? (
                          <span className="caption soft shrink-0">{t("已导入")}</span>
                        ) : null}
                      </label>
                    </li>
                  );
                })}
              </ul>
            </>
          )}
        </div>

        <DialogFooter className="sm:justify-between">
          <Button
            type="button"
            variant="ghost"
            disabled={busy}
            onClick={() => scan.mutate()}
          >
            {t("重新扫描")}
          </Button>
          <div className="flex flex-col-reverse gap-2 sm:flex-row">
            <Button
              type="button"
              variant="outline"
              disabled={importMutation.isPending}
              onClick={() => onOpenChange(false)}
            >
              {t("取消")}
            </Button>
            <Button
              type="button"
              loading={importMutation.isPending}
              disabled={busy || selectedList.length === 0}
              onClick={() => importMutation.mutate(selectedList)}
            >
              {selectedList.length > 0
                ? t("导入所选 ({count})", { count: selectedList.length })
                : t("导入所选")}
            </Button>
          </div>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
