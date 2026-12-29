import {PluginAccount} from "./plugins/account";
import {pluginUsageKey,providerChoices,usePlugins} from "@/lib/plugins";
import { Trash, UserRound } from "kubai-icons-react/duotone";
import { Plus } from "kubai-icons-react/line";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useRef, useState } from "react";
import { useDirectory } from "@/app/directory";
import { PageHeader, ReadStatus } from "@/components/page";
import { RefreshButton } from "@/components/refresh-button";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogPopup,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogHeader, DialogPopup, DialogTitle } from "@/components/ui/dialog";
import { useCardMorph } from "@/hooks/use-card-morph";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { toastManager } from "@/components/ui/toast";
import { defaultUsageOptions } from "@/features/usage";
import { SubscriptionDetails } from "@/features/subscription-details";
import { api } from "@/lib/desktop";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import type { SubscriptionID } from "@/lib/providers";
import { cn } from "@/lib/utils";
import { usePresentation } from "@/presentation";
import { useRefreshModels } from "./card-actions";
import { AddSubscription } from "./subscriptions/add-subscription";
import { CallbackDialog } from "./subscriptions/callback-dialog";
import { isServer } from "@/lib/runtime";
import { DeviceCode } from "./subscriptions/device-code";
import { SubscriptionCard } from "./subscriptions/subscription-card";
import { useLoginSession } from "./subscriptions/use-login-session";
import { useSubscriptionItems, type SubscriptionItem } from "./subscriptions/use-subscription-items";

export function SubscriptionIndex() {
  const { t } = usePresentation();
  const client = useQueryClient();
  const { services, accounts, sources, prefs } = useDirectory();
  const session = useLoginSession();
  const { loginActive, cancelLogin, openAddDialog, runLogin } = session;
  const items = useSubscriptionItems();
  const plugins = usePlugins();
  const connected = providerChoices(plugins.entries).filter(c=>c.service?.account);
  const empty = !items.length && !connected.length;
  const [pendingDelete, setPendingDelete] = useState<SubscriptionItem | null>(null);
  const details = useCardMorph<{ page: SubscriptionID; id: string }>((payload) => `${payload.page}:${payload.id}`);
  const seenIdsRef = useRef<Set<string> | null>(null);
  const enteringIdsRef = useRef(new Set<string>());

  const usageEnabled = prefs.data?.prefs.usageEnabled ?? false;
  const livestream = prefs.data?.prefs.livestream ?? true;
  const usageOptions = prefs.data?.prefs ?? defaultUsageOptions;

  if (accounts.isSuccess && sources.isSuccess) {
    const ids = new Set(items.map((item) => item.id));
    if (seenIdsRef.current) {
      for (const id of ids) {
        if (!seenIdsRef.current.has(id)) enteringIdsRef.current.add(id);
      }
    }
    seenIdsRef.current = ids;
  }

  const hasUsageAccounts = connected.some(c=>c.service?.active && c.service.usage) || items.some((item) => item.supportsUsage);
  const refreshKeyModels = useRefreshModels("subscription");

  async function refreshUsage(id: SubscriptionID) {
    const data = await api.accountUsage(id);
    client.setQueryData(["account-usage", id], data);
  }

  const refreshAllUsage = useMutation({
    mutationFn: async () => {
      const activeIds = services
        .filter((service) => service.supportsUsage && (service.summary?.count ?? 0) > 0)
        .map((s) => s.id);
      await Promise.all([...activeIds.map(refreshUsage),client.refetchQueries({queryKey:pluginUsageKey,type:"active"})]);
    },
  });

  const refreshSubscriptionDetail = useMutation({
    mutationFn: async (input: { page: SubscriptionID; id: string; isKey: boolean; shouldRefreshUsage: boolean }) => {
      const tasks: Promise<unknown>[] = [];
      if (input.isKey) {
        tasks.push(
          api.refreshAPISource(input.id).then(async () => {
            await client.refetchQueries({ queryKey: ["api-sources"] });
          }),
        );
      } else {
        tasks.push(api.providerTemplates(true).catch(() => undefined));
      }
      if (input.shouldRefreshUsage) {
        tasks.push(refreshUsage(input.page));
      }
      await Promise.all(tasks);
      await client.refetchQueries({ queryKey: ["subscription-account-detail", input.page, input.id] });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
    },
    onSuccess: () => {
      toastManager.add({ title: t("已刷新"), type: "success" });
    },
  });

  const removeAccount = useMutation({
    mutationFn: (target: SubscriptionItem) =>
      target.kind === "oauth"
        ? api.deleteAccount(target.id)
        : api.deleteAPISource(target.id),
    onSuccess: async (_, target) => {
      setPendingDelete(null);
      if (target.kind === "oauth") {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["accounts"] }),
          client.invalidateQueries({ queryKey: ["home"] }),
        ]);
      } else {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["api-sources"] }),
          client.invalidateQueries({ queryKey: ["home"] }),
          client.invalidateQueries({ queryKey: ["status"] }),
        ]);
      }
      void client.invalidateQueries({ queryKey: ["account-usage"] });
    },
  });

  const deleteDialog = (
    <AlertDialog
      open={pendingDelete !== null}
      onOpenChange={(open) => { if (!open) setPendingDelete(null); }}
    >
      <AlertDialogPopup>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {pendingDelete?.kind === "key" ? t("删除这个来源？") : t("删除这个账号？")}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {pendingDelete?.kind === "key"
              ? t("{account} 会从配置中移除。正在运行的服务也不再使用它。", {
                  account: maskAccountLabel(sourceKeyLabel(pendingDelete.source.keyMask, livestream), livestream),
                })
              : t("{account} 会从账号目录移除。正在运行的服务也不再使用它。", {
                  account: maskAccountLabel(pendingDelete?.account.label || pendingDelete?.account.id || "", livestream),
                })}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogClose render={<Button variant="outline" />}>{t("取消")}</AlertDialogClose>
          <Button
            variant="destructive"
            data-sound="delete"
            loading={removeAccount.isPending}
            onClick={() => { if (pendingDelete) removeAccount.mutate(pendingDelete); }}
          >
            <Trash size={15} trigger="auto" />
            {t("删除")}
          </Button>
        </AlertDialogFooter>
      </AlertDialogPopup>
    </AlertDialog>
  );

  const queries = [accounts, sources];
  const failure = queries.find((query) => query.isError);
  const pending = queries.some((query) => query.isPending);
  function retryFailed() {
    for (const query of queries) {
      if (query.isError) void query.refetch();
    }
  }

  let content: ReactNode;
  if (failure && empty) {
    content = (
      <ReadStatus page error={failure.error} retry={retryFailed} />
    );
  } else if (pending && empty) {
    content = <ReadStatus page>{t("正在读取账号…")}</ReadStatus>;
  } else if (empty) {
    content = (
      <Empty>
        <EmptyHeader>
          <EmptyMedia><UserRound size={40} trigger="none" /></EmptyMedia>
          <EmptyTitle>{t("接入订阅")}</EmptyTitle>
        </EmptyHeader>
        <div className="empty-actions">
          <Button onClick={openAddDialog}>
            <Plus size={15} trigger="auto" />
            {t("添加订阅")}
          </Button>
          {isServer && loginActive && <Button variant="outline" onClick={cancelLogin}>{t("取消登录")}</Button>}
        </div>
      </Empty>
    );
  } else {
    content = (
      <section className="flex flex-col">
        <PageHeader>
          <Button onClick={openAddDialog}>
            <Plus size={15} trigger="auto" />
            {t("添加订阅")}
          </Button>
          {loginActive ? (
            <Button variant="outline" onClick={cancelLogin}>
              {t("取消登录")}
            </Button>
          ) : null}
          {prefs.isError && hasUsageAccounts ? (
            <Button variant="outline" onClick={() => void prefs.refetch()}>
              {t("重试读取用量设置")}
            </Button>
          ) : null}
          {usageEnabled && hasUsageAccounts ? (
            <RefreshButton
              variant="ghost"
              refreshing={refreshAllUsage.isPending}
              failed={refreshAllUsage.isError}
              onClick={() => refreshAllUsage.mutate()}
            >
              {t("刷新额度")}
            </RefreshButton>
          ) : null}
        </PageHeader>
        {failure ? (
          <ReadStatus error={failure.error} retry={retryFailed} />
        ) : null}
        {plugins.local.isError && <ReadStatus error={plugins.local.error} retry={()=>void plugins.local.refetch()}/>}
        <ul className="content-grid subscription-grid">
          {items.map((item) => (
            <li
              className={cn("flex min-w-0", enteringIdsRef.current.has(item.id) && "card-enter")}
              key={item.id}
              onAnimationEnd={() => enteringIdsRef.current.delete(item.id)}
            >
              <SubscriptionCard
                item={item}
                hidden={details.canMorph && details.activeKey === `${item.service.id}:${item.id}`}
                loginActive={loginActive}
                refresh={refreshKeyModels}
                onOpen={() => details.open({ page: item.service.id, id: item.id })}
                onReauthorize={() => void runLogin(item.id, item.service.id, true)}
                onDelete={() => setPendingDelete(item)}
              />
            </li>
          ))}
          {connected.map(({item,service})=>service&&<PluginAccount key={JSON.stringify([item.package,service.id])} item={item} service={service}/>)}
        </ul>
      </section>
    );
  }

  return (
    <>
      {content}
      <Dialog
        open={details.active !== null}
        onOpenChange={(open) => {
          if (!open) details.close();
        }}
      >
        {details.active ? (() => {
          const payload = details.active;
          const item = items.find((entry) => entry.service.id === payload.page && entry.id === payload.id);
          if (!item) {
            return (
              <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
                <DialogHeader><DialogTitle>{t("账号不存在")}</DialogTitle></DialogHeader>
              </DialogPopup>
            );
          }
          const fallbackLabel = item.kind === "oauth"
            ? (item.account.label || item.account.id)
            : item.source.keyMask;
          return (
            <DialogPopup
              morph={details.canMorph}
              className="h-144 max-w-4xl overflow-hidden"
              closeProps={{ "aria-label": t("关闭") }}
            >
              <SubscriptionDetails
                key={`${payload.page}:${payload.id}`}
                page={payload.page}
                id={payload.id}
                fallbackLabel={fallbackLabel}
                livestream={livestream}
                usageEnabled={usageEnabled}
                showUsage={item.showUsage}
                usage={item.usage}
                usageLoading={item.usageLoading}
                usageFailed={item.usageFailed}
                usageOptions={usageOptions}
                needsReauth={item.needsReauth}
                loginActive={loginActive}
                refreshing={
                  refreshSubscriptionDetail.isPending
                  && refreshSubscriptionDetail.variables?.id === payload.id
                }
                refreshFailed={
                  refreshSubscriptionDetail.isError
                  && refreshSubscriptionDetail.variables?.id === payload.id
                }
                onRefresh={() =>
                  refreshSubscriptionDetail.mutate({
                    page: payload.page,
                    id: payload.id,
                    isKey: item.kind === "key",
                    shouldRefreshUsage: item.showUsage,
                  })
                }
                onReauthorize={item.kind === "oauth" ? () => void runLogin(item.account.id, item.service.id, true) : undefined}
                onDelete={() => {
                  details.close({ instant: true });
                  setPendingDelete(item);
                }}
              />
            </DialogPopup>
          );
        })() : null}
      </Dialog>
      <AddSubscription session={session} />
      <DeviceCode session={session} />
      {session.callback && <CallbackDialog key={session.callback.id} login={session.callback} session={session} />}
      {deleteDialog}
    </>
  );
}
