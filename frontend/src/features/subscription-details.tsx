import type { ReactNode } from "react";
import { Trash } from "kubai-icons-react/duotone";
import { useQuery } from "@tanstack/react-query";
import { RefreshButton } from "@/components/refresh-button";
import { Button } from "@/components/ui/button";
import { DialogTitle } from "@/components/ui/dialog";
import { ScrollArea } from "@/components/ui/scroll-area";
import { UsageBars, type UsageOptions } from "@/features/usage";
import { api, type AccountUsage } from "@/lib/desktop";
import { planLabel, translatedLabel, type TranslationKey } from "@/lib/i18n";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { subscriptions, usesKey, type SubscriptionID } from "@/lib/providers";
import { usePresentation } from "@/presentation";
import { ModelList } from "./model-list";

const authKindLabels: Record<string, TranslationKey> = {
  oauth: "浏览器登录",
  device: "设备码登录",
  "api-key": "API Key",
};

export function SubscriptionDetails({
  page,
  id,
  fallbackLabel,
  livestream,
  usageEnabled,
  showUsage,
  usage,
  usageLoading,
  usageFailed,
  usageOptions,
  needsReauth,
  loginActive,
  refreshing,
  refreshFailed = false,
  onRefresh,
  onReauthorize,
  onDelete,
}: {
  page: SubscriptionID;
  id: string;
  fallbackLabel: string;
  livestream: boolean;
  usageEnabled: boolean;
  showUsage: boolean;
  usage?: AccountUsage;
  usageLoading: boolean;
  usageFailed: boolean;
  usageOptions: UsageOptions;
  needsReauth: boolean;
  loginActive: boolean;
  refreshing: boolean;
  refreshFailed?: boolean;
  onRefresh: () => void;
  onReauthorize?: () => void;
  onDelete: () => void;
}) {
  const { t, locale } = usePresentation();
  const service = subscriptions.find((item) => item.id === page)!;
  const Icon = service.icon;
  const isKeySub = usesKey(page);

  const detail = useQuery({
    queryKey: ["subscription-account-detail", page, id],
    queryFn: () => api.subscriptionAccountDetail(page, id),
    networkMode: "always",
    gcTime: 0,
  });

  const updated = detail.data?.updatedAt ? Date.parse(detail.data.updatedAt) : Number.NaN;
  const displayLabel = isKeySub
    ? maskAccountLabel(sourceKeyLabel(detail.data?.keyMask || fallbackLabel, livestream), livestream)
    : maskAccountLabel(detail.data?.label || fallbackLabel, livestream);
  const plan = usage?.plan?.trim() || "";
  const authKind = detail.data?.authKind ?? service.authKind;
  const isReauth = needsReauth || detail.data?.needsReauthorization === true;

  return (
    <SubscriptionDetailLayout
      icon={<Icon size={24} />}
      displayLabel={displayLabel}
      isKeySub={isKeySub}
      service={service.label}
      plan={plan}
      isReauth={isReauth}
      authKind={translatedLabel(authKindLabels, authKind, t)}
      updated={Number.isFinite(updated) ? (
        <time dateTime={detail.data?.updatedAt}>
          {new Intl.DateTimeFormat(locale, { dateStyle: "short", timeStyle: "short" }).format(updated)}
        </time>
      ) : null}
      usage={showUsage && usageEnabled && (
        <UsageBars failed={usageFailed} loading={usageLoading} usage={usage} options={usageOptions} />
      )}
      actions={isReauth && onReauthorize ? (
        <Button size="sm" disabled={loginActive} onClick={onReauthorize}>
          {t("重新授权")}
        </Button>
      ) : (
        <RefreshButton size="sm" variant="outline" refreshing={refreshing} failed={refreshFailed} onClick={onRefresh}>
          {t("刷新")}
        </RefreshButton>
      )}
      onDelete={onDelete}
    >
      <ModelList
        kind="subscription"
        models={detail.data?.modelDetails ?? []}
        livestream={livestream}
        loading={detail.isPending && !detail.data}
        error={detail.isError ? detail.error : null}
        retry={() => void detail.refetch()}
      />
    </SubscriptionDetailLayout>
  );
}

export function SubscriptionDetailLayout({
  icon, displayLabel, isKeySub, service, plan, authKind, isReauth, updated, usage, actions, onDelete, children,
}: {
  icon: ReactNode;
  displayLabel: string;
  isKeySub: boolean;
  service: string;
  plan?: string;
  authKind?: string;
  isReauth?: boolean;
  updated?: ReactNode;
  usage?: ReactNode;
  actions: ReactNode;
  onDelete: () => void;
  children: ReactNode;
}) {
  const { t } = usePresentation();
  return (
    <div className="body-copy detail-layout">
      <aside className="detail-aside">
        <DialogTitle className="flex items-center gap-2.5">
          <span className="inline-flex size-6 shrink-0 items-center justify-center" data-morph-modal-icon="" aria-hidden>
            {icon}
          </span>
          <span
            data-morph-modal-title=""
            className={isKeySub ? "inline-block min-w-0 max-w-full font-mono wrap-anywhere" : "inline-block min-w-0 max-w-full wrap-anywhere"}
          >
            {displayLabel}
          </span>
        </DialogTitle>
        <ScrollArea className="w-auto -me-3.5 min-h-0 flex-1" overscrollContain scrollFade scrollbarGutter>
          <div className="flex flex-col gap-5">
            <dl className="detail-meta-grid">
              <div className="min-w-0">
                <dt className="caption soft">{t("服务")}</dt>
                <dd className="mt-0.5 wrap-anywhere">
                  {service}{plan ? ` · ${planLabel(plan, t)}` : ""}
                </dd>
              </div>
              {authKind && (
                <div className="min-w-0">
                  <dt className="caption soft">{t("接入方式")}</dt>
                  <dd className="mt-0.5">{authKind}</dd>
                </div>
              )}
              <div className="min-w-0">
                <dt className="caption soft">{t("状态")}</dt>
                <dd className={isReauth ? "mt-0.5 text-destructive-foreground" : "mt-0.5"}>
                  {isReauth ? t("需要重新授权") : t("正常")}
                </dd>
              </div>
              {updated && (
                <div className="min-w-0">
                  <dt className="caption soft">{t("最近更新")}</dt>
                  <dd className="mt-0.5">{updated}</dd>
                </div>
              )}
            </dl>
            {usage && <div className="detail-usage">{usage}</div>}
          </div>
        </ScrollArea>
        <div className="mt-auto flex flex-wrap items-center gap-2 pt-2">
          {actions}
          <Button size="sm" variant="ghost" data-sound="none" className="text-destructive-foreground" onClick={onDelete}>
            <Trash size={14} trigger="auto" />
            {t("删除")}
          </Button>
        </div>
      </aside>

      {children}
    </div>
  );
}
