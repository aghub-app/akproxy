import { isServer } from "@/lib/runtime";
import { DirectoryContext, useDirectory, useDirectoryState } from "./directory";
import { Cube, Play, Plug, Puzzle, RotateCw, Settings, Stop, UserRound } from "kubai-icons-react/duotone";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FC, type ReactNode, useEffect, useLayoutEffect, useRef, useState } from "react";
import { Link, Outlet, useLocation, useNavigate } from "react-router";
import { Events } from "@wailsio/runtime";
import { Button } from "@/components/ui/button";
import { ScrollArea } from "@/components/ui/scroll-area";
import { UpdateCenter } from "@/features/updates";
import appIcon from "@/assets/images/appicon.png";
import { api, type Status } from "@/lib/desktop";
import { fixActionLabel, notifyAppError, runErrorFix } from "@/lib/error-toast";
import { ErrorDetailDisclosure } from "@/components/error-message";
import { formatAppError, resolveRawErrorDetail, type ErrorFix } from "@/lib/errors";
import { playUiSound } from "@/lib/ui-sounds";
import { pageTransitionKey, shouldStartPageTransition } from "@/lib/view-transition";
import { usePageViewTransition } from "./view-transition";
import { usePresentation } from "@/presentation";

let cliInstallToastShown = false;

const actionLabel = { start: "启动", stop: "停止", restart: "重启" } as const;

function TopNavLink({ to, label, active, warning, children }: {
  to: string; label: string; active: boolean; warning?: boolean; children: ReactNode;
}) {
  const { t } = usePresentation();
  const location = useLocation();
  const viewTransition = shouldStartPageTransition(location, to);
  return (
    <Link
      to={to}
      viewTransition={viewTransition}
      aria-label={warning ? `${label} · ${t("账号需要重新授权")}` : undefined}
      aria-current={active ? "page" : undefined}
      className="nav-item focus-outline"
    >
      <span aria-hidden className="relative shrink-0">
        {children}
        {warning ? <span className="nav-item-warning-dot" /> : null}
      </span>
      <span className="nav-item-label" data-label={label}>{label}</span>
    </Link>
  );
}

function TopNav() {
  const { t, locale } = usePresentation();
  const { services } = useDirectory();
  const { pathname } = useLocation();
  const page = pathname.slice(1);
  const subscriptionWarning = services.some((service) => !!service.summary?.warnings);
  const navRef = useRef<HTMLElement>(null);
  const indicatorRef = useRef<HTMLSpanElement>(null);
  const readyRef = useRef(false);

  useLayoutEffect(() => {
    const nav = navRef.current;
    const indicator = indicatorRef.current;
    if (!nav || !indicator) return;

    const update = (animate: boolean) => {
      const active = nav.querySelector<HTMLElement>('[aria-current="page"]');
      if (!active) {
        indicator.style.opacity = "0";
        return;
      }
      const left = active.offsetLeft;
      const right = Math.max(0, nav.clientWidth - (left + active.offsetWidth));
      indicator.dataset.animate = animate ? "true" : "false";
      indicator.style.clipPath = `inset(0 ${right}px 0 ${left}px round var(--taste-radius))`;
      indicator.style.opacity = "1";
      nav.dataset.indicator = "ready";
    };

    update(readyRef.current);
    readyRef.current = true;

    const ro = new ResizeObserver(() => update(false));
    ro.observe(nav);
    return () => ro.disconnect();
  }, [page, locale, subscriptionWarning]);

  return (
    <nav ref={navRef} aria-label={t("主导航")} className="top-nav flex items-center gap-1">
      <span ref={indicatorRef} aria-hidden className="top-nav-indicator" />
      <TopNavLink to="/" label={t("接入")} active={!page}><Plug size={17} trigger="auto" /></TopNavLink>
      <TopNavLink to="/subscriptions" label={t("订阅")} active={page === "subscriptions"} warning={subscriptionWarning}>
        <UserRound size={17} trigger="auto" />
      </TopNavLink>
      <TopNavLink to="/custom" label={t("API 来源")} active={page === "custom"}><Cube size={17} trigger="auto" /></TopNavLink>
      {!isServer && <TopNavLink to="/plugins" label={t("插件")} active={page === "plugins"}><Puzzle size={17} trigger="auto" /></TopNavLink>}
      <TopNavLink to="/settings" label={t("设置")} active={page === "settings"}><Settings size={17} trigger="auto" /></TopNavLink>
    </nav>
  );
}

export const AppLayout: FC = () => (
  <UpdateCenter><MainWindow /></UpdateCenter>
);

function MainWindow() {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const { pathname, search } = location;
  const locationRef = useRef(location);
  locationRef.current = location;
  usePageViewTransition();
  useEffect(
    () => Events.On("app:about", () => navigate("/settings?tab=about", {
      viewTransition: shouldStartPageTransition(locationRef.current, "/settings?tab=about"),
    })),
    [navigate],
  );
  useEffect(() => {
    if (isServer || cliInstallToastShown) {
      return;
    }
    cliInstallToastShown = true;
    void api.cliStatus().then((status) => {
      if (!status.errorDetail && !status.error) {
        return;
      }
      notifyAppError(status.errorDetail ?? status.error, { client, locale });
    }).catch(() => undefined);
  }, [client, locale]);
  const status = useQuery({
    queryKey: ["status"],
    queryFn: api.status,
    refetchInterval: 2000,
  });

  const directory = useDirectoryState(status.data?.running === true);
  const manualControlRef = useRef(false);
  const control = useMutation({
    mutationFn: async (action: Status["action"]) => {
      manualControlRef.current = true;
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
      await client.invalidateQueries({ queryKey: ["home"] });
    },
    onSettled: () => {
      manualControlRef.current = false;
    },
  });
  const applyFix = useMutation({
    mutationFn: (fix: ErrorFix) => runErrorFix(fix, { client, locale }),
  });

  const current = status.data;
  const rawAction: Status["action"] = current?.action ?? "start";
  const hasError = Boolean(current && (current.errorDetail || current.error));
  const [displayedAction, setDisplayedAction] = useState<Status["action"]>(rawAction);

  useEffect(() => {
    if (rawAction === displayedAction) {
      return;
    }
    // Hold steady through brief automatic restarts (e.g. listen-mode / port changes)
    // so the top-right button does not flash stop -> restart -> start -> stop.
    const transientAutoRestart =
      displayedAction === "stop" &&
      rawAction !== "stop" &&
      !hasError &&
      !manualControlRef.current &&
      !control.isPending;
    if (!transientAutoRestart) {
      setDisplayedAction(rawAction);
      return;
    }
    const timer = window.setTimeout(() => setDisplayedAction(rawAction), 650);
    return () => window.clearTimeout(timer);
  }, [rawAction, displayedAction, hasError, control.isPending]);

  const action = displayedAction;
  const currentError = current && (current.errorDetail || current.error)
    ? (current.errorDetail ?? current.error)
    : null;
  // Home already renders a full centered error state when stopped, so avoid repeating it in the header.
  const showHeaderError = Boolean(currentError && !(pathname === "/" && !current?.running));
  const formattedError = showHeaderError && currentError ? formatAppError(currentError, locale) : null;
  const rawErrorDetail = showHeaderError && currentError && formattedError ? resolveRawErrorDetail(currentError, formattedError) : null;

  return (
    <DirectoryContext.Provider value={directory}>
      <div className="flex h-full flex-col bg-background text-foreground">
        <header className="shrink-0 border-b select-none">
          <div className="grid h-14 grid-cols-[1fr_auto_1fr] items-center gap-3 px-6">
            <div className="flex min-w-0 items-center gap-2">
              <img src={appIcon} alt="" aria-hidden draggable={false} className="size-6 shrink-0" />
              <span className="brand-wordmark min-w-0 truncate">akproxy</span>
            </div>
            <TopNav />
            <div className="flex items-center justify-end">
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
            </div>
          </div>
          {formattedError ? (
            <div className="flex justify-center px-6 pb-2 text-xs text-destructive-foreground" role="alert">
              {rawErrorDetail ? (
                <ErrorDetailDisclosure
                  code={formattedError.code}
                  detail={rawErrorDetail}
                  locale={locale}
                  align="center"
                  leading={<span>{formattedError.title}</span>}
                  trailing={formattedError.fix ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      loading={applyFix.isPending}
                      onClick={() => applyFix.mutate(formattedError.fix!)}
                    >
                      {fixActionLabel(formattedError.fix, locale)}
                    </Button>
                  ) : null}
                />
              ) : (
                <div className="flex items-center justify-center gap-2">
                  <span>{formattedError.title}</span>
                  {formattedError.fix ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      loading={applyFix.isPending}
                      onClick={() => applyFix.mutate(formattedError.fix!)}
                    >
                      {fixActionLabel(formattedError.fix, locale)}
                    </Button>
                  ) : null}
                </div>
              )}
            </div>
          ) : null}
        </header>
        <main className="vt-page-content flex min-h-0 min-w-0 flex-1 flex-col">
          <ScrollArea key={pageTransitionKey(pathname, search)} stretch>
            <div className="mx-auto flex w-full max-w-3xl flex-1 flex-col px-6 pb-6">
              <Outlet />
            </div>
          </ScrollArea>
        </main>
      </div>
    </DirectoryContext.Provider>
  );
}
