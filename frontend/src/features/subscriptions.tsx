import {
  ExternalLink,
  MoreHorizontal,
  Trash,
  UserRound,
} from "kubai-icons-react/duotone";
import { ArrowLeft, ArrowRight, Plus } from "kubai-icons-react/line";
import { Browser, Clipboard, Events } from "@wailsio/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { motion } from "motion/react";
import { type FormEvent, type ReactNode, useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useDirectory } from "@/app/directory";
import { useSubscriptionIconTransition } from "@/app/view-transition";
import { PageHeader, ReadStatus } from "@/components/page";
import { RefreshButton, RefreshIcon } from "@/components/refresh-button";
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
import { Card } from "@/components/ui/card";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from "@/components/ui/dialog";
import { useCardMorph } from "@/hooks/use-card-morph";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem, MenuPopup, MenuTrigger } from "@/components/ui/menu";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { Tooltip, TooltipPopup, TooltipTrigger } from "@/components/ui/tooltip";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import {
  defaultUsageOptions,
  deviceLoginConfig,
  sessionLimitProviders,
  UsageBars,
} from "@/features/accounts";
import { catalogGuides } from "@/features/api-sources";
import { SubscriptionDetails } from "@/features/subscription-details";
import { api, errorText, type Account, type APISource } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { subscriptions, usesKey, type KeySubscription, type Subscription, type SubscriptionID } from "@/lib/providers";
import { playUiSound } from "@/lib/ui-sounds";
import { cn } from "@/lib/utils";
import { usePresentation } from "@/presentation";

type FlatAccountItem =
  | { kind: "oauth"; service: Subscription; account: Account }
  | { kind: "key"; service: Subscription & { id: KeySubscription }; source: APISource };

type PendingDelete =
  | { kind: "oauth"; account: Account }
  | { kind: "key"; source: APISource };

export function SubscriptionIndex() {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const [params, setParams] = useSearchParams();
  const { services, accounts, sources, usageQueriesByService, running, prefs } = useDirectory();

  const statusQuery = useQuery({ queryKey: ["status"], queryFn: api.status });
  const [addOpen, setAddOpen] = useState(false);
  const [selectedServiceId, setSelectedServiceId] = useState<SubscriptionID | null>(null);
  const [kimiSite, setKimiSite] = useState<"kimi" | "kimi-ai">("kimi");
  const [signingIn, setSigningIn] = useState(false);
  const [deviceCode, setDeviceCode] = useState<{ serviceId: SubscriptionID; code: string; url: string } | null>(null);
  const [deviceCopied, setDeviceCopied] = useState<boolean | null>(null);
  const [apiKey, setApiKey] = useState("");
  const [keyError, setKeyError] = useState("");
  const [pendingDelete, setPendingDelete] = useState<PendingDelete | null>(null);
  const details = useCardMorph<{ page: SubscriptionID; id: string }>((payload) => `${payload.page}:${payload.id}`);
  const deviceLoginServiceRef = useRef<SubscriptionID | null>(null);
  const seenIdsRef = useRef<Set<string> | null>(null);
  const enteringIdsRef = useRef(new Set<string>());

  const loginActive = signingIn || statusQuery.data?.loginActive === true;
  const usageEnabled = prefs.data?.prefs.usageEnabled ?? false;
  const livestream = prefs.data?.prefs.livestream ?? true;
  const usageOptions = prefs.data?.prefs ?? defaultUsageOptions;

  // Support deep link `/subscriptions?add=1` (e.g. from Home empty state).
  useEffect(() => {
    if (params.get("add") === "1") {
      setSelectedServiceId(null);
      setApiKey("");
      setKeyError("");
      setAddOpen(true);
      setParams({}, { replace: true });
    }
  }, [params, setParams]);

  useEffect(() => () => {
    if (deviceLoginServiceRef.current) void api.cancelLogin();
  }, []);

  useEffect(() => {
    const offs = (["meta", "copilot"] as const).map((serviceId) => {
      const cfg = deviceLoginConfig[serviceId];
      return Events.On(cfg.event, (event) => {
        if (deviceLoginServiceRef.current !== serviceId) return;
        const code = event.data as { code: string; url: string };
        setDeviceCode({ serviceId, code: code.code, url: code.url });
        setDeviceCopied(null);
        void Clipboard.SetText(code.code).then(
          () => { setDeviceCopied(true); playUiSound("copy"); addSilentToast({ title: t("验证码已复制"), type: "success" }); },
          () => { setDeviceCopied(false); addSilentToast({ title: t("自动复制失败，请手动复制"), type: "error" }); },
        );
      });
    });
    return () => { offs.forEach((off) => off()); };
  }, [t]);

  const items: FlatAccountItem[] = [];
  for (const service of services) {
    if (usesKey(service.id)) {
      const keyService = service as Subscription & { id: KeySubscription };
      for (const source of sources.data?.[service.id] ?? []) {
        items.push({ kind: "key", service: keyService, source });
      }
    } else {
      for (const account of accounts.data?.[service.id] ?? []) {
        items.push({ kind: "oauth", service, account });
      }
    }
  }

  const itemKeys = items.map((item) => (item.kind === "oauth" ? item.account.id : item.source.id));
  if (accounts.isSuccess && sources.isSuccess) {
    if (seenIdsRef.current === null) {
      seenIdsRef.current = new Set(itemKeys);
    } else {
      for (const id of itemKeys) {
        if (!seenIdsRef.current.has(id)) {
          enteringIdsRef.current.add(id);
        }
      }
      seenIdsRef.current = new Set(itemKeys);
    }
  }

  const hasUsageAccounts = items.some((item) =>
    item.kind === "key" || sessionLimitProviders.has(item.account.provider),
  );

  const refreshAllUsage = useMutation({
    mutationFn: async () => {
      const activeIds = services
        .filter((s) => (s.summary?.count ?? 0) > 0)
        .map((s) => s.id);
      await Promise.all(
        activeIds.map(async (id) => {
          const data = await api.accountUsage(id);
          client.setQueryData(["account-usage", id], data);
        }),
      );
    },
  });

  const refreshKeyModels = useMutation({
    mutationFn: (id: string) => api.refreshAPISource(id),
    onSuccess: async (updated) => {
      await client.refetchQueries({ queryKey: ["api-sources"] });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
      void client.invalidateQueries({ queryKey: ["subscription-account-detail"] });
      toastManager.add({
        title: t("模型已更新（{count} 个）", { count: updated.modelCount }),
        type: "success",
      });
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
        tasks.push(
          api.accountUsage(input.page).then((data) => {
            client.setQueryData(["account-usage", input.page], data);
          }),
        );
      }
      await Promise.all(tasks);
      await client.refetchQueries({ queryKey: ["subscription-account-detail", input.page, input.id] });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
    },
    onSuccess: () => {
      toastManager.add({ title: t("已刷新"), type: "success" });
    },
  });

  const addCatalogKey = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      if (!selectedServiceId || !usesKey(selectedServiceId)) {
        throw new Error("不支持的上游类型");
      }
      return api.addCatalogSource(selectedServiceId, apiKey);
    },
    onSuccess: async (created) => {
      const addedPage = selectedServiceId;
      setAddOpen(false);
      setSelectedServiceId(null);
      setApiKey("");
      setKeyError("");
      try {
        const fresh = await api.apiSources();
        client.setQueryData(["api-sources"], fresh);
      } catch {
        await client.invalidateQueries({ queryKey: ["api-sources"] });
      }
      if (addedPage) void client.invalidateQueries({ queryKey: ["account-usage", addedPage] });
      await client.invalidateQueries({ queryKey: ["home"] });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
      await client.invalidateQueries({ queryKey: ["status"] });
      toastManager.add({
        title: t("添加成功，已同步 {count} 个模型", { count: created.modelCount }),
        type: "success",
      });
    },
    onError: (error) => {
      setKeyError(errorText(error, locale));
    },
  });

  const removeAccount = useMutation({
    mutationFn: (target: PendingDelete) =>
      target.kind === "oauth"
        ? api.deleteAccount(target.account.id)
        : api.deleteAPISource(target.source.id),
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

  async function runLogin(loginId: string, serviceId: SubscriptionID, reauthorize = false) {
    if (serviceId === "meta" || serviceId === "copilot") {
      deviceLoginServiceRef.current = serviceId;
    }
    setSigningIn(true);
    try {
      if (reauthorize) await api.reauthorizeAccount(loginId);
      else await api.login(loginId);
      setDeviceCode(null);
      setAddOpen(false);
      setSelectedServiceId(null);
      try {
        const fresh = await api.subscriptionAccounts();
        client.setQueryData(["accounts"], fresh);
      } catch {
        await client.invalidateQueries({ queryKey: ["accounts"] });
      }
      void client.invalidateQueries({ queryKey: ["home"] });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
      void client.invalidateQueries({ queryKey: ["account-usage", serviceId] });
      toastManager.add({ title: t(reauthorize ? "重新授权完成" : "登录完成"), type: "success" });
    } catch (error) {
      setDeviceCode(null);
      setSelectedServiceId(null);
      notifyAppError(error, { client, locale });
    } finally {
      deviceLoginServiceRef.current = null;
      setSigningIn(false);
    }
  }

  function cancelLogin() {
    deviceLoginServiceRef.current = null;
    void api.cancelLogin().catch((error: unknown) => notifyAppError(error, { client, locale }));
  }

  function openAddDialog() {
    setSelectedServiceId(null);
    setApiKey("");
    setKeyError("");
    setAddOpen(true);
  }

  function closeAddDialog() {
    if (signingIn) cancelLogin();
    if (!addCatalogKey.isPending) {
      setAddOpen(false);
      setSelectedServiceId(null);
      setApiKey("");
      setKeyError("");
    }
  }

  function handleKeySubmit(event: FormEvent) {
    event.preventDefault();
    setKeyError("");
    addCatalogKey.mutate();
  }

  const selectedService = selectedServiceId
    ? subscriptions.find((item) => item.id === selectedServiceId) ?? null
    : null;
  const selectedKeyGuide = selectedServiceId && usesKey(selectedServiceId)
    ? catalogGuides[selectedServiceId]
    : null;
  const selectedDeviceLogin = selectedServiceId ? deviceLoginConfig[selectedServiceId] : undefined;

  const addDialog = (
    <Dialog
      open={addOpen && deviceCode === null}
      onOpenChange={(open) => { if (!open) closeAddDialog(); }}
    >
      <DialogPopup
        className={selectedService === null ? "max-w-xl" : undefined}
        closeProps={{ "aria-label": t("关闭") }}
      >
        {selectedService === null ? (
          <>
            <DialogHeader className="pb-4">
              <DialogTitle>{t("添加订阅")}</DialogTitle>
              <DialogDescription>{t("选择要接入的订阅服务。")}</DialogDescription>
            </DialogHeader>
            <div className="dialog-body">
              <div className="picker-grid">
                {services.map(({ id, icon: Icon, label, summary }) => {
                  const count = summary?.count ?? 0;
                  const immediateLogin = !usesKey(id) && id !== "kimi";
                  return (
                    <button
                      key={id}
                      type="button"
                      disabled={immediateLogin && loginActive}
                      className="picker-service-item"
                      onClick={() => {
                        setSelectedServiceId(id);
                        setKimiSite("kimi");
                        setApiKey("");
                        setKeyError("");
                        if (immediateLogin) {
                          void runLogin(id, id);
                        }
                      }}
                    >
                      <span aria-hidden className="picker-icon-tile">
                        <Icon size={20} />
                      </span>
                      <span className="field-label min-w-0 flex-1 truncate">{label}</span>
                      {count > 0 ? (
                        <span className="caption soft shrink-0 tabular-nums">
                          {t("已接入 {count} 个", { count })}
                        </span>
                      ) : null}
                      <ArrowRight size={14} trigger="none" className="picker-item-arrow" />
                    </button>
                  );
                })}
              </div>
            </div>
          </>
        ) : selectedKeyGuide ? (
          <form onSubmit={handleKeySubmit}>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <selectedService.icon size={24} />
                <span>{t(selectedKeyGuide.title)}</span>
              </DialogTitle>
              <DialogDescription>{t("使用订阅附带的 API Key，添加后即可使用。")}</DialogDescription>
            </DialogHeader>
            <div className="field-stack dialog-body">
              <div className="form-notes">
                <ol className="list-decimal space-y-1.5 pl-4">
                  {selectedKeyGuide.steps.map((step) => (
                    <li key={step}>{t(step)}</li>
                  ))}
                </ol>
                <div className="pt-1">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      void Browser.OpenURL(selectedKeyGuide.consoleURL).catch((error: unknown) =>
                        notifyAppError(error, { client, locale }),
                      );
                    }}
                  >
                    <ExternalLink size={15} trigger="auto" />
                    {t(selectedKeyGuide.consoleLabel)}
                  </Button>
                </div>
              </div>
              <Field>
                <FieldLabel>API Key</FieldLabel>
                <Input
                  autoFocus
                  type="password"
                  autoComplete="off"
                  placeholder={selectedKeyGuide.keyPlaceholder}
                  value={apiKey}
                  disabled={addCatalogKey.isPending}
                  onChange={(event) => setApiKey(event.target.value)}
                />
              </Field>
              {keyError ? (
                <p role="alert" className="text-xs wrap-anywhere text-destructive-foreground">
                  {keyError}
                </p>
              ) : null}
            </div>
            <DialogFooter className="sm:justify-between">
              <Button
                type="button"
                variant="ghost"
                disabled={addCatalogKey.isPending}
                onClick={() => {
                  setSelectedServiceId(null);
                  setKeyError("");
                }}
              >
                <ArrowLeft size={15} trigger="auto" />
                {t("返回")}
              </Button>
              <div className="flex flex-col-reverse gap-2 sm:flex-row">
                <Button type="button" variant="outline" disabled={addCatalogKey.isPending} onClick={closeAddDialog}>
                  {t("取消")}
                </Button>
                <Button type="submit" loading={addCatalogKey.isPending} disabled={!apiKey.trim()}>
                  {t("校验并添加")}
                </Button>
              </div>
            </DialogFooter>
          </form>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <selectedService.icon size={24} />
                <span>{t("添加 {name} 账号", { name: selectedService.label })}</span>
              </DialogTitle>
              <DialogDescription>
                {signingIn
                  ? selectedDeviceLogin
                    ? t("正在获取验证码…")
                    : t("正在等待授权…")
                  : selectedService.id === "kimi"
                    ? t("选择账号所在的站点。")
                    : t("使用已有账号在浏览器中登录。")}
              </DialogDescription>
            </DialogHeader>
            {selectedService.id === "kimi" ? (
              <div className="dialog-body">
                <Field>
                  <FieldLabel>{t("账号站点")}</FieldLabel>
                  <SegmentedControl
                    disabled={signingIn}
                    aria-label={t("账号站点")}
                    value={kimiSite}
                    onValueChange={(value) => {
                      if (value === "kimi" || value === "kimi-ai") setKimiSite(value);
                    }}
                  >
                    <SegmentedControlItem value="kimi">{t("中文站")}</SegmentedControlItem>
                    <SegmentedControlItem value="kimi-ai">{t("国际站")}</SegmentedControlItem>
                  </SegmentedControl>
                </Field>
              </div>
            ) : null}
            <DialogFooter className={signingIn ? undefined : "sm:justify-between"}>
              {!signingIn ? (
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => setSelectedServiceId(null)}
                >
                  <ArrowLeft size={15} trigger="auto" />
                  {t("返回")}
                </Button>
              ) : null}
              <div className="flex flex-col-reverse gap-2 sm:flex-row">
                <Button type="button" variant="outline" onClick={closeAddDialog}>
                  {t(signingIn ? "取消登录" : "取消")}
                </Button>
                {!signingIn && (
                  <Button
                    disabled={loginActive}
                    onClick={() =>
                      void runLogin(
                        selectedService.id === "kimi" ? kimiSite : selectedService.id,
                        selectedService.id,
                      )
                    }
                  >
                    {t("登录")}
                  </Button>
                )}
              </div>
            </DialogFooter>
          </>
        )}
      </DialogPopup>
    </Dialog>
  );

  const activeDeviceCfg = deviceCode ? deviceLoginConfig[deviceCode.serviceId] : undefined;
  const deviceDialog = (
    <Dialog
      open={deviceCode !== null}
      onOpenChange={(open) => {
        if (!open && deviceCode) {
          setDeviceCode(null);
          setAddOpen(false);
          setSelectedServiceId(null);
          cancelLogin();
        }
      }}
    >
      <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
        <DialogHeader>
          <DialogTitle>{t(activeDeviceCfg?.title ?? "")}</DialogTitle>
          <DialogDescription>
            {deviceCopied === true
              ? t("验证码已复制。打开浏览器后，如需输入验证码，可直接粘贴。")
              : deviceCopied === false
                ? t("自动复制失败，请手动复制")
                : t("正在复制验证码…")}
          </DialogDescription>
        </DialogHeader>
        <div className="dialog-body">
          <code className="device-code">{deviceCode?.code}</code>
        </div>
        <DialogFooter>
          <Button
            variant="outline"
            data-sound="none"
            onClick={() => {
              if (!deviceCode) return;
              void Clipboard.SetText(deviceCode.code).then(
                () => { setDeviceCopied(true); playUiSound("copy"); addSilentToast({ title: t("验证码已复制"), type: "success" }); },
                () => addSilentToast({ title: t("复制失败"), type: "error" }),
              );
            }}
          >
            {t("复制验证码")}
          </Button>
          <a
            href={deviceCode?.url ?? "#"}
            className={buttonVariants({ variant: "default" })}
            onClick={(event) => {
              event.preventDefault();
              if (deviceCode) {
                void Browser.OpenURL(deviceCode.url).catch((error: unknown) =>
                  notifyAppError(error, { client, locale }),
                );
              }
            }}
          >
            {t("打开浏览器")}
          </a>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );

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

  let content: ReactNode;
  if (failure && items.length === 0) {
    content = (
      <ReadStatus page retry={() => queries.forEach((query) => {
        if (query.isError) void query.refetch();
      })}>{errorText(failure.error, locale)}</ReadStatus>
    );
  } else if (pending && items.length === 0) {
    content = <ReadStatus page>{t("正在读取账号…")}</ReadStatus>;
  } else if (items.length === 0) {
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
          <ReadStatus retry={() => queries.forEach((query) => {
            if (query.isError) void query.refetch();
          })}>{errorText(failure.error, locale)}</ReadStatus>
        ) : null}
        <ul className="content-grid subscription-grid">
          {items.map((item) => {
            const id = item.kind === "oauth" ? item.account.id : item.source.id;
            const Icon = item.service.icon;
            const usageState = usageQueriesByService.get(item.service.id);
            const usageItem = usageEnabled
              ? usageState?.data?.find((entry) => entry.id === id)
              : undefined;
            const usageLoading = (usageState?.isLoading ?? false)
              || (!usageItem && (usageState?.isFetching ?? false));
            const plan = usageItem?.plan?.trim() || "";
            const needsReauth = item.kind === "oauth" && running && item.account.needsReauthorization;
            const showUsage = usageEnabled && !needsReauth && (
              item.kind === "key" || sessionLimitProviders.has(item.account.provider)
            );
            const titleText = item.kind === "oauth"
              ? maskAccountLabel(item.account.label || item.account.id, livestream)
              : maskAccountLabel(sourceKeyLabel(item.source.keyMask, livestream), livestream);
            const isRefreshingKey = item.kind === "key"
              && refreshKeyModels.isPending
              && refreshKeyModels.variables === item.source.id;
            const metaParts = [
              item.service.label,
              plan ? t(plan) : "",
              item.kind === "key"
                ? (item.source.modelCount === 1 ? t("1 个模型") : t("{count} 个模型", { count: item.source.modelCount }))
                : "",
            ].filter(Boolean);

            const cardKey = `${item.service.id}:${id}`;
            const isMorphHidden = details.canMorph && details.activeKey === cardKey;
            const isEntering = enteringIdsRef.current.has(id);

            return (
              <li
                className={cn("flex min-w-0", isEntering && "card-enter")}
                key={id}
                onAnimationEnd={() => enteringIdsRef.current.delete(id)}
              >
                <Card
                  data-morph-card={cardKey}
                  className={cn("flex-1", isMorphHidden && "invisible")}
                >
                  <button
                    type="button"
                    data-sound="none"
                    aria-label={t("查看 {name} 的详情", { name: [item.service.label, titleText].filter(Boolean).join(" · ") })}
                    className="source-open focus-outline"
                    onClick={() => details.open({ page: item.service.id, id })}
                  />
                  <div className="card-head-aligned" data-slot="card-header">
                    <span aria-hidden data-morph-icon={cardKey} className="card-head-icon">
                      <Icon size={26} />
                    </span>
                    <div className="min-w-0">
                      <div className={cn("card-title truncate", item.kind === "key" && "font-mono")}>
                        <span data-morph-title={cardKey} className="inline-block max-w-full truncate align-bottom">
                          {titleText}
                        </span>
                      </div>
                      <div className="caption soft mt-0.5 truncate tabular-nums">
                        {metaParts.join(" · ")}
                      </div>
                    </div>
                    <div className="card-head-action-optical" data-slot="card-action">
                      {item.kind === "key" ? (
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                data-sound="refresh"
                                aria-label={t("刷新模型")}
                                disabled={refreshKeyModels.isPending}
                                onClick={() => refreshKeyModels.mutate(item.source.id)}
                              />
                            }
                          >
                            <RefreshIcon
                              size={15}
                              refreshing={isRefreshingKey}
                              failed={refreshKeyModels.isError && refreshKeyModels.variables === item.source.id}
                            />
                          </TooltipTrigger>
                          <TooltipPopup>{t("刷新模型")}</TooltipPopup>
                        </Tooltip>
                      ) : null}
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
                            onClick={() =>
                              setPendingDelete(
                                item.kind === "oauth"
                                  ? { kind: "oauth", account: item.account }
                                  : { kind: "key", source: item.source },
                              )
                            }
                          >
                            <Trash size={15} trigger="auto" />
                            {t("删除")}
                          </MenuItem>
                        </MenuPopup>
                      </Menu>
                    </div>
                  </div>
                  {needsReauth ? (
                    <div className="flex flex-1 flex-col items-start gap-2 card-body">
                      <p className="text-sm text-destructive-foreground" role="alert">
                        {t("账号需要重新授权")}
                      </p>
                      <Button
                        size="sm"
                        className="mt-auto"
                        disabled={loginActive}
                        onClick={() => void runLogin(item.account.id, item.service.id, true)}
                      >
                        {t("重新授权")}
                      </Button>
                    </div>
                  ) : null}
                  {showUsage ? (
                    <UsageBars
                      failed={usageState?.isError ?? false}
                      loading={usageLoading}
                      usage={usageItem}
                      options={usageOptions}
                    />
                  ) : null}
                </Card>
              </li>
            );
          })}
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
          const item = items.find((entry) =>
            entry.service.id === payload.page
            && (entry.kind === "oauth" ? entry.account.id : entry.source.id) === payload.id,
          );
          if (!item) {
            return (
              <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
                <DialogHeader><DialogTitle>{t("账号不存在")}</DialogTitle></DialogHeader>
              </DialogPopup>
            );
          }
          const itemId = item.kind === "oauth" ? item.account.id : item.source.id;
          const usageState = usageQueriesByService.get(item.service.id);
          const usageItem = usageEnabled
            ? usageState?.data?.find((entry) => entry.id === itemId)
            : undefined;
          const usageLoading = (usageState?.isLoading ?? false)
            || (!usageItem && (usageState?.isFetching ?? false));
          const needsReauth = item.kind === "oauth" && running && item.account.needsReauthorization;
          const showUsage = usageEnabled && !needsReauth && (
            item.kind === "key" || sessionLimitProviders.has(item.account.provider)
          );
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
                showUsage={showUsage}
                usage={usageItem}
                usageLoading={usageLoading}
                usageFailed={usageState?.isError ?? false}
                usageOptions={usageOptions}
                needsReauth={needsReauth}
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
                    shouldRefreshUsage: usageEnabled && showUsage,
                  })
                }
                onReauthorize={item.kind === "oauth" ? () => void runLogin(item.account.id, item.service.id, true) : undefined}
                onDelete={() => {
                  details.close({ instant: true });
                  setPendingDelete(
                    item.kind === "oauth"
                      ? { kind: "oauth", account: item.account }
                      : { kind: "key", source: item.source },
                  );
                }}
              />
            </DialogPopup>
          );
        })() : null}
      </Dialog>
      {addDialog}
      {deviceDialog}
      {deleteDialog}
    </>
  );
}

export function SubscriptionAddPage() {
  return <SubscriptionIndex />;
}

export function SubscriptionHeader({ page, children }: { page: SubscriptionID; children: ReactNode }) {
  const { t } = usePresentation();
  const { icon: Icon, label } = subscriptions.find(({ id }) => id === page)!;
  const iconTransition = useSubscriptionIconTransition(page);
  const backLink = (
    <Link to="/subscriptions" viewTransition
      className="group shrink-0 rounded-full text-sm font-medium">
      <motion.span
        className="flex h-(--taste-control) items-center gap-1.5 rounded-full bg-(--taste-selected) px-3 whitespace-nowrap text-foreground group-hover:bg-foreground/[0.12] motion-safe:transition-transform motion-safe:duration-100 motion-safe:group-active:scale-[0.97]"
        whileHover="hover"
      >
        <motion.span
          aria-hidden
          className="motion-reduce:transform-none!"
          variants={{ hover: { x: [0, -3, 0] } }}
          transition={{ duration: 0.2, ease: "easeInOut" }}
        >
          <ArrowLeft size={15} trigger="none" />
        </motion.span>
        {t("全部订阅")}
      </motion.span>
    </Link>
  );
  return (
    <PageHeader navigation={backLink}>
      <span aria-hidden className={cn("inline-flex size-7 shrink-0 items-center justify-center", iconTransition && "vt-subscription-icon")}>
        <Icon size={28} />
      </span>
      <h1 className={cn("page-title mr-auto", iconTransition && "vt-subscription-title")}>
        {label}
      </h1>
      {children}
    </PageHeader>
  );
}
