import { Play, RotateCw, Stop } from "kubai-icons-react/duotone";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Events } from "@wailsio/runtime";
import { type FC, useEffect, useLayoutEffect, useRef } from "react";
import appIcon from "@/assets/images/appicon.png";
import { ErrorMessage } from "@/components/error-message";
import { RefreshButton } from "@/components/refresh-button";
import { Button } from "@/components/ui/button";
import { Progress, ProgressIndicator, ProgressTrack } from "@/components/ui/progress";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import {
  defaultUsageOptions,
  extraLabel,
  resetLabel,
  windowLabel,
} from "@/features/usage";
import { windowPace } from "@/features/usage-pace";
import { api, type Status, type SubscriptionUsageEntry } from "@/lib/desktop";
import { formatAppError } from "@/lib/errors";
import { planLabel, translatedLabel } from "@/lib/i18n";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { subscriptions, usesKey } from "@/lib/providers";
import { playUiSound } from "@/lib/ui-sounds";
import { usePresentation } from "@/presentation";

const actionLabel = { start: "启动", stop: "停止", restart: "重启" } as const;

const serviceByID = new Map<string, (typeof subscriptions)[number]>(
  subscriptions.map((item) => [item.id, item]),
);

function displayListenAddress(address: string): string {
  return address.replace(/^https?:\/\//i, "").replace(/\/$/, "");
}

export const TrayPopover: FC = () => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();

  const headerRef = useRef<HTMLElement>(null);
  const sectionHeadRef = useRef<HTMLDivElement>(null);
  const bodyContentRef = useRef<HTMLDivElement>(null);
  const footerRef = useRef<HTMLElement>(null);

  const status = useQuery({
    queryKey: ["status"],
    queryFn: api.status,
  });
  const prefs = useQuery({
    queryKey: ["update-prefs"],
    queryFn: api.updatePrefStatus,
  });

  const usageEnabled = prefs.data?.prefs.usageEnabled ?? true;
  const livestream = prefs.data?.prefs.livestream ?? false;
  const usageOptions = prefs.data?.prefs ?? defaultUsageOptions;

  const usage = useQuery({
    queryKey: ["tray-usage"],
    queryFn: api.allSubscriptionUsage,
    enabled: usageEnabled,
    staleTime: 60_000,
    refetchOnMount: false,
  });

  const control = useMutation({
    mutationFn: async (action: Status["action"]) => {
      if (action === "stop") {
        await api.stop();
        return;
      }
      if (action === "restart") {
        await api.restart();
        return;
      }
      await api.start();
    },
    onSuccess: async (_data, action) => {
      playUiSound(action === "stop" ? "power-off" : "power-on");
      await client.invalidateQueries({ queryKey: ["status"] });
    },
  });

  useLayoutEffect(() => {
    document.documentElement.classList.add("tray-mode");
    return () => {
      document.documentElement.classList.remove("tray-mode");
    };
  }, []);

  useEffect(() => {
    const offShown = Events.On("tray:shown", () => {
      void status.refetch();
      void prefs.refetch();
      if (usageEnabled) {
        void usage.refetch();
      }
    });
    return () => offShown();
  }, [status, prefs, usage, usageEnabled]);

  useLayoutEffect(() => {
    const measure = () => {
      const total =
        (headerRef.current?.offsetHeight ?? 0) +
        (sectionHeadRef.current?.offsetHeight ?? 0) +
        (bodyContentRef.current?.offsetHeight ?? 0) +
        (footerRef.current?.offsetHeight ?? 0);
      if (total > 0) {
        void api.resizeTrayWindow(Math.ceil(total));
      }
    };
    measure();
    const ro = new ResizeObserver(measure);
    if (headerRef.current) ro.observe(headerRef.current);
    if (sectionHeadRef.current) ro.observe(sectionHeadRef.current);
    if (bodyContentRef.current) ro.observe(bodyContentRef.current);
    if (footerRef.current) ro.observe(footerRef.current);
    return () => ro.disconnect();
  }, [usageEnabled, usage.data, usage.isPending, usage.isError, status.data]);

  const current = status.data;
  const action: Status["action"] = current?.action ?? "start";
  const running = current?.running === true;
  const formattedError = current && (current.errorDetail || current.error)
    ? formatAppError(current.errorDetail ?? current.error, locale)
    : null;
  const subtitle = formattedError
    ? formattedError.title
    : running
      ? displayListenAddress(current?.address ?? "") || t("运行中")
      : t("已停止");

  const entries: SubscriptionUsageEntry[] = usageEnabled ? (usage.data ?? []) : [];

  return (
    <div className="tray-shell">
      <header ref={headerRef} className="tray-header">
        <div className="flex min-w-0 flex-1 items-center gap-2.5">
          <img src={appIcon} alt="" aria-hidden draggable={false} className="size-6 shrink-0" />
          <div className="min-w-0 flex-1">
            <div className="brand-wordmark truncate">akproxy</div>
            <div
              className={
                formattedError
                  ? "caption mt-0.5 truncate text-destructive-foreground"
                  : "caption soft mt-0.5 truncate tabular-nums"
              }
            >
              {subtitle}
            </div>
          </div>
        </div>
        <Button
          variant={action === "stop" ? "outline" : "default"}
          size="sm"
          data-sound="none"
          loading={control.isPending}
          onClick={() => control.mutate(action)}
        >
          {action === "stop" ? <Stop size={14} trigger="auto" /> : null}
          {action === "start" ? <Play size={14} trigger="auto" /> : null}
          {action === "restart" ? <RotateCw size={14} trigger="auto" /> : null}
          {t(actionLabel[action])}
        </Button>
      </header>

      <div ref={sectionHeadRef} className="tray-section-head">
        <span className="caption soft">{t("订阅用量")}</span>
        {usageEnabled ? (
          <RefreshButton
            variant="ghost"
            size="icon-sm"
            aria-label={t("刷新额度")}
            refreshing={usage.isFetching}
            failed={usage.isError}
            onClick={() => void usage.refetch()}
          />
        ) : null}
      </div>

      <ScrollArea className="min-h-0 flex-1" overscrollContain scrollFade>
        <div ref={bodyContentRef} className="tray-body">
          {!usageEnabled ? (
            <p className="tray-empty caption soft">{t("已在设置中关闭额度显示")}</p>
          ) : usage.isPending && !usage.data ? (
            <div className="tray-usage-list" aria-busy="true" aria-label={t("正在读取额度…")}>
              {[0, 1].map((idx) => (
                <div className="tray-account" key={idx}>
                  <div className="flex items-center gap-2">
                    <Skeleton className="size-5 rounded-md" />
                    <Skeleton className="h-3.5 w-28" />
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <div className="flex items-center justify-between gap-2">
                      <Skeleton className="h-3 w-12" />
                      <Skeleton className="h-3 w-20" />
                    </div>
                    <Skeleton className="h-1.5 w-full rounded-full" />
                  </div>
                </div>
              ))}
            </div>
          ) : usage.isError && !usage.data ? (
            <div className="tray-empty">
              <p className="caption soft">{t("额度暂时读不到")}</p>
              <Button variant="outline" size="sm" onClick={() => void usage.refetch()}>
                {t("重试")}
              </Button>
            </div>
          ) : entries.length === 0 ? (
            <p className="tray-empty caption soft">{t("尚未接入订阅")}</p>
          ) : (
            <ul className="tray-usage-list" aria-label={t("订阅用量")}>
              {entries.map((entry) => {
                const service = serviceByID.get(entry.service);
                const Icon = service?.icon;
                const keySub = usesKey(entry.service);
                const rawLabel = entry.label || entry.usage.id;
                const displayLabel = keySub
                  ? maskAccountLabel(sourceKeyLabel(rawLabel, livestream), livestream)
                  : maskAccountLabel(rawLabel, livestream);
                const plan = entry.usage.plan?.trim() || "";
                const windows = entry.usage.windows ?? [];

                return (
                  <li className="tray-account" key={`${entry.service}:${entry.usage.id}`}>
                    <div className="tray-account-head">
                      {Icon ? (
                        <span aria-hidden className="tray-service-icon">
                          <Icon size={15} />
                        </span>
                      ) : null}
                      <span className="field-label min-w-0 truncate">
                        {entry.name}
                      </span>
                      {displayLabel && displayLabel !== entry.name ? (
                        <span
                          className={
                            keySub
                              ? "caption soft min-w-0 flex-1 truncate font-mono"
                              : "caption soft min-w-0 flex-1 truncate"
                          }
                        >
                          {displayLabel}
                        </span>
                      ) : (
                        <span className="flex-1" />
                      )}
                      {plan ? (
                        <span className="caption soft shrink-0">{planLabel(plan, t)}</span>
                      ) : null}
                    </div>

                    <div className="tray-windows">
                      {entry.usage.errorDetail || entry.usage.error ? (
                        <ErrorMessage
                          error={entry.usage.errorDetail ?? entry.usage.error}
                          locale={locale}
                          variant="compact"
                          titleClassName="caption soft"
                        />
                      ) : null}
                      {!entry.usage.errorDetail && !entry.usage.error && windows.length === 0 ? (
                        <p className="caption soft">
                          {entry.usage.plan === "免费版"
                            ? t("没有 5 小时和每周额度。")
                            : t("暂无额度窗口")}
                        </p>
                      ) : null}
                      {windows.map((window) => {
                        const pace = windowPace(window, false, Date.now(), locale);
                        const label =
                          window.kind === "rolling" && window.durationSeconds > 0
                            ? window.durationSeconds % 3600 === 0
                              ? t("{count} 小时滚动窗口", { count: window.durationSeconds / 3600 })
                              : t("{count} 分钟滚动窗口", { count: Math.round(window.durationSeconds / 60) })
                            : translatedLabel(windowLabel, window.kind, t);
                        const pct = Math.round(
                          usageOptions.usagePercentMode === "used"
                            ? window.used
                            : 100 - window.used,
                        );
                        const pctText = `${pct}% ${usageOptions.usagePercentMode === "used" ? t("已用") : t("剩余")}`;
                        const resetText = window.resetsAt
                          ? resetLabel(window.resetsAt, usageOptions.usageResetMode, locale)
                          : "";

                        return (
                          <div className="flex flex-col gap-1.5" key={window.kind}>
                            <div className="flex items-baseline justify-between gap-2">
                              <span className="caption shrink-0">{label}</span>
                              <span className="caption soft min-w-0 truncate tabular-nums">
                                <span className="text-foreground">{pctText}</span>
                                {resetText ? ` · ${resetText}` : ""}
                              </span>
                            </div>
                            <Progress
                              aria-label={t("{label}额度", { label })}
                              value={
                                usageOptions.usagePercentMode === "used"
                                  ? window.used
                                  : 100 - window.used
                              }
                            >
                              <ProgressTrack className="relative">
                                <ProgressIndicator
                                  className={
                                    pace.tone === "danger"
                                      ? "bg-destructive"
                                      : pace.tone === "warning"
                                        ? "bg-warning"
                                        : "bg-info"
                                  }
                                />
                              </ProgressTrack>
                            </Progress>
                          </div>
                        );
                      })}
                      {entry.usage.extra ? (
                        <div className="flex items-baseline justify-between gap-2 caption soft tabular-nums">
                          <span>
                            {entry.usage.extra.kind === "cap" || entry.usage.extra.kind === "disabled"
                              ? t("按量付费")
                              : t("额外额度")}
                          </span>
                          <span>{extraLabel(entry.usage.extra, locale)}</span>
                        </div>
                      ) : null}
                      {entry.usage.resetCredits != null ? (
                        <div className="flex items-baseline justify-between gap-2 caption soft tabular-nums">
                          <span>{t("额度重置次数")}</span>
                          <span>{t("{count} 次可用", { count: entry.usage.resetCredits })}</span>
                        </div>
                      ) : null}
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </ScrollArea>

      <footer ref={footerRef} className="tray-footer">
        <Button variant="ghost" size="sm" onClick={() => void api.showMainWindow()}>
          {t("打开主窗口")}
        </Button>
        <Button
          variant="ghost"
          size="sm"
          className="text-muted-foreground hover:text-destructive-foreground"
          onClick={() => void api.quitApp()}
        >
          {t("退出")}
        </Button>
      </footer>
    </div>
  );
};
