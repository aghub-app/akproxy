import type { FC } from "react";
import { ErrorMessage } from "@/components/error-message";
import { Progress, ProgressIndicator, ProgressTrack } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { windowPace } from "@/features/usage-pace";
import type { AccountUsage, AppPrefs, UsageWindow } from "@/lib/desktop";
import { translate, translatedLabel, type Locale, type TranslationKey } from "@/lib/i18n";
import { usePresentation } from "@/presentation";

export const windowLabel: Record<UsageWindow["kind"], TranslationKey> = {
  "5h": "5 小时",
  daily: "每日",
  weekly: "每周",
  monthly: "每月",
  weekly_opus: "每周 Opus",
  weekly_sonnet: "每周 Sonnet",
  gemini_5h: "5 小时",
  gemini_weekly: "每周",
  claude_5h: "Claude 5 小时",
  claude_weekly: "Claude 每周",
  copilot_premium: "高级请求",
  copilot_chat: "Chat",
  copilot_completions: "代码补全",
  rolling: "滚动窗口",
};

export type UsageOptions = Pick<AppPrefs, "usagePercentMode" | "usageResetMode">;

export const defaultUsageOptions: UsageOptions = {
  usagePercentMode: "left",
  usageResetMode: "countdown",
};

export function resetLabel(value: string, mode: string, locale: Locale) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return "";
  }
  if (mode === "countdown") {
    const minutes = Math.max(0, Math.ceil((date.getTime() - Date.now()) / 60_000));
    if (minutes === 0) return translate("即将重置", locale);
    const days = Math.floor(minutes / 1440);
    const hours = Math.floor((minutes % 1440) / 60);
    const rest = minutes % 60;
    const duration = [
      days ? translate("{count} 天", locale, { count: days }) : "",
      hours ? translate("{count} 小时", locale, { count: hours }) : "",
      !days && rest ? translate("{count} 分钟", locale, { count: rest }) : "",
    ].filter(Boolean).join(" ");
    return translate("约 {duration}后重置", locale, { duration });
  }
  const sameDay = date.toDateString() === new Date().toDateString();
  const time = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit" }).format(date);
  if (sameDay) {
    return translate("{time} 重置", locale, { time });
  }
  const day = new Intl.DateTimeFormat(locale, { month: "numeric", day: "numeric" }).format(date);
  return translate("{day} {time} 重置", locale, { day, time });
}

export function extraLabel(extra: NonNullable<AccountUsage["extra"]>, locale: Locale) {
  if (extra.kind === "disabled") return translate("未启用", locale);
  const amount = extra.currency === "credits"
    ? translate("{amount} 积分", locale, { amount: extra.amount.toLocaleString(locale, { maximumFractionDigits: 1 }) })
    : `${extra.currency === "USD" ? "$" : `${extra.currency} `}${extra.amount.toLocaleString(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
  if (extra.kind === "cap") return translate("{amount} 上限", locale, { amount });
  return translate(extra.kind === "used" ? "{amount} 已用" : "{amount} 余额", locale, { amount });
}

export const UsageBars: FC<{ usage?: AccountUsage; loading: boolean; failed: boolean; options: UsageOptions }> = ({
  usage,
  loading,
  failed,
  options,
}) => {
  const { t, locale } = usePresentation();
  if (!usage) {
    if (loading) {
      return (
        <div
          className="flex flex-1 flex-col gap-4 card-body"
          aria-busy="true"
          aria-label={t("正在读取额度…")}
        >
          {[0, 1].map((index) => (
            <div className="flex flex-col gap-2" key={index}>
              <div className="flex items-center justify-between gap-2">
                <Skeleton className="h-3.5 w-16" />
                <Skeleton className="h-3 w-12" />
              </div>
              <Skeleton className="h-1.5 w-full rounded-full" />
              <div className="flex items-center justify-between gap-2">
                <Skeleton className="h-3 w-14" />
                <Skeleton className="h-3 w-20" />
              </div>
            </div>
          ))}
        </div>
      );
    }
    if (failed) {
      return <p className="card-body text-muted-foreground text-xs">{t("额度暂时读不到")}</p>;
    }
    return null;
  }
  const usageError = usage.errorDetail ?? (usage.error || null);
  if (usageError && !(usage.windows && usage.windows.length > 0) && !usage.extra && usage.resetCredits == null) {
    return <ErrorMessage error={usageError} locale={locale} variant="compact" className="card-body" />;
  }
  return (
    <div className="flex flex-1 flex-col gap-4 card-body">
      {usageError ? <ErrorMessage error={usageError} locale={locale} variant="compact" /> : null}
      {!usageError && !usage.windows?.length ? (
        <p className="text-xs text-muted-foreground">{usage.plan === "免费版" ? t("没有 5 小时和每周额度。") : t("暂无额度窗口")}</p>
      ) : null}
      {(usage.windows ?? []).map((window) => {
        const pace = windowPace(window, false, Date.now(), locale);
        const label = window.kind === "rolling" && window.durationSeconds > 0
          ? window.durationSeconds % 3600 === 0
            ? t("{count} 小时滚动窗口", { count: window.durationSeconds / 3600 })
            : t("{count} 分钟滚动窗口", { count: Math.round(window.durationSeconds / 60) })
          : translatedLabel(windowLabel, window.kind, t);
        if (window.displayOnly) return (
          <div key={window.kind} className="flex flex-wrap items-baseline justify-between gap-2">
            <span className="field-label">{label}</span>
            <span className="wrap-anywhere tabular-nums">{window.display}</span>
            {window.resetsAt && <span className="text-xs text-muted-foreground">{resetLabel(window.resetsAt, options.usageResetMode, locale)}</span>}
          </div>
        );
        return (
          <div className="flex flex-col gap-2" key={window.kind}>
            <div className="flex items-baseline justify-between gap-2">
              <span className="field-label shrink-0">{label}</span>
              {pace.label ? <span className={`text-right text-xs ${pace.tone === "danger" ? "text-destructive-foreground" : "text-muted-foreground"}`}>{pace.label}</span> : null}
            </div>
            <Progress aria-label={t("{label}额度", { label })} value={Math.max(0, Math.min(100, options.usagePercentMode === "used" ? window.used : 100 - window.used))}>
              <ProgressTrack className="relative">
                <ProgressIndicator className={pace.tone === "danger" ? "bg-destructive" : pace.tone === "warning" ? "bg-warning" : "bg-info"} />
                {pace.tick != null && pace.tone !== "normal" ? (
                  <span aria-hidden="true" className="absolute inset-y-0 w-0.5 bg-foreground/70" style={{ left: `${options.usagePercentMode === "used" ? pace.tick : 100 - pace.tick}%` }} />
                ) : null}
              </ProgressTrack>
            </Progress>
            <div className="flex items-baseline justify-between gap-2 text-xs tabular-nums">
              <span>{window.display || <>{Math.round(options.usagePercentMode === "used" ? window.used : Math.max(0, 100 - window.used))}% {options.usagePercentMode === "used" ? t("已用") : t("剩余")}</>}</span>
              {window.resetsAt ? <span className="text-right text-muted-foreground">{resetLabel(window.resetsAt, options.usageResetMode, locale)}</span> : null}
            </div>
          </div>
        );
      })}
      {(usage.extra || usage.resetCredits != null) ? (
        <div className="mt-auto flex flex-col gap-2">
          {usage.extra ? (
            <div className="flex items-baseline justify-between gap-2 text-sm">
              <span>{usage.extra.kind === "cap" || usage.extra.kind === "disabled" ? t("按量付费") : t("额外额度")}</span>
              <span className="text-right tabular-nums text-muted-foreground">{extraLabel(usage.extra, locale)}</span>
            </div>
          ) : null}
          {usage.resetCredits != null ? (
            <div className="flex items-baseline justify-between gap-2 text-sm">
              <span>{t("额度重置次数")}</span>
              <span className="tabular-nums text-muted-foreground">{t("{count} 次可用", { count: usage.resetCredits })}</span>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
};
