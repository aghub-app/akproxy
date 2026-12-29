import { ExternalLink } from "kubai-icons-react/duotone";
import { useQuery } from "@tanstack/react-query";
import { openExternalURL } from "@/lib/runtime";
import { useMemo } from "react";
import { RefreshButton } from "@/components/refresh-button";
import { Button } from "@/components/ui/button";
import { DialogTitle } from "@/components/ui/dialog";
import { SourceIcon } from "@/features/source-icon";
import { api, type APISource } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";
import { ModelList } from "./model-list";

export function SourceDetails({
  source,
  livestream,
  refreshing = false,
  refreshFailed = false,
  onRefresh,
}: {
  source: APISource;
  livestream: boolean;
  refreshing?: boolean;
  refreshFailed?: boolean;
  onRefresh?: () => void;
}) {
  const { t, locale } = usePresentation();
  const detail = useQuery({
    queryKey: ["api-source-detail", source.id, source.updatedAt],
    queryFn: () => api.apiSourceDetail(source.id),
    networkMode: "always",
    gcTime: 0,
  });
  const current = detail.data?.source ?? source;
  const models = useMemo(() => (
    detail.data?.modelDetails?.length
      ? detail.data.modelDetails
      : (detail.data?.models ?? []).map((id) => ({ id }))
  ), [detail.data]);
  const doc = detail.data?.doc;
  const updated = Date.parse(current.updatedAt);

  return (
    <div className="body-copy detail-layout">
      <aside className="detail-aside">
        <DialogTitle className="flex items-center gap-2.5">
          <span className="inline-flex size-6 shrink-0 items-center justify-center" data-morph-modal-icon="" aria-hidden>
            <SourceIcon templateId={current.templateId} size={24} />
          </span>
          <span data-morph-modal-title="" className="inline-block min-w-0 max-w-full wrap-anywhere">
            {maskAccountLabel(current.label, livestream) || t("API 来源")}
          </span>
        </DialogTitle>
        <dl className="flex flex-col gap-4">
          {current.baseUrl && (
            <div className="min-w-0">
              <dt className="caption soft">{t("上游地址")}</dt>
              <dd className="code-value mt-1 select-text wrap-anywhere">{current.baseUrl}</dd>
            </div>
          )}
          {current.keyMask && (
            <div className="min-w-0">
              <dt className="caption soft">API Key</dt>
              <dd className="code-value mt-1 wrap-anywhere">{sourceKeyLabel(current.keyMask, livestream)}</dd>
            </div>
          )}
          {Number.isFinite(updated) && (
            <div className="min-w-0">
              <dt className="caption soft">{t("最近更新")}</dt>
              <dd className="mt-1"><time dateTime={current.updatedAt}>{new Intl.DateTimeFormat(locale, {
                dateStyle: "medium", timeStyle: "short",
              }).format(updated)}</time></dd>
            </div>
          )}
        </dl>
        {(onRefresh || doc) && (
          <div className="mt-auto flex flex-wrap items-center gap-2 pt-2">
            {onRefresh && (
              <RefreshButton size="sm" variant="outline" refreshing={refreshing} failed={refreshFailed} onClick={onRefresh}>
                {t("刷新")}
              </RefreshButton>
            )}
            {doc && (
              <Button
                variant="link" size="sm" className="text-muted-foreground"
                onClick={() => void openExternalURL(doc).catch((error: unknown) =>
                  notifyAppError(error, { locale }),
                )}
              >
                {t("官方文档")}<ExternalLink size={15} trigger="auto" />
              </Button>
            )}
          </div>
        )}
      </aside>

      <ModelList
        kind="source"
        models={models}
        modelCount={current.modelCount}
        livestream={livestream}
        loading={detail.isPending && !detail.data}
        error={detail.isError ? detail.error : null}
        errorTitle={detail.isError ? t("无法读取来源详情") : undefined}
        retry={() => void detail.refetch()}
      />
    </div>
  );
}
