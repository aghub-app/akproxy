import { MoreHorizontal, Trash } from "kubai-icons-react/duotone";
import { Browser, Clipboard, Events } from "@wailsio/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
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
import { Skeleton } from "@/components/ui/skeleton";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import { useNavigate } from "react-router";
import { useDirectory } from "@/app/directory";
import { ReadStatus } from "@/components/page";
import { RefreshButton } from "@/components/refresh-button";
import { SubscriptionAddPage, SubscriptionHeader } from "@/features/subscriptions";
import { subscriptions, type KeySubscription, type SubscriptionID } from "@/lib/providers";
import { windowPace } from "@/features/usage-pace";
import { api, errorText, type Account, type AccountUsage, type AppPrefs, type UsageWindow } from "@/lib/desktop";
import { localizeErrorMessage, translate, type Locale } from "@/lib/i18n";
import { maskAccountLabel } from "@/lib/livestream";
import { cn } from "@/lib/utils";
import { usePresentation } from "@/presentation";
import { playUiSound } from "@/lib/ui-sounds";

export const windowLabel: Record<UsageWindow["kind"], string> = {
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

export const sessionLimitProviders = new Set(["codex", "claude", "xai", "devin", "antigravity", "kimi", "kimi-ai", "kimi.ai", "meta", "copilot"]);

export const deviceLoginConfig: Record<string, { event: string; title: string }> = {
  meta: { event: "login:meta-code", title: "授权 Meta 账号" },
  copilot: { event: "login:copilot-code", title: "授权 GitHub Copilot 账号" },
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
  if (usage.error && !(usage.windows && usage.windows.length > 0) && !usage.extra && usage.resetCredits == null) {
    return <p className="card-body text-muted-foreground text-xs">{localizeErrorMessage(usage.error, locale)}</p>;
  }
  return (
    <div className="flex flex-1 flex-col gap-4 card-body">
      {usage.error ? <p className="text-xs text-muted-foreground">{localizeErrorMessage(usage.error, locale)}</p> : null}
      {!usage.error && !usage.windows?.length ? (
        <p className="text-xs text-muted-foreground">{usage.plan === "免费版" ? t("没有 5 小时和每周额度。") : t("暂无额度窗口")}</p>
      ) : null}
      {(usage.windows ?? []).map((window) => {
        const pace = windowPace(window, false, Date.now(), locale);
        const label = window.kind === "rolling" && window.durationSeconds > 0
          ? window.durationSeconds % 3600 === 0
            ? t("{count} 小时滚动窗口", { count: window.durationSeconds / 3600 })
            : t("{count} 分钟滚动窗口", { count: Math.round(window.durationSeconds / 60) })
          : t(windowLabel[window.kind] ?? window.kind);
        return (
          <div className="flex flex-col gap-2" key={window.kind}>
            <div className="flex items-baseline justify-between gap-2">
              <span className="field-label shrink-0">{label}</span>
              {pace.label ? <span className={`text-right text-xs ${pace.tone === "danger" ? "text-destructive-foreground" : "text-muted-foreground"}`}>{pace.label}</span> : null}
            </div>
            <Progress aria-label={t("{label}额度", { label })} value={options.usagePercentMode === "used" ? window.used : 100 - window.used}>
              <ProgressTrack className="relative">
                <ProgressIndicator className={pace.tone === "danger" ? "bg-destructive" : pace.tone === "warning" ? "bg-warning" : "bg-info"} />
                {pace.tick != null && pace.tone !== "normal" ? (
                  <span aria-hidden="true" className="absolute inset-y-0 w-0.5 bg-foreground/70" style={{ left: `${options.usagePercentMode === "used" ? pace.tick : 100 - pace.tick}%` }} />
                ) : null}
              </ProgressTrack>
            </Progress>
            <div className="flex items-baseline justify-between gap-2 text-xs tabular-nums">
              <span>{Math.round(options.usagePercentMode === "used" ? window.used : 100 - window.used)}% {options.usagePercentMode === "used" ? t("已用") : t("剩余")}</span>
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

export const Badge: FC<{ children: ReactNode }> = ({ children }) => (
  <span className="caption soft ms-auto max-w-1/2 shrink-0 wrap-anywhere">
    {children}
  </span>
);

export const AccountsPanel: FC<{ page: Exclude<SubscriptionID, KeySubscription> }> = ({ page }) => {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const navigate = useNavigate();
  const { accounts, prefs, running } = useDirectory();
  const rows = accounts.data?.[page];
  const { label, icon: Icon } = subscriptions.find((service) => service.id === page)!;
  const logins = page === "kimi"
    ? [{ id: "kimi", label: t("添加中文站账号") }, { id: "kimi-ai", label: t("添加国际站账号") }]
    : [{ id: page, label: t("添加账号") }];
  const [signingIn, setSigningIn] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<Account | null>(null);
  const [deviceCode, setDeviceCode] = useState<{ code: string; url: string } | null>(null);
  const [deviceCopied, setDeviceCopied] = useState<boolean | null>(null);
  const deviceLoginRef = useRef(false);
  const deviceLogin = deviceLoginConfig[page];
  const first = rows?.length === 0;
  const [firstOpen, setFirstOpen] = useState(false);
  const closingFirstRef = useRef(false);

  useEffect(() => {
    if (!first) {
      closingFirstRef.current = false;
      setFirstOpen(false);
      return;
    }
    if (closingFirstRef.current) return;
    setFirstOpen(true);
  }, [first]);

  useEffect(() => () => {
    if (deviceLoginRef.current) void api.cancelLogin();
  }, []);

  useEffect(() => {
    if (!deviceLogin) return;
    return Events.On(deviceLogin.event, (event) => {
      if (!deviceLoginRef.current) return;
      const code = event.data as { code: string; url: string };
      setDeviceCode(code);
      setDeviceCopied(null);
      void Clipboard.SetText(code.code).then(
        () => { setDeviceCopied(true); playUiSound("copy"); addSilentToast({ title: t("验证码已复制"), type: "success" }); },
        () => { setDeviceCopied(false); addSilentToast({ title: t("自动复制失败，请手动复制"), type: "error" }); },
      );
    });
  }, [deviceLogin, t]);
  const status = useQuery({ queryKey: ["status"], queryFn: api.status, refetchInterval: 2000 });
  const loginActive = signingIn || status.data?.loginActive === true;
  const usageEnabled = prefs.data?.prefs.usageEnabled ?? false;
  const livestream = prefs.data?.prefs.livestream ?? true;
  const usageOptions = prefs.data?.prefs ?? defaultUsageOptions;
  const previousAccountIds = useRef<Set<string> | null>(null);
  const enteringAccountIds = useRef(new Set<string>());
  if (rows) {
    const currentIds = new Set(rows.map((account) => account.id));
    if (previousAccountIds.current) {
      for (const id of currentIds) {
        if (!previousAccountIds.current.has(id)) enteringAccountIds.current.add(id);
      }
    }
    previousAccountIds.current = currentIds;
  }
  const hasSessionLimit = (rows ?? []).some((account) =>
    sessionLimitProviders.has(account.provider),
  );
  const usage = useQuery({
    queryKey: ["account-usage", page],
    queryFn: () => api.accountUsage(page),
    enabled: hasSessionLimit && usageEnabled,
    staleTime: 60_000,
    refetchOnMount: false,
  });
  const usageByID = new Map((usageEnabled ? usage.data ?? [] : []).map((item) => [item.id, item]));

  const refresh = useMutation({
    mutationFn: () => api.accountUsage(page),
    onSuccess: (data) => {
      client.setQueryData(["account-usage", page], data);
    },
  });

  async function login(id: string, reauthorize = false) {
    if (deviceLogin) deviceLoginRef.current = true;
    setSigningIn(true);
    try {
      if (reauthorize) await api.reauthorizeAccount(id);
      else await api.login(id);
      setDeviceCode(null);
      await Promise.all([
        client.refetchQueries({ queryKey: ["accounts"] }),
        client.invalidateQueries({ queryKey: ["home"] }),
      ]);
      void client.invalidateQueries({ queryKey: ["account-usage", page] });
      toastManager.add({ title: t(reauthorize ? "重新授权完成" : "登录完成"), type: "success" });
    } catch (error) {
      setDeviceCode(null);
      toastManager.add({ title: errorText(error, locale), type: "error" });
    } finally {
      deviceLoginRef.current = false;
      setSigningIn(false);
    }
  }

  function cancelLogin() {
    deviceLoginRef.current = false;
    void api.cancelLogin().catch((error: unknown) => toastManager.add({ title: errorText(error), type: "error" }));
  }

  const remove = useMutation({
    mutationFn: (id: string) => api.deleteAccount(id),
    onSuccess: async () => {
      setPendingDelete(null);
      if (rows?.length === 1) void navigate("/subscriptions", { replace: true });
      await Promise.all([
        client.invalidateQueries({ queryKey: ["accounts"] }),
        client.invalidateQueries({ queryKey: ["home"] }),
      ]);
      void client.invalidateQueries({ queryKey: ["account-usage", page] });
    },
  });

  const actions = (
    <>
      {logins.map((item, index) => (
        <Button
          key={item.id}
          variant={index === 0 ? "default" : "outline"}
          disabled={loginActive}
          onClick={() => void login(item.id)}
        >
          {item.label}
        </Button>
      ))}
      {loginActive ? (
        <Button variant="outline" onClick={cancelLogin}>
          {t("取消登录")}
        </Button>
      ) : null}
      {prefs.isError && hasSessionLimit ? (
        <Button variant="outline" onClick={() => void prefs.refetch()}>{t("重试读取用量设置")}</Button>
      ) : null}
      {hasSessionLimit && usageEnabled ? (
        <RefreshButton
          variant="ghost"
          refreshing={refresh.isPending}
          failed={refresh.isError}
          onClick={() => refresh.mutate()}
        >
          {t("刷新额度")}
        </RefreshButton>
      ) : null}
    </>
  );

  const deviceDialog = (
      <Dialog
        open={deviceCode !== null}
        onOpenChange={(open) => {
          if (!open && deviceCode) {
            if (first) closingFirstRef.current = true;
            setDeviceCode(null);
            cancelLogin();
          }
        }}
        onOpenChangeComplete={(open) => {
          if (!open && closingFirstRef.current && first) {
            closingFirstRef.current = false;
            void navigate("/subscriptions", { replace: true });
          }
        }}
      >
        <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
          <DialogHeader>
            <DialogTitle>{t(deviceLogin?.title ?? "")}</DialogTitle>
            <DialogDescription>{deviceCopied === true
              ? t("验证码已复制。打开浏览器后，如需输入验证码，可直接粘贴。")
              : deviceCopied === false ? t("自动复制失败，请手动复制") : t("正在复制验证码…")}</DialogDescription>
          </DialogHeader>
          <div className="dialog-body">
            <code className="device-code">{deviceCode?.code}</code>
          </div>
          <DialogFooter>
            <Button variant="outline" data-sound="none" onClick={() => {
              if (!deviceCode) return;
              void Clipboard.SetText(deviceCode.code).then(
                () => { setDeviceCopied(true); playUiSound("copy"); addSilentToast({ title: t("验证码已复制"), type: "success" }); },
                () => addSilentToast({ title: t("复制失败"), type: "error" }),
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

  if (accounts.isError && !rows?.length) {
    return <ReadStatus page retry={() => void accounts.refetch()}>{errorText(accounts.error, locale)}</ReadStatus>;
  }
  if (!rows) return <ReadStatus page>{t("正在读取账号…")}</ReadStatus>;
  if (!rows.length) {
    const close = () => {
      if (signingIn) cancelLogin();
      closingFirstRef.current = true;
      setFirstOpen(false);
    };
    return (
      <>
        <SubscriptionAddPage />
        <Dialog
          open={firstOpen && !deviceCode}
          onOpenChange={(open) => { if (!open) close(); }}
          onOpenChangeComplete={(open) => {
            if (!open && closingFirstRef.current && !deviceCode) {
              closingFirstRef.current = false;
              void navigate("/subscriptions/add", { replace: true });
            }
          }}
        >
          <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <Icon size={24} />{t("添加 {name} 账号", { name: label })}
              </DialogTitle>
              <DialogDescription>
                {signingIn ? t("正在等待授权…") : deviceLogin ? t("使用设备码登录") :
                  page === "kimi" ? t("选择账号所在的站点。") : t("使用已有账号在浏览器中登录。")}
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" onClick={close}>{t(signingIn ? "取消登录" : "取消")}</Button>
              {!signingIn && logins.map((item, index) => (
                <Button key={item.id} disabled={loginActive} variant={index === 0 ? "default" : "outline"}
                  onClick={() => void login(item.id)}>
                  {page === "kimi" ? t(index === 0 ? "中文站" : "国际站") : t("登录")}
                </Button>
              ))}
            </DialogFooter>
          </DialogPopup>
        </Dialog>
        {deviceDialog}
      </>
    );
  }

  return (
    <section className="flex flex-col">
      <SubscriptionHeader page={page}>{actions}</SubscriptionHeader>
      {accounts.isError && <ReadStatus retry={() => void accounts.refetch()}>{errorText(accounts.error, locale)}</ReadStatus>}
      <ul className="content-grid">
        {rows.map((account) => (
            <li
              className={cn("min-w-0", enteringAccountIds.current.has(account.id) && "card-enter")}
              key={account.id}
              onAnimationEnd={() => enteringAccountIds.current.delete(account.id)}
            >
              <Card>
                <CardHeader>
                  <CardTitle>
                    <span className="min-w-0 truncate">{maskAccountLabel(account.label || account.id, livestream)}</span>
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
                        <MoreHorizontal size={16} trigger="auto" />
                      </MenuTrigger>
                      <MenuPopup align="end">
                        <MenuItem
                          variant="destructive"
                          data-sound="none"
                          onClick={() => setPendingDelete(account)}
                        >
                          <Trash size={15} trigger="auto" />
                          {t("删除")}
                        </MenuItem>
                      </MenuPopup>
                    </Menu>
                  </CardAction>
                </CardHeader>
                {running && account.needsReauthorization ? (
                  <div className="flex flex-col items-start gap-2 card-body">
                    <p className="text-sm text-destructive-foreground" role="alert">{t("账号需要重新授权")}</p>
                    <Button size="sm" disabled={loginActive} onClick={() => void login(account.id, true)}>
                      {t("重新授权")}
                    </Button>
                  </div>
                ) : null}
                {usageEnabled && sessionLimitProviders.has(account.provider) && !(running && account.needsReauthorization) ? (
                  <UsageBars
                    failed={usage.isError}
                    loading={usage.isLoading || (!usageByID.get(account.id) && usage.isFetching)}
                    usage={usageByID.get(account.id)}
                    options={usageOptions}
                  />
                ) : null}
              </Card>
            </li>
          ))}
        </ul>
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
              data-sound="delete"
              loading={remove.isPending}
              onClick={() => {
                if (pendingDelete) {
                  remove.mutate(pendingDelete.id);
                }
              }}
            >
              <Trash size={15} trigger="auto" />
              {t("删除")}
            </Button>
          </AlertDialogFooter>
        </AlertDialogPopup>
      </AlertDialog>
    </section>
  );
};
