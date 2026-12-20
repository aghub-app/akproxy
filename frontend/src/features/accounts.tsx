import { ArrowsClockwiseIcon, DotsThreeIcon, TrashIcon } from "@phosphor-icons/react";
import { Browser, Clipboard, Events } from "@wailsio/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { motion } from "motion/react";
import { type FC, type ReactNode, useEffect, useRef, useState } from "react";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogPopup,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardAction, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogPopup, DialogTitle } from "@/components/ui/dialog";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "@/components/ui/menu";
import { Progress, ProgressIndicator, ProgressTrack } from "@/components/ui/progress";
import { toastManager } from "@/components/ui/toast";
import { ProviderEmpty } from "@/features/provider-empty";
import { windowPace } from "@/features/usage-pace";
import { api, errorText, type Account, type AccountUsage, type AppPrefs, type UsageWindow } from "@/lib/desktop";
import { localizeErrorMessage, translate, type Locale } from "@/lib/i18n";
import { maskAccountLabel } from "@/lib/livestream";
import { usePresentation } from "@/presentation";
import { useUIMotion } from "@/lib/ui-motion";

const windowLabel: Record<UsageWindow["kind"], string> = {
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
  rolling: "滚动窗口",
};

const sessionLimitProviders = new Set(["codex", "claude", "xai", "devin", "antigravity", "kimi", "kimi-ai", "kimi.ai", "meta"]);

const deviceLoginConfig: Record<string, { event: string; title: string }> = {
  meta: { event: "login:meta-code", title: "授权 Meta 账号" },
  copilot: { event: "login:copilot-code", title: "授权 GitHub Copilot 账号" },
};

export type UsageOptions = Pick<AppPrefs, "usagePercentMode" | "usageResetMode" | "usageShowExtra" | "usageShowResets" | "usageAlwaysShowPacing">;

export const defaultUsageOptions: UsageOptions = {
  usagePercentMode: "left",
  usageResetMode: "countdown",
  usageShowExtra: true,
  usageShowResets: true,
  usageAlwaysShowPacing: false,
};

function resetLabel(value: string, mode: string, locale: Locale) {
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

function extraLabel(extra: NonNullable<AccountUsage["extra"]>, locale: Locale) {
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
      return <p className="px-4 pb-4 text-muted-foreground text-xs">{t("正在读取额度…")}</p>;
    }
    if (failed) {
      return <p className="px-4 pb-4 text-muted-foreground text-xs">{t("额度暂时读不到")}</p>;
    }
    return null;
  }
  if (usage.error && !(usage.windows && usage.windows.length > 0) && !usage.extra && usage.resetCredits == null) {
    return <p className="px-4 pb-4 text-muted-foreground text-xs">{localizeErrorMessage(usage.error, locale)}</p>;
  }
  return (
    <div className="flex flex-1 flex-col gap-4 px-4 pb-4">
      {usage.error ? <p className="text-xs text-muted-foreground">{localizeErrorMessage(usage.error, locale)}</p> : null}
      {!usage.error && !usage.windows?.length ? (
        <p className="text-sm text-muted-foreground">{usage.plan === "免费版" ? t("没有 5 小时和每周额度。") : t("暂无额度窗口")}</p>
      ) : null}
      {(usage.windows ?? []).map((window) => {
        const pace = windowPace(window, options.usageAlwaysShowPacing, Date.now(), locale);
        const label = window.kind === "rolling" && window.durationSeconds > 0
          ? window.durationSeconds % 3600 === 0
            ? t("{count} 小时滚动窗口", { count: window.durationSeconds / 3600 })
            : t("{count} 分钟滚动窗口", { count: Math.round(window.durationSeconds / 60) })
          : t(windowLabel[window.kind] ?? window.kind);
        return (
          <div className="flex flex-col gap-2" key={window.kind}>
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-medium">{label}</span>
              {pace.label ? <span className={`text-right text-xs ${pace.tone === "danger" ? "text-red-600 dark:text-red-400" : "text-muted-foreground"}`}>{pace.label}</span> : null}
            </div>
            <Progress aria-label={t("{label}额度", { label })} value={options.usagePercentMode === "used" ? window.used : 100 - window.used}>
              <ProgressTrack className="relative">
                <ProgressIndicator className={pace.tone === "danger" ? "bg-red-500" : pace.tone === "warning" ? "bg-amber-500" : "bg-blue-500"} />
                {pace.tick != null && (options.usageAlwaysShowPacing || pace.tone !== "normal") ? (
                  <span aria-hidden="true" className="absolute inset-y-0 w-0.5 bg-foreground/70" style={{ left: `${options.usagePercentMode === "used" ? pace.tick : 100 - pace.tick}%` }} />
                ) : null}
              </ProgressTrack>
            </Progress>
            <div className="flex items-center justify-between gap-2 text-xs tabular-nums">
              <span>{Math.round(options.usagePercentMode === "used" ? window.used : 100 - window.used)}% {options.usagePercentMode === "used" ? t("已用") : t("剩余")}</span>
              {window.resetsAt ? <span className="text-right text-muted-foreground">{resetLabel(window.resetsAt, options.usageResetMode, locale)}</span> : null}
            </div>
          </div>
        );
      })}
      {options.usageShowExtra && usage.extra ? (
        <div className="flex items-center justify-between gap-2 text-sm">
          <span>{usage.extra.kind === "cap" || usage.extra.kind === "disabled" ? t("按量付费") : t("额外额度")}</span>
          <span className="text-right tabular-nums text-muted-foreground">{extraLabel(usage.extra, locale)}</span>
        </div>
      ) : null}
      {options.usageShowResets && usage.resetCredits != null ? (
        <div className="flex items-center justify-between gap-2 text-sm">
          <span>{t("额度重置次数")}</span>
          <span className="tabular-nums text-muted-foreground">{t("{count} 次可用", { count: usage.resetCredits })}</span>
        </div>
      ) : null}
    </div>
  );
};

export const Badge: FC<{ children: ReactNode }> = ({ children }) => (
  <span className="shrink-0 whitespace-nowrap rounded-sm bg-muted px-1.5 py-0.5 text-muted-foreground text-xs leading-none">
    {children}
  </span>
);

export const AccountsPanel: FC<{
  page: string;
  logins: { id: string; label: string }[];
  filledExtra?: ReactNode;
}> = ({ page, logins, filledExtra }) => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const [pendingDelete, setPendingDelete] = useState<Account | null>(null);
  const [deviceCode, setDeviceCode] = useState<{ code: string; url: string } | null>(null);
  const [deviceCopied, setDeviceCopied] = useState<boolean | null>(null);
  const deviceLoginRef = useRef(false);
  const deviceLogin = deviceLoginConfig[page];

  useEffect(() => () => {
    if (deviceLoginRef.current) void api.cancelLogin();
  }, []);

  useEffect(() => {
    if (!deviceLogin) return;
    return Events.On(deviceLogin.event, (event) => {
      const code = event.data as { code: string; url: string };
      setDeviceCode(code);
      setDeviceCopied(null);
      void Clipboard.SetText(code.code).then(
        () => { setDeviceCopied(true); toastManager.add({ title: t("验证码已复制"), type: "success" }); },
        () => { setDeviceCopied(false); toastManager.add({ title: t("自动复制失败，请手动复制"), type: "error" }); },
      );
    });
  }, [deviceLogin, t]);
  const status = useQuery({ queryKey: ["status"], queryFn: api.status, refetchInterval: 2000 });
  const loginActive = status.data?.loginActive ?? false;
  const prefs = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const usageEnabled = prefs.data?.prefs.usageEnabled ?? false;
  const livestream = prefs.data?.prefs.livestream === true;
  const usageOptions = prefs.data?.prefs ?? defaultUsageOptions;
  const accounts = useQuery({
    queryKey: ["accounts", page],
    queryFn: ({ signal }) => api.accounts(page, signal),
    staleTime: 60_000,
    refetchOnMount: false,
    refetchInterval: status.data?.running ? 5000 : false,
  });
  const previousAccountIds = useRef<Set<string> | null>(null);
  const enteringAccountIds = useRef(new Set<string>());
  const { reduced, transition: accountTransition } = useUIMotion(0.2);
  if (accounts.data) {
    const currentIds = new Set(accounts.data.map((account) => account.id));
    if (previousAccountIds.current) {
      for (const id of currentIds) {
        if (!previousAccountIds.current.has(id)) enteringAccountIds.current.add(id);
      }
    }
    previousAccountIds.current = currentIds;
  }
  const hasSessionLimit = (accounts.data ?? []).some((account) =>
    sessionLimitProviders.has(account.provider),
  );
  const usage = useQuery({
    queryKey: ["account-usage", page],
    queryFn: () => api.accountUsage(page),
    enabled: hasSessionLimit && usageEnabled,
    staleTime: 60_000,
    refetchOnMount: false,
  });
  const usageByID = new Map((usage.data ?? []).map((item) => [item.id, item]));

  const refresh = useMutation({
    mutationFn: () => api.accountUsage(page),
    onSuccess: (data) => {
      client.setQueryData(["account-usage", page], data);
    },
    onError: (error) => toastManager.add({ title: errorText(error), type: "error" }),
  });

  async function login(id: string) {
    if (deviceLogin) deviceLoginRef.current = true;
    try {
      await api.login(id);
      setDeviceCode(null);
      await client.refetchQueries({ queryKey: ["accounts", page] });
      await client.refetchQueries({ queryKey: ["account-usage", page] });
      toastManager.add({ title: t("登录完成"), type: "success" });
    } catch (error) {
      setDeviceCode(null);
      toastManager.add({ title: errorText(error), type: "error" });
    } finally {
      deviceLoginRef.current = false;
    }
  }

  async function reauthorize(id: string) {
    if (deviceLogin) deviceLoginRef.current = true;
    try {
      await api.reauthorizeAccount(id);
      setDeviceCode(null);
      await client.refetchQueries({ queryKey: ["accounts", page] });
      await client.refetchQueries({ queryKey: ["account-usage", page] });
      toastManager.add({ title: t("重新授权完成"), type: "success" });
    } catch (error) {
      setDeviceCode(null);
      toastManager.add({ title: errorText(error, locale), type: "error" });
    } finally {
      deviceLoginRef.current = false;
    }
  }

  const remove = useMutation({
    mutationFn: (id: string) => api.deleteAccount(id),
    onSuccess: async () => {
      setPendingDelete(null);
      await client.invalidateQueries({ queryKey: ["accounts", page] });
      await client.invalidateQueries({ queryKey: ["account-usage", page] });
    },
    onError: (error) => {
      toastManager.add({ title: errorText(error), type: "error" });
    },
  });

  const actions = (
    <>
      {logins.map((item) => (
        <Button
          key={item.id}
          disabled={loginActive}
          onClick={() => void login(item.id)}
        >
          {item.label}
        </Button>
      ))}
      {loginActive ? (
        <Button variant="outline" onClick={() => void api.cancelLogin().catch((error: unknown) => {
          toastManager.add({ title: errorText(error), type: "error" });
        })}>
          {t("取消登录")}
        </Button>
      ) : null}
      {prefs.isError && hasSessionLimit ? (
        <Button variant="outline" onClick={() => void prefs.refetch()}>{t("重试读取用量设置")}</Button>
      ) : null}
      {hasSessionLimit && usageEnabled ? (
        <Button
          variant="outline"
          loading={refresh.isPending}
          onClick={() => refresh.mutate()}
        >
          <ArrowsClockwiseIcon weight="duotone" />
          {t("刷新额度")}
        </Button>
      ) : null}
    </>
  );

  const deviceDialog = (
      <Dialog open={deviceCode !== null} onOpenChange={(open) => {
        if (!open && deviceCode) {
          setDeviceCode(null);
          void api.cancelLogin().catch((error: unknown) => toastManager.add({ title: errorText(error), type: "error" }));
        }
      }}>
        <DialogPopup>
          <DialogHeader>
            <DialogTitle>{t(deviceLogin?.title ?? "")}</DialogTitle>
            <DialogDescription>{deviceCopied === true
              ? t("验证码已复制。打开浏览器后，如需输入验证码，可直接粘贴。")
              : deviceCopied === false ? t("自动复制失败，请手动复制") : t("正在复制验证码…")}</DialogDescription>
          </DialogHeader>
          <div className="px-6 pb-6">
            <code className="block rounded-lg border bg-muted px-4 py-3 text-center text-xl tracking-widest select-all">{deviceCode?.code}</code>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => {
              if (!deviceCode) return;
              void Clipboard.SetText(deviceCode.code).then(
                () => { setDeviceCopied(true); toastManager.add({ title: t("验证码已复制"), type: "success" }); },
                () => toastManager.add({ title: t("复制失败"), type: "error" }),
              );
            }}>{t("复制验证码")}</Button>
            <a href={deviceCode?.url ?? "#"} className={buttonVariants({ variant: "default" })} onClick={(event) => {
              event.preventDefault();
              if (deviceCode) void Browser.OpenURL(deviceCode.url).catch((error: unknown) => toastManager.add({ title: errorText(error), type: "error" }));
            }}>{t("打开浏览器")}</a>
          </DialogFooter>
        </DialogPopup>
      </Dialog>
  );

  if (accounts.isError && !accounts.data) {
    return (
      <div role="alert" className="flex flex-col items-start gap-3">
        <p>{errorText(accounts.error, locale)}</p>
        <Button variant="outline" onClick={() => void accounts.refetch()}>{t("重试")}</Button>
      </div>
    );
  }
  if (!accounts.data) {
    return <p className="text-muted-foreground text-sm">{t("正在读取账号…")}</p>;
  }
  if (accounts.data.length === 0) {
    return <><ProviderEmpty page={page}>{actions}</ProviderEmpty>{deviceDialog}</>;
  }

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap gap-2">{actions}</div>
      <ul className="grid grid-cols-2 items-start gap-3">
        {accounts.data.map((account) => (
            <motion.li
              className="min-w-0"
              key={account.id}
              initial={enteringAccountIds.current.has(account.id) && !document.hidden ? { opacity: 0, transform: reduced ? "none" : "scale(.97)" } : false}
              animate={{ opacity: 1, transform: "none" }}
              transition={accountTransition}
              onAnimationComplete={() => enteringAccountIds.current.delete(account.id)}
            >
              <Card className="h-full">
                <CardHeader className="p-4">
                  <CardTitle className="flex min-w-0 items-center gap-2 text-base leading-snug">
                    <span className="min-w-0 flex-1 truncate">{maskAccountLabel(account.label || account.id, livestream)}</span>
                    {usageByID.get(account.id)?.plan ? (
                      <Badge>{t(usageByID.get(account.id)?.plan ?? "")}</Badge>
                    ) : null}
                  </CardTitle>
                  <CardAction>
                    <Menu>
                      <MenuTrigger
                        aria-label={t("更多")}
                        className={buttonVariants({ variant: "ghost", size: "icon-sm" })}
                      >
                        <DotsThreeIcon weight="bold" />
                      </MenuTrigger>
                      <MenuPopup align="end">
                        <MenuItem
                          variant="destructive"
                          onClick={() => setPendingDelete(account)}
                        >
                          <TrashIcon weight="duotone" />
                          {t("删除")}
                        </MenuItem>
                      </MenuPopup>
                    </Menu>
                  </CardAction>
                </CardHeader>
                {account.needsReauthorization ? (
                  <div className="flex flex-col items-start gap-2 px-4 pb-4">
                    <p className="text-sm text-red-600 dark:text-red-400" role="alert">{t("账号需要重新授权")}</p>
                    <Button size="sm" disabled={loginActive} onClick={() => void reauthorize(account.id)}>
                      {t("重新授权")}
                    </Button>
                  </div>
                ) : null}
                {sessionLimitProviders.has(account.provider) ? (
                  <UsageBars
                    failed={usage.isError}
                    loading={usage.isLoading}
                    usage={usageByID.get(account.id)}
                    options={usageOptions}
                  />
                ) : null}
              </Card>
            </motion.li>
          ))}
        </ul>
      {filledExtra}
      {deviceDialog}
      <AlertDialog
        open={pendingDelete !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingDelete(null);
          }
        }}
      >
        <AlertDialogPopup>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("删除这个账号？")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("{account} 会从账号目录移除。正在运行的服务也不再使用它。", { account: maskAccountLabel(pendingDelete?.label || pendingDelete?.id || "", livestream) })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogClose render={<Button variant="outline" />}>{t("取消")}</AlertDialogClose>
            <Button
              variant="destructive"
              loading={remove.isPending}
              onClick={() => {
                if (pendingDelete) {
                  remove.mutate(pendingDelete.id);
                }
              }}
            >
              <TrashIcon weight="duotone" />
              {t("删除")}
            </Button>
          </AlertDialogFooter>
        </AlertDialogPopup>
      </AlertDialog>
    </section>
  );
};
