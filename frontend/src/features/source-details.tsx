import { ArrowSquareOutIcon, CaretDownIcon, CaretRightIcon } from "@phosphor-icons/react";
import { useQuery } from "@tanstack/react-query";
import { Browser } from "@wailsio/runtime";
import { useId, useState } from "react";
import { ReadStatus } from "@/components/page";
import { Button } from "@/components/ui/button";
import { DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { toastManager } from "@/components/ui/toast";
import { SourceIcon } from "@/features/source-icon";
import { api, errorText, type APISource } from "@/lib/desktop";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";

export function SourceDetails({ source, livestream }: { source: APISource; livestream: boolean }) {
  const { t, locale } = usePresentation();
  const [expanded, setExpanded] = useState(false);
  const listId = useId();
  const detail = useQuery({
    queryKey: ["api-source-detail", source.id, source.updatedAt],
    queryFn: () => api.apiSourceDetail(source.id),
    networkMode: "always",
    gcTime: 0,
  });
  const current = detail.data?.source ?? source;
  const models = detail.data?.models ?? [];
  const doc = detail.data?.doc;
  const updated = Date.parse(current.updatedAt);
  const Caret = expanded ? CaretDownIcon : CaretRightIcon;

  return (
    <>
      <DialogHeader>
        <DialogTitle className="flex items-center gap-2">
          <span className="shrink-0" aria-hidden><SourceIcon templateId={current.templateId} size={24} /></span>
          <span className="min-w-0 wrap-anywhere">{maskAccountLabel(current.label, livestream) || t("API 来源")}</span>
        </DialogTitle>
      </DialogHeader>
      <div className="min-h-0 overflow-y-auto px-6 pb-6 text-sm">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-6 gap-y-3">
          {current.baseUrl && (
            <>
              <dt className="text-muted-foreground">{t("上游地址")}</dt>
              <dd className="select-text break-all font-mono text-sm">{current.baseUrl}</dd>
            </>
          )}
          {current.keyMask && (
            <>
              <dt className="text-muted-foreground">API Key</dt>
              <dd className="font-mono text-sm">{sourceKeyLabel(current.keyMask, livestream)}</dd>
            </>
          )}
          {Number.isFinite(updated) && (
            <>
              <dt className="text-muted-foreground">{t("最近更新")}</dt>
              <dd><time dateTime={current.updatedAt}>{new Intl.DateTimeFormat(locale, {
                dateStyle: "medium", timeStyle: "short",
              }).format(updated)}</time></dd>
            </>
          )}
        </dl>
        <div className="mt-4 flex items-center justify-between gap-2">
          {detail.isError ? (
            <ReadStatus retry={() => void detail.refetch()}>{t("无法读取来源详情")}</ReadStatus>
          ) : (
            <Button
              variant="ghost" size="sm" className="-ms-2.5"
              aria-expanded={expanded} aria-controls={expanded ? listId : undefined}
              disabled={!models.length} onClick={() => setExpanded(!expanded)}
            >
              <Caret weight="bold" />
              {current.modelCount === 1 ? t("1 个模型") : t("{count} 个模型", { count: current.modelCount })}
            </Button>
          )}
          {doc && (
            <Button
              variant="link" size="sm" className="-me-2.5 text-muted-foreground"
              onClick={() => void Browser.OpenURL(doc).catch((error: unknown) =>
                toastManager.add({ title: errorText(error, locale), type: "error" }),
              )}
            >
              {t("官方文档")}<ArrowSquareOutIcon weight="duotone" />
            </Button>
          )}
        </div>
        {expanded && models.length > 0 && (
          <ul id={listId} tabIndex={0} aria-label={t("已同步的模型")}
            className="mt-2 max-h-56 select-text space-y-1.5 overflow-y-auto overscroll-contain rounded-lg bg-muted/60 p-3 font-mono text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
            {models.map((id) => <li key={id} className="break-all">{maskAccountLabel(id, livestream)}</li>)}
          </ul>
        )}
      </div>
    </>
  );
}
