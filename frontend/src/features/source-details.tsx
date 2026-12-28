import { ExternalLink, RotateCw, Search } from "kubai-icons-react/duotone";
import { useQuery } from "@tanstack/react-query";
import { Browser, Clipboard } from "@wailsio/runtime";
import { useId, useMemo, useState } from "react";
import { ReadStatus } from "@/components/page";
import { Button } from "@/components/ui/button";
import { DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import { SourceIcon } from "@/features/source-icon";
import { api, errorText, type APISource } from "@/lib/desktop";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";

const SEARCHABLE_MODEL_THRESHOLD = 6;
const INITIAL_MODEL_LIMIT = 60;
const MODEL_LIMIT_STEP = 120;

type ModelRow = {
  id: string;
  name?: string;
  contextLimit?: number;
  outputLimit?: number;
  reasoning?: boolean;
  inputModalities?: string[];
};

const modalityLabels: Record<string, string> = {
  image: "视觉",
  audio: "音频",
  video: "视频",
  pdf: "PDF",
};

function formatTokenCount(count: number): string {
  if (count >= 1_000_000) {
    if (count % 1_048_576 === 0) return `${count / 1_048_576}M`;
    if (count % 1_000_000 === 0) return `${count / 1_000_000}M`;
    return `${Number((count / 1_000_000).toFixed(1))}M`;
  }
  if (count >= 1_000) {
    if (count % 1024 === 0) return `${count / 1024}K`;
    if (count % 1000 === 0) return `${count / 1000}K`;
    return `${Math.round(count / 1000)}K`;
  }
  return String(count);
}

export function SourceDetails({
  source,
  livestream,
  refreshing = false,
  onRefresh,
}: {
  source: APISource;
  livestream: boolean;
  refreshing?: boolean;
  onRefresh?: () => void;
}) {
  const { t, locale } = usePresentation();
  const [modelQuery, setModelQuery] = useState("");
  const [visibleLimit, setVisibleLimit] = useState(INITIAL_MODEL_LIMIT);
  const listId = useId();
  const detail = useQuery({
    queryKey: ["api-source-detail", source.id, source.updatedAt],
    queryFn: () => api.apiSourceDetail(source.id),
    networkMode: "always",
    gcTime: 0,
  });
  const current = detail.data?.source ?? source;
  const models: ModelRow[] = useMemo(() => (
    detail.data?.modelDetails?.length
      ? detail.data.modelDetails
      : (detail.data?.models ?? []).map((id) => ({ id }))
  ), [detail.data]);
  const doc = detail.data?.doc;
  const updated = Date.parse(current.updatedAt);

  const searchable = models.length > SEARCHABLE_MODEL_THRESHOLD;
  const trimmedQuery = modelQuery.trim().toLowerCase();
  const filteredModels = useMemo(() => {
    if (!trimmedQuery) return models;
    return models.filter((model) =>
      model.id.toLowerCase().includes(trimmedQuery) ||
      (model.name?.toLowerCase().includes(trimmedQuery) ?? false),
    );
  }, [models, trimmedQuery]);
  const visibleModels = filteredModels.slice(0, visibleLimit);
  const remainingCount = filteredModels.length - visibleModels.length;

  function modelMetaParts(model: ModelRow): string[] {
    const parts: string[] = [];
    if (model.contextLimit && model.contextLimit > 0) {
      parts.push(t("{size} 上下文", { size: formatTokenCount(model.contextLimit) }));
    }
    if (model.outputLimit && model.outputLimit > 0) {
      parts.push(t("{size} 输出", { size: formatTokenCount(model.outputLimit) }));
    }
    if (model.reasoning) {
      parts.push(t("推理"));
    }
    for (const mod of model.inputModalities ?? []) {
      const label = modalityLabels[mod.toLowerCase()];
      if (label && !parts.includes(t(label))) {
        parts.push(t(label));
      }
    }
    return parts;
  }

  return (
    <div className="body-copy flex min-h-0 flex-1 flex-col gap-8 p-6 sm:flex-row">
      <aside className="flex shrink-0 flex-col gap-5 sm:w-60">
        <DialogTitle className="flex items-center gap-2.5">
          <span className="shrink-0" aria-hidden>
            <SourceIcon templateId={current.templateId} size={24} />
          </span>
          <span className="min-w-0 wrap-anywhere">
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
              <Button size="sm" variant="outline" loading={refreshing} onClick={onRefresh}>
                <RotateCw size={14} trigger="auto" />
                {t("刷新")}
              </Button>
            )}
            {doc && (
              <Button
                variant="link" size="sm" className="text-muted-foreground"
                onClick={() => void Browser.OpenURL(doc).catch((error: unknown) =>
                  toastManager.add({ title: errorText(error, locale), type: "error" }),
                )}
              >
                {t("官方文档")}<ExternalLink size={15} trigger="auto" />
              </Button>
            )}
          </div>
        )}
      </aside>

      <section className="flex min-h-0 min-w-0 flex-1 flex-col">
        <div className="flex shrink-0 flex-wrap items-center gap-3 pe-10">
          <div className="flex items-baseline gap-2">
            <h3 className="card-title">{t("模型")}</h3>
            <span className="caption soft tabular-nums">
              {trimmedQuery
                ? t("{matched} / {total}", { matched: filteredModels.length, total: models.length })
                : current.modelCount === 1 ? t("1 个模型") : t("{count} 个模型", { count: current.modelCount })}
            </span>
          </div>
          {searchable && (
            <div className="relative ml-auto min-w-0 flex-1 max-w-64">
              <Search size={15} trigger="none" className="pointer-events-none absolute top-1/2 left-3 z-10 -translate-y-1/2 text-muted-foreground" />
              <Input
                type="search"
                size="sm"
                autoComplete="off"
                value={modelQuery}
                aria-label={t("搜索模型名称或 ID")}
                placeholder={t("搜索模型名称或 ID")}
                onChange={(event) => {
                  setModelQuery(event.target.value);
                  setVisibleLimit(INITIAL_MODEL_LIMIT);
                }}
              />
            </div>
          )}
        </div>

        <div className="mt-4 flex min-h-0 flex-1 flex-col">
          {detail.isError ? (
            <ReadStatus retry={() => void detail.refetch()}>{t("无法读取来源详情")}</ReadStatus>
          ) : detail.isPending && !detail.data ? (
            <p className="caption soft py-8 text-center">{t("正在读取模型…")}</p>
          ) : models.length === 0 ? (
            <p className="caption soft py-8 text-center">{t("暂无已同步的模型")}</p>
          ) : filteredModels.length === 0 ? (
            <p className="caption soft py-8 text-center">{t("未找到匹配的模型")}</p>
          ) : (
            <ScrollArea
              className="min-h-0 flex-1"
              overscrollContain
              scrollFade
              onScrollCapture={(event) => {
                if (remainingCount <= 0) return;
                const target = event.target as HTMLElement | null;
                if (!target || target.dataset.slot !== "scroll-area-viewport") return;
                if (target.scrollTop + target.clientHeight >= target.scrollHeight - 120) {
                  setVisibleLimit((prev) => prev + MODEL_LIMIT_STEP);
                }
              }}
            >
              <ul
                id={listId}
                tabIndex={0}
                aria-label={t("已同步的模型")}
                className="focus-outline grid select-text grid-cols-1 gap-2.5 pe-2 sm:grid-cols-2"
              >
                {visibleModels.map((model) => {
                  const idText = maskAccountLabel(model.id, livestream);
                  const nameText = model.name ? maskAccountLabel(model.name, livestream) : "";
                  const meta = modelMetaParts(model);
                  return (
                    <li key={model.id} className="min-w-0">
                      <button
                        type="button"
                        data-sound="none"
                        title={t("点击复制模型 ID")}
                        className="model-tile focus-outline flex h-full w-full min-w-0 flex-col gap-1 px-3.5 py-3"
                        onClick={() => {
                          void Clipboard.SetText(model.id).then(
                            () => addSilentToast({ title: t("已复制模型 ID"), type: "success" }),
                            () => addSilentToast({ title: t("复制失败，请重试"), type: "error" }),
                          );
                        }}
                      >
                        <span className={nameText ? "field-label wrap-anywhere" : "code-value wrap-anywhere"}>
                          {nameText || idText}
                        </span>
                        {nameText && (
                          <span className="caption soft wrap-anywhere font-mono">
                            {idText}
                          </span>
                        )}
                        {meta.length > 0 && (
                          <span className="caption soft mt-auto pt-1.5 tabular-nums">
                            {meta.join(" · ")}
                          </span>
                        )}
                      </button>
                    </li>
                  );
                })}
              </ul>
              {remainingCount > 0 && (
                <div className="pt-3 pb-1 text-center">
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => setVisibleLimit((prev) => prev + MODEL_LIMIT_STEP)}
                  >
                    {t("显示更多（剩余 {count} 个）", { count: remainingCount })}
                  </Button>
                </div>
              )}
            </ScrollArea>
          )}
        </div>
      </section>
    </div>
  );
}
