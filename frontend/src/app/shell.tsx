import { DirectoryContext, useDirectory, useDirectoryState } from "./directory";
import { maskAccountLabel } from "@/lib/livestream";
import { SourceIcon } from "@/features/source-icon";
import { CubeIcon, HardDrivesIcon, HouseIcon, PlayIcon, StopIcon, UserCircleIcon, WarningCircleIcon } from "@phosphor-icons/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FC, type ReactNode, useEffect, useRef } from "react";
import { Link, Outlet, useLocation, useNavigate, useSearchParams } from "react-router";
import { Events } from "@wailsio/runtime";
import { Button } from "@/components/ui/button";
import { ScrollArea } from "@/components/ui/scroll-area";
import { toastManager } from "@/components/ui/toast";
import { api, errorText, type Status } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { pageTransitionKey, shouldStartPageTransition } from "@/lib/view-transition";
import { controlSuccessToast, serviceBarNotice } from "./service-bar";
import { usePageViewTransition } from "./view-transition";
import { usePresentation } from "@/presentation";

let cliInstallToastShown = false;

function SideLink({ to, label, active, warning, children }: {
  to: string; label: string; active: boolean; warning?: boolean; children: ReactNode;
}) {
  const { t } = usePresentation();
  const location = useLocation();
  const viewTransition = shouldStartPageTransition(location, to);
  return (
    <Link to={to} viewTransition={viewTransition} title={label} aria-current={active ? "page" : undefined}
      className={cn("page-row focus-outline rounded-lg px-3 text-sm",
        active ? "bg-accent text-accent-foreground" : "hover:bg-accent/60")}>
      <span aria-hidden className="shrink-0">{children}</span>
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {warning && <WarningCircleIcon size={15} weight="fill" className="text-destructive-foreground" aria-label={t("账号需要重新授权")} />}
    </Link>
  );
}

function Sidebar() {
  const { t } = usePresentation();
  const { services, sources, pins, prefs } = useDirectory();
  const { pathname } = useLocation();
  const [params] = useSearchParams();
  const page = pathname.slice(1);
  const selected = page === "custom" ? params.get("source") : page;
  const pinned = selected && pins.includes(selected);
  const currentService = services.some(({ id }) => id === page);
  return (
    <nav className="flex w-56 shrink-0 flex-col gap-1 border-r p-3">
      <SideLink to="/" label={t("首页")} active={!page}><HouseIcon size={16} weight="duotone" /></SideLink>
      <SideLink to="/subscriptions" label={t("订阅")} active={page === "subscriptions" || (currentService && !pinned)}>
        <UserCircleIcon size={16} weight="duotone" />
      </SideLink>
      <SideLink to="/custom" label={t("API 来源")} active={page === "custom" && !pinned}><CubeIcon size={16} weight="duotone" /></SideLink>
      {pins.length > 0 && <div className="mt-5 flex flex-col gap-1">
        {pins.map((id) => {
          const service = services.find((item) => item.id === id);
          if (service) {
            const Icon = service.icon;
            return <SideLink key={id} to={`/${id}`} active={id === selected} label={service.label} warning={!!service.summary?.warnings}>
              <Icon size={16} />
            </SideLink>;
          }
          const source = sources.data?.custom.find((item) => item.id === id);
          return <SideLink key={id} to={`/custom?source=${encodeURIComponent(id)}`} active={id === selected}
            label={source ? maskAccountLabel(source.label, prefs.data?.prefs.livestream ?? true) : t("已固定的 API 来源")}>
            <SourceIcon templateId={source?.templateId} />
          </SideLink>;
        })}
      </div>}
      <div className="mt-auto">
        <SideLink to="/settings" label={t("设置")} active={page === "settings"}><HardDrivesIcon size={16} weight="duotone" /></SideLink>
      </div>
    </nav>
  );
}

const actionLabel = { start: "启动", stop: "停止", restart: "重启" } as const;

export const AppLayout: FC = () => {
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
    if (cliInstallToastShown) {
      return;
    }
    cliInstallToastShown = true;
    void api.cliStatus().then((status) => {
      if (!status.error) {
        return;
      }
      toastManager.add({
        title: errorText(status.error),
        type: "error",
        actionProps: {
          children: t("打开设置"),
          onClick: () => navigate("/settings?tab=cli", {
            viewTransition: shouldStartPageTransition(locationRef.current, "/settings?tab=cli"),
          }),
        },
      });
    }).catch(() => undefined);
  }, [navigate, t]);
  const status = useQuery({
    queryKey: ["status"],
    queryFn: api.status,
    refetchInterval: 2000,
  });

  const directory = useDirectoryState(status.data?.running === true);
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
    onSuccess: async (_data, ran) => {
      await client.invalidateQueries({ queryKey: ["status"] });
      const started = controlSuccessToast(ran, locale);
      if (started) {
        toastManager.add({ ...started, type: "success" });
      }
    },
    onError: (error) => {
      toastManager.add({ title: errorText(error), type: "error" });
    },
  });

  function requestControl() {
    control.mutate(status.data?.action ?? "start");
  }

  const current = status.data;
  const action = current?.action ?? "start";
  const notice = serviceBarNotice(current, locale);

  return (
    <div className="flex h-full flex-col bg-background text-foreground">
      <header className="shrink-0 border-b">
        <div className="flex h-12 items-center gap-3 px-4">
          <div className="min-w-0 flex-1 truncate text-sm font-medium">akproxy</div>
          <span
            className={cn(
              "size-2 shrink-0 rounded-full",
              current?.running ? "bg-success" : "bg-muted-foreground/60",
            )}
            role="img"
            aria-label={current?.running ? t("运行中") : t("已停止")}
            title={current?.running ? t("运行中") : t("已停止")}
          />
          <Button
            variant={action === "stop" ? "destructive" : "default"}
            loading={control.isPending}
            onClick={requestControl}
          >
            {action === "stop" ? <StopIcon weight="duotone" /> : null}
            {action === "start" ? <PlayIcon weight="duotone" /> : null}
            {t(actionLabel[action])}
          </Button>
        </div>
        {notice ? (
          <p
            className={cn(
              "px-4 pb-2 text-xs",
              current?.error ? "text-destructive-foreground" : "text-warning-foreground",
            )}
            role={current?.error ? "alert" : "status"}
          >
            {notice}
          </p>
        ) : null}
      </header>
      <div className="flex min-h-0 flex-1">
        <DirectoryContext.Provider value={directory}>
          <Sidebar />
          <main className="vt-page-content flex min-h-0 min-w-0 flex-1 flex-col">
            <ScrollArea key={pageTransitionKey(pathname, search)} stretch>
              <div className="mx-auto flex w-full max-w-3xl flex-1 flex-col px-6 pb-3">
                <Outlet />
              </div>
            </ScrollArea>
          </main>
        </DirectoryContext.Provider>
      </div>
    </div>
  );
};
