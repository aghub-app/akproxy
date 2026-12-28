import { Search, Trash } from "kubai-icons-react/duotone";
import { useQuery } from "@tanstack/react-query";
import { Clipboard } from "@wailsio/runtime";
import { useId, useMemo, useState } from "react";
import { ReadStatus } from "@/components/page";
import { RefreshButton } from "@/components/refresh-button";
import { Button } from "@/components/ui/button";
import { DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import { addSilentToast } from "@/components/ui/toast";
import { UsageBars, type UsageOptions } from "@/features/accounts";
import { api, errorText, type AccountUsage } from "@/lib/desktop";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { subscriptions, usesKey, type SubscriptionID } from "@/lib/providers";
import { playUiSound } from "@/lib/ui-sounds";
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
  inputModalities?: string[] | null;
};

const modalityLabels: Record<string, string> = {
  image: "视觉",
  audio: "音频",
  video: "视频",
  pdf: "PDF",
};

const authKindLabels: Record<string, string> = {
  oauth: "浏览器登录",
  device: "设备码登录",
  "api-key": "API Key",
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

export function SubscriptionDetails({
  page,
  id,
  fallbackLabel,
  livestream,
  usageEnabled,
  showUsage,
  usage,
  usageLoading,
  usageFailed,
  usageOptions,
  needsReauth,
  loginActive,
  refreshing,
  refreshFailed = false,
  onRefresh,
  onReauthorize,
  onDelete,
}: {
  page: SubscriptionID;
  id: string;
  fallbackLabel: string;
  livestream: boolean;
  usageEnabled: boolean;
  showUsage: boolean;
  usage?: AccountUsage;
  usageLoading: boolean;
  usageFailed: boolean;
  usageOptions: UsageOptions;
  needsReauth: boolean;
  loginActive: boolean;
  refreshing: boolean;
  refreshFailed?: boolean;
  onRefresh: () => void;
  onReauthorize?: () => void;
  onDelete: () => void;
}) {
  const { t, locale } = usePresentation();
  const [modelQuery, setModelQuery] = useState("");
  const [visibleLimit, setVisibleLimit] = useState(INITIAL_MODEL_LIMIT);
  const listId = useId();
  const service = subscriptions.find((item) => item.id === page)!;
  const Icon = service.icon;
  const isKeySub = usesKey(page);

  const detail = useQuery({
    queryKey: ["subscription-account-detail", page, id],
    queryFn: () => api.subscriptionAccountDetail(page, id),
    networkMode: "always",
    gcTime: 0,
  });

  const models: ModelRow[] = useMemo(
    () => detail.data?.modelDetails ?? [],
    [detail.data],
  );
  const updated = detail.data?.updatedAt ? Date.parse(detail.data.updatedAt) : Number.NaN;
  const displayLabel = isKeySub
    ? maskAccountLabel(sourceKeyLabel(detail.data?.keyMask || fallbackLabel, livestream), livestream)
    : maskAccountLabel(detail.data?.label || fallbackLabel, livestream);
  const plan = usage?.plan?.trim() || "";
  const authKind = detail.data?.authKind ?? (isKeySub ? "api-key" : page === "meta" || page === "copilot" ? "device" : "oauth");
  const isReauth = needsReauth || detail.data?.needsReauthorization === true;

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

  function copyModelId(modelId: string) {
    void Clipboard.SetText(modelId).then(
      () => {
        playUiSound("copy");
        addSilentToast({ title: t("已复制模型 ID"), type: "success" });
      },
      () => addSilentToast({ title: t("复制失败，请重试"), type: "error" }),
    );
  }

  return (
    <div className="body-copy detail-layout">
      <aside className="detail-aside">
        <DialogTitle className="flex items-center gap-2.5">
          <span className="inline-flex size-6 shrink-0 items-center justify-center" data-morph-modal-icon="" aria-hidden>
            <Icon size={24} />
          </span>
          <span
            data-morph-modal-title=""
            className={isKeySub ? "inline-block min-w-0 max-w-full font-mono wrap-anywhere" : "inline-block min-w-0 max-w-full wrap-anywhere"}
          >
            {displayLabel}
          </span>
        </DialogTitle>
        <ScrollArea className="w-auto -me-3.5 min-h-0 flex-1" overscrollContain scrollFade scrollbarGutter>
          <div className="flex flex-col gap-5">
            <dl className="detail-meta-grid">
              <div className="min-w-0">
                <dt className="caption soft">{t("服务")}</dt>
                <dd className="mt-0.5 wrap-anywhere">
                  {service.label}{plan ? ` · ${t(plan)}` : ""}
                </dd>
              </div>
              <div className="min-w-0">
                <dt className="caption soft">{t("接入方式")}</dt>
                <dd className="mt-0.5">{t(authKindLabels[authKind] ?? authKind)}</dd>
              </div>
              <div className="min-w-0">
                <dt className="caption soft">{t("状态")}</dt>
                <dd className={isReauth ? "mt-0.5 text-destructive-foreground" : "mt-0.5"}>
                  {isReauth ? t("需要重新授权") : t("正常")}
                </dd>
              </div>
              {Number.isFinite(updated) && (
                <div className="min-w-0">
                  <dt className="caption soft">{t("最近更新")}</dt>
                  <dd className="mt-0.5">
                    <time dateTime={detail.data?.updatedAt}>
                      {new Intl.DateTimeFormat(locale, {
                        dateStyle: "short",
                        timeStyle: "short",
                      }).format(updated)}
                    </time>
                  </dd>
                </div>
              )}
            </dl>
            {showUsage && usageEnabled ? (
              <div className="detail-usage">
                <UsageBars
                  failed={usageFailed}
                  loading={usageLoading}
                  usage={usage}
                  options={usageOptions}
                />
              </div>
            ) : null}
          </div>
        </ScrollArea>
        <div className="mt-auto flex flex-wrap items-center gap-2 pt-2">
          {isReauth && onReauthorize ? (
            <Button size="sm" disabled={loginActive} onClick={onReauthorize}>
              {t("重新授权")}
            </Button>
          ) : (
            <RefreshButton size="sm" variant="outline" refreshing={refreshing} failed={refreshFailed} onClick={onRefresh}>
              {t("刷新")}
            </RefreshButton>
          )}
          <Button size="sm" variant="ghost" data-sound="none" className="text-destructive-foreground" onClick={onDelete}>
            <Trash size={14} trigger="auto" />
            {t("删除")}
          </Button>
        </div>
      </aside>

      <section className="flex min-h-0 min-w-0 flex-1 flex-col">
        <div className="flex min-h-7 shrink-0 flex-wrap items-center gap-3 pe-10">
          <div className="flex items-baseline gap-2">
            <h3 className="card-title">{t("模型")}</h3>
            <span className="caption soft tabular-nums">
              {trimmedQuery
                ? t("{matched} / {total}", { matched: filteredModels.length, total: models.length })
                : models.length === 1 ? t("1 个模型") : t("{count} 个模型", { count: models.length })}
            </span>
          </div>
          {searchable && (
            <div className="relative ml-auto min-w-0 max-w-64 flex-1">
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
            <ReadStatus retry={() => void detail.refetch()}>{errorText(detail.error, locale)}</ReadStatus>
          ) : detail.isPending && !detail.data ? (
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
                <EmptyTitle className="soft">{t("暂无可用模型")}</EmptyTitle>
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
                aria-label={t("可用模型")}
                className="focus-outline grid grid-cols-1 gap-2.5 sm:grid-cols-2"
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
                          <span className="caption soft font-mono wrap-anywhere">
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
