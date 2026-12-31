import { Search } from "kubai-icons-react/duotone";
import { copyText } from "@/lib/runtime";
import { type ReactNode, useId, useMemo, useState } from "react";
import { ReadStatus } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import { addSilentToast } from "@/components/ui/toast";
import type { TranslationKey } from "@/lib/i18n";
import { maskAccountLabel } from "@/lib/livestream";
import { playUiSound } from "@/lib/ui-sounds";
import { usePresentation } from "@/presentation";
import type { APISourceModel } from "@/lib/desktop";

const SEARCHABLE_MODEL_THRESHOLD = 6;
const INITIAL_MODEL_LIMIT = 60;
const MODEL_LIMIT_STEP = 120;

const modalityLabels: Record<string, TranslationKey> = {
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

type ModelListProps = {
  models: APISourceModel[];
  livestream: boolean;
  loading: boolean;
  error: unknown;
  errorTitle?: string;
  action?: ReactNode;
  retry: () => void;
} & (
  | { kind: "source"; modelCount: number }
  | { kind: "subscription" }
);

export function ModelList(props: ModelListProps) {
  const { models, livestream, loading, error, errorTitle, retry } = props;
  const { t } = usePresentation();
  const source = props.kind === "source";
  const count = source ? props.modelCount : models.length;
  const [modelQuery, setModelQuery] = useState("");
  const [visibleLimit, setVisibleLimit] = useState(INITIAL_MODEL_LIMIT);
  const listId = useId();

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

  function modelMetaParts(model: APISourceModel): string[] {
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
      const kind = mod.toLowerCase();
      if (!Object.hasOwn(modalityLabels, kind)) continue;
      const label = t(modalityLabels[kind]);
      if (!parts.includes(label)) parts.push(label);
    }
    return parts;
  }

  function copyModelId(modelId: string) {
    void copyText(modelId).then(
      () => {
        playUiSound("copy");
        addSilentToast({ title: t("已复制模型 ID"), type: "success" });
      },
      () => addSilentToast({ title: t("复制失败，请重试"), type: "error" }),
    );
  }

  return (
    <section className="flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="flex min-h-7 shrink-0 flex-wrap items-center gap-3 pe-10">
        <div className="flex items-baseline gap-2">
          <h3 className="card-title">{t("模型")}</h3>
          <span className="caption soft tabular-nums">
            {trimmedQuery
              ? t("{matched} / {total}", { matched: filteredModels.length, total: models.length })
              : count === 1 ? t("1 个模型") : t("{count} 个模型", { count })}
          </span>
        </div>
        {props.action}
        {searchable && (
          <div className={source ? "relative ml-auto min-w-0 flex-1 max-w-64" : "relative ml-auto min-w-0 max-w-64 flex-1"}>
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
        {error !== null && error !== undefined ? (
          <ReadStatus error={error} title={errorTitle} retry={retry} />
        ) : loading ? (
          <div
            className="grid grid-cols-1 gap-2.5 sm:grid-cols-2"
            aria-busy="true"
            aria-label={t("正在读取模型…")}
          >
            {Array.from({ length: 6 }, (_, index) => (
              <div key={index} className="model-tile flex flex-col gap-2 px-3.5 py-3">
                <Skeleton className="h-4 w-3/4" />
                <Skeleton className="h-3 w-1/2" />
                <Skeleton className="mt-1 h-3 w-2/3" />
              </div>
            ))}
          </div>
        ) : models.length === 0 ? (
          <Empty size="panel">
            <EmptyHeader>
              <EmptyTitle className="soft">{t(source ? "暂无已同步的模型" : "暂无可用模型")}</EmptyTitle>
            </EmptyHeader>
          </Empty>
        ) : filteredModels.length === 0 ? (
          <Empty size="panel" role="status" aria-live="polite">
            <EmptyHeader>
              <EmptyTitle className="soft">
                {t("没有匹配「{query}」的结果", { query: modelQuery.trim() })}
              </EmptyTitle>
            </EmptyHeader>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                setModelQuery("");
                setVisibleLimit(INITIAL_MODEL_LIMIT);
              }}
            >
              {t("清除搜索")}
            </Button>
          </Empty>
        ) : (
          <ScrollArea
            className="w-auto -me-3.5 min-h-0 flex-1"
            overscrollContain
            scrollFade
            scrollbarGutter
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
              aria-label={t(source ? "已同步的模型" : "可用模型")}
              className={source ? "focus-outline grid select-text grid-cols-1 gap-2.5 sm:grid-cols-2" : "focus-outline grid grid-cols-1 gap-2.5 sm:grid-cols-2"}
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
                      onClick={() => copyModelId(model.id)}
                    >
                      <span className={nameText ? "field-label wrap-anywhere" : "code-value wrap-anywhere"}>
                        {nameText || idText}
                      </span>
                      {nameText && (
                        <span className={source ? "caption soft wrap-anywhere font-mono" : "caption soft font-mono wrap-anywhere"}>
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
  );
}
