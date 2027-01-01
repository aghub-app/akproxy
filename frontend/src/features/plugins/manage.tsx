import { useLayoutEffect, useRef } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Shield } from "kubai-icons-react/duotone";
import { ArrowLeft } from "kubai-icons-react/line";
import { Button } from "@/components/ui/button";
import { DialogHeader, DialogTitle, DialogDescription, DialogFooter } from "@/components/ui/dialog";
import { Spinner } from "@/components/ui/spinner";
import { usePresentation } from "@/presentation";
import { pluginAPI, useReloadPlugins, type Listing } from "@/lib/plugins";
import { PluginError, PluginLogo, useSummary } from "./common";

function Source({ item, version }: { item: Listing; version: string }) {
  const { t } = usePresentation();
  return (
    <dl className="plugin-source">
      <dt>{t("来源")}</dt>
      <dd>
        {item.local ? t("本地") : t("Magpie 社区")} · v{version}
      </dd>
      <dt>{t("包名")}</dt>
      <dd>
        <code>{item.package}</code>
      </dd>
    </dl>
  );
}

const inline = { suppressErrorToast: true };

export function Review({
  item,
  back,
  done,
  add = false,
}: {
  item: Listing;
  back: () => void;
  done: (v: Listing) => void;
  add?: boolean;
}) {
  const { t } = usePresentation();
  const desc = useSummary(item);
  const body = useRef<HTMLDivElement>(null);
  const reload = useReloadPlugins();
  const review = useQuery({
    queryKey: ["plugin-review", item.package],
    queryFn: () => pluginAPI.ReviewPlugin(item.package),
    retry: false,
    meta: inline,
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  const grant = review.isFetching || review.isError ? undefined : review.data;
  const install = useMutation({
    meta: inline,
    mutationFn: async () => {
      if (!grant) throw new Error(t("请重新确认安装信息"));
      await pluginAPI.InstallPlugin(grant);
      const found = (await reload()).find((x) => x.package === item.package && x.installed);
      if (!found) throw new Error(t("请重新读取插件状态"));
      return found;
    },
    onSuccess: done,
  });
  useLayoutEffect(() => {
    if (install.isError && body.current) body.current.scrollTop = body.current.scrollHeight;
  }, [install.isError]);
  const unsupported = item.kind === "middleware" && grant?.kind === "provider"
    ? t("此插件没有可用的网关重写入口。")
    : null;
  const gateway = grant?.kind === "middleware" || grant?.kind === "dual";
  return (
    <>
      <DialogHeader className="pb-2">
        <DialogTitle className="flex items-center gap-3">
          <PluginLogo item={item} />
          {t("安装 {name}？", { name: item.name })}
        </DialogTitle>
      </DialogHeader>
      <div ref={body} className="dialog-body plugin-review" data-verified={!!grant}>
        {review.isError ? (
          <PluginError error={review.error} retry={() => void review.refetch()} />
        ) : !grant ? (
          <div role="status" className="flex items-center justify-center gap-2.5 text-sm text-muted-foreground">
            <Spinner
              size={19}
              trigger="none"
              aria-hidden="true"
              className="text-foreground/80 [animation-duration:900ms] motion-reduce:animate-none"
            />
            {t("正在核对插件信息…")}
          </div>
        ) : (
          <>
            {desc && <DialogDescription className="mb-6">{desc}</DialogDescription>}
            <Source item={item} version={grant.version} />
            {unsupported ? (
              <p className="plugin-advice">{unsupported}</p>
            ) : (
              <div className="plugin-advice">
                <Shield size={18} trigger="none" />
                <span>
                  {grant.kind !== "middleware" && t("插件可读写文件、读取环境变量、运行程序和联网。")}
                  {gateway && t("此插件可读取和修改经过代理的请求与回复。")}
                  {t("只安装你信任的插件。")}
                </span>
              </div>
            )}
            {install.isError && <PluginError error={install.error} />}
          </>
        )}
      </div>
      <DialogFooter className={add ? "sm:justify-between" : undefined}>
        <Button variant="outline" disabled={install.isPending} onClick={back}>
          {add && <ArrowLeft />}
          {add ? t("返回") : t("取消")}
        </Button>
        <Button
          loading={install.isPending}
          disabled={!grant || !!unsupported}
          onClick={() => install.mutate()}
        >
          {add ? t("安装并继续") : t("安装并启用")}
        </Button>
      </DialogFooter>
    </>
  );
}

export function ConfirmChange({
  item,
  mode,
  close,
  cancel = close,
  done,
}: {
  item: Listing;
  mode: "disable" | "remove" | "enable";
  close: () => void;
  cancel?: () => void;
  done?: (v: Listing) => void;
}) {
  const { t } = usePresentation();
  const reload = useReloadPlugins();
  const action = useMutation({
    meta: inline,
    mutationFn: async () => {
      if (mode === "remove") await pluginAPI.RemovePlugin(item.package);
      else await pluginAPI.EnablePlugin(item.package, mode === "enable");
      return (await reload()).find((x) => x.package === item.package);
    },
    onSuccess: (fresh) => {
      if (done && fresh) done(fresh);
      else close();
    },
  });
  const label = mode === "enable" ? t("启用") : mode === "remove" ? t("卸载") : t("停用");
  return (
    <>
      <DialogHeader>
        <DialogTitle>{t("{action} {name}？", { action: label, name: item.name })}</DialogTitle>
        <DialogDescription>
          {mode === "enable"
            ? t("启用后即可继续使用此服务。")
            : item.services?.some((s) => s.account)
              ? t("已接入的账号将暂停使用，登录信息会保留。")
              : t("配置会保留，重新安装后可以继续使用。")}
        </DialogDescription>
      </DialogHeader>
      {action.isError && (
        <div className="dialog-body">
          <PluginError error={action.error} />
        </div>
      )}
      <DialogFooter>
        <Button variant="outline" disabled={action.isPending} onClick={cancel}>
          {t("取消")}
        </Button>
        <Button
          variant={mode === "enable" ? "default" : "destructive"}
          loading={action.isPending}
          onClick={() => action.mutate()}
        >
          {label}
        </Button>
      </DialogFooter>
    </>
  );
}
