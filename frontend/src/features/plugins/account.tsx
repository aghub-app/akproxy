import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useDirectory } from "@/app/directory";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import {
  Dialog,
  DialogPopup,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";
import { ReadStatus } from "@/components/page";
import { RefreshButton } from "@/components/refresh-button";
import { usePresentation } from "@/presentation";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import {
  choiceName,
  providerChoices,
  pluginAPI,
  pluginUsageKey,
  useReloadPlugins,
  type Listing,
  type ServiceInfo,
  type Choice,
} from "@/lib/plugins";
import { UsageBars, defaultUsageOptions } from "../usage";
import { CardActions } from "../card-actions";
import { SubscriptionDetailLayout } from "../subscription-details";
import { ModelList } from "../model-list";
import { PluginLogo } from "./common";
import { ConfirmChange, Review } from "./manage";
import { Login } from "./login";

function accountLabel(p: ServiceInfo, privateMode: boolean) {
  return p.account.startsWith("••••")
    ? sourceKeyLabel(p.account, privateMode)
    : maskAccountLabel(p.account, privateMode);
}

function usePluginUsage(item: Listing, service: ServiceInfo) {
  const { prefs } = useDirectory();
  const show = service.active && service.usage && !!prefs.data?.prefs.usageEnabled;
  const usage = useQuery({
    queryKey: [...pluginUsageKey, item.package, service.id],
    queryFn: () => pluginAPI.PluginAccountUsage(item.package, service.id),
    enabled: show,
    staleTime: 60000,
    refetchInterval: 60000,
    meta: { suppressErrorToast: true },
  });
  return {
    plan: show ? usage.data?.plan : undefined,
    bars: show && (
      <UsageBars
        usage={usage.data}
        loading={usage.isLoading}
        failed={usage.isError}
        options={prefs.data?.prefs ?? defaultUsageOptions}
      />
    ),
  };
}

export function PluginAccount({ item, service }: { item: Listing; service: ServiceInfo }) {
  const { t } = usePresentation();
  const { prefs } = useDirectory();
  const [mode, setMode] = useState<"details" | "delete" | "resume" | null>(null);
  const { plan, bars } = usePluginUsage(item, service);
  const title = accountLabel(service, prefs.data?.prefs.livestream ?? true);
  const name = choiceName({ item, service });
  const count = service.models?.length ?? 0;
  const modelCount = count === 1 ? t("1 个模型") : t("{count} 个模型", { count });
  const caption = [title !== name ? name : "", bars || !service.active ? plan : modelCount].filter(Boolean).join(" · ");
  const close = () => setMode(null);
  return (
    <li className="flex min-w-0">
      <Card className="flex-1">
        <button
          className="source-open focus-outline"
          data-sound="none"
          aria-label={t("查看 {name} 的详情", { name })}
          onClick={() => setMode("details")}
        />
        <div className="card-head-aligned" data-slot="card-header">
          <span className="card-head-icon" aria-hidden>
            <PluginLogo item={item} tile={false} size={26} />
          </span>
          <div className="min-w-0">
            <div
              className={
                service.account.startsWith("••••") ? "card-title truncate font-mono" : "card-title truncate"
              }
            >
              {title}
            </div>
            <div className="caption soft mt-0.5 truncate">
              {caption || modelCount}
            </div>
          </div>
          <div className="card-head-action-optical" data-slot="card-action">
            <CardActions onDelete={() => setMode("delete")} />
          </div>
        </div>
        {!service.active ? (
          <div className="card-body flex items-center gap-2 caption soft">
            {item.installed ? (item.enabled ? t("服务暂不可用") : t("插件已停用")) : t("插件已卸载")}
            {!item.enabled && (!item.local || item.installed) && (
              <Button variant="link" size="sm" onClick={() => setMode("resume")}>
                {item.installed ? t("启用") : t("重新安装")}
              </Button>
            )}
          </div>
        ) : bars}
      </Card>
      <Dialog
        open={!!mode}
        onOpenChange={(v) => {
          if (!v) close();
        }}
      >
        <DialogPopup className="plugin-dialog max-w-md" closeProps={{ "aria-label": t("关闭") }}>
          {mode && <ProviderFlow choice={{ item, service }} initial={mode} back={close} close={close} />}
        </DialogPopup>
      </Dialog>
    </li>
  );
}

// Shared between the add dialog, its install handoff and existing cards.
// Keep a snapshot of the selected service until the user finishes a step.
export function ProviderFlow({
  choice,
  back,
  close,
  initial,
}: {
  choice: Choice;
  back: () => void;
  close: () => void;
  initial?: "details" | "delete" | "resume";
}) {
  const { t } = usePresentation();
  const { prefs } = useDirectory();
  const [current, setCurrent] = useState(choice);
  const { item, service } = current;
  const [step, go] = useState(initial ?? (service?.account ? "details" : "resume"));
  const [reauth, setReauth] = useState(false);
  const reload = useReloadPlugins();
  const client = useQueryClient();
  const remove = useMutation({
    mutationFn: () => pluginAPI.ForgetPluginAccount(item.package, service!.id),
    onSuccess: async () => {
      close();
      client.removeQueries({ queryKey: [...pluginUsageKey, item.package, service!.id] });
      await reload();
    },
  });
  function proceed(fresh: Listing) {
    const providers = providerChoices([fresh]).filter((c) => c.service?.active);
    const picked =
      providers.find((c) => c.service?.id === service?.id) ?? (providers.length === 1 ? providers[0] : undefined);
    if (picked?.service?.account) {
      close();
      return;
    }
    setCurrent(picked ?? { item: fresh });
  }
  if (step === "resume" && !item.installed) return <Review item={item} add done={proceed} back={back} />;
  if (step === "resume" && !item.enabled)
    return <ConfirmChange item={item} mode="enable" done={proceed} close={back} />;
  if (!service) {
    const providers = providerChoices([item]).filter((c) => c.service?.active);
    return (
      <>
        <DialogHeader>
          <DialogTitle>{item.name}</DialogTitle>
        </DialogHeader>
        <div className="dialog-body grid gap-2">
          {providers.length ? (
            providers.map((c) => (
              <Button
                key={c.service!.id}
                variant="outline"
                onClick={() => {
                  setCurrent(c);
                  if (c.service?.account) go("details");
                }}
              >
                {choiceName(c)}
              </Button>
            ))
          ) : (
            <ReadStatus>{t("此服务没有可用的登录方式")}</ReadStatus>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={back}>
            {t("返回")}
          </Button>
        </DialogFooter>
      </>
    );
  }
  const name = choiceName(current);
  if (step === "delete")
    return (
      <>
        <DialogHeader>
          <DialogTitle>{t("删除这个账号？")}</DialogTitle>
          <DialogDescription>{t("将移除 {name} 的登录信息，保留插件和配置。", { name })}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={close}>
            {t("取消")}
          </Button>
          <Button
            variant="destructive"
            loading={remove.isPending}
            data-sound="delete"
            onClick={() => remove.mutate()}
          >
            {t("删除")}
          </Button>
        </DialogFooter>
      </>
    );
  if ((step === "resume" && !service.account && service.active) || reauth)
    return <Login item={item} service={service} back={reauth ? () => setReauth(false) : back} close={close} />;
  if (service.active)
    return (
      <ActiveDetails
        item={item}
        service={service}
        name={name}
        onReauthorize={() => setReauth(true)}
        onDelete={() => go("delete")}
      />
    );
  return (
    <>
      <DialogHeader>
        <DialogTitle className="flex items-center gap-3">
          <PluginLogo item={item} />
          {name}
        </DialogTitle>
        <DialogDescription>{accountLabel(service, prefs.data?.prefs.livestream ?? true)}</DialogDescription>
      </DialogHeader>
      <div className="dialog-body">
        <p className="body-copy soft">
          {item.installed ? (item.enabled ? t("服务暂不可用") : t("插件已停用")) : t("插件已卸载")}
        </p>
      </div>
      <DialogFooter className="sm:justify-between">
        <Button variant="destructive" onClick={() => go("delete")}>
          {t("删除")}
        </Button>
        {!item.enabled && (!item.local || item.installed) ? (
          <Button onClick={() => go("resume")}>{item.installed ? t("启用") : t("重新安装")}</Button>
        ) : null}
      </DialogFooter>
    </>
  );
}

function ActiveDetails({ item, service, name, onReauthorize, onDelete }: {
  item: Listing;
  service: ServiceInfo;
  name: string;
  onReauthorize: () => void;
  onDelete: () => void;
}) {
  const { t } = usePresentation();
  const { prefs } = useDirectory();
  const livestream = prefs.data?.prefs.livestream ?? true;
  const { plan, bars } = usePluginUsage(item, service);
  const reload = useReloadPlugins();
  const discover = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: () => pluginAPI.DiscoverPluginModels(item.package, service.id),
    onSuccess: async () => {
      await reload();
    },
  });
  const models = discover.data ?? service.models ?? [];
  return (
    <SubscriptionDetailLayout
      icon={<PluginLogo item={item} tile={false} size={24} />}
      displayLabel={accountLabel(service, livestream)}
      isKeySub={service.account.startsWith("••••")}
      service={name}
      plan={plan}
      usage={bars}
      actions={
        <Button size="sm" variant="outline" onClick={onReauthorize}>{t("重新授权")}</Button>
      }
      onDelete={onDelete}
    >
      <ModelList
        kind="subscription"
        action={
          <RefreshButton
            size="icon-sm"
            variant="ghost"
            aria-label={t("刷新模型")}
            title={t("刷新模型")}
            refreshing={discover.isPending}
            failed={discover.isError}
            onClick={() => discover.mutate()}
          />
        }
        models={models.map((id) => ({ id }))}
        livestream={livestream}
        loading={discover.isPending}
        error={discover.error}
        retry={() => discover.mutate()}
      />
    </SubscriptionDetailLayout>
  );
}
