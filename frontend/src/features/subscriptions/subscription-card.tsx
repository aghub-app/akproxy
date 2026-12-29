import { useDirectory } from "@/app/directory";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { defaultUsageOptions, UsageBars } from "@/features/usage";
import { planLabel } from "@/lib/i18n";
import { maskAccountLabel, sourceKeyLabel } from "@/lib/livestream";
import { cn } from "@/lib/utils";
import { usePresentation } from "@/presentation";
import { CardActions, type useRefreshModels } from "../card-actions";
import type { SubscriptionItem } from "./use-subscription-items";

export function SubscriptionCard({ item, hidden, loginActive, refresh, onOpen, onDelete, onReauthorize }: {
  item: SubscriptionItem;
  hidden: boolean;
  loginActive: boolean;
  refresh: ReturnType<typeof useRefreshModels>;
  onOpen: () => void;
  onDelete: () => void;
  onReauthorize: () => void;
}) {
  const { t } = usePresentation();
  const { prefs } = useDirectory();
  const { id, needsReauth, showUsage, usage, usageLoading, usageFailed } = item;
  const livestream = prefs.data?.prefs.livestream ?? true;
  const usageOptions = prefs.data?.prefs ?? defaultUsageOptions;
  const Icon = item.service.icon;
  const plan = usage?.plan?.trim() || "";
  const titleText = item.kind === "oauth"
    ? maskAccountLabel(item.account.label || item.account.id, livestream)
    : maskAccountLabel(sourceKeyLabel(item.source.keyMask, livestream), livestream);
  const metaParts = [
    item.service.label,
    plan ? planLabel(plan, t) : "",
    item.kind === "key"
      ? (item.source.modelCount === 1 ? t("1 个模型") : t("{count} 个模型", { count: item.source.modelCount }))
      : "",
  ].filter(Boolean);

  const cardKey = `${item.service.id}:${id}`;
  return (
    <Card
      data-morph-card={cardKey}
      className={cn("flex-1", hidden && "invisible")}
    >
      <button
        type="button"
        data-sound="none"
        aria-label={t("查看 {name} 的详情", { name: [item.service.label, titleText].filter(Boolean).join(" · ") })}
        className="source-open focus-outline"
        onClick={onOpen}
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
          <CardActions source={item.kind === "key" ? item.source : undefined} refresh={refresh} onDelete={onDelete} />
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
            onClick={onReauthorize}
          >
            {t("重新授权")}
          </Button>
        </div>
      ) : null}
      {showUsage ? (
        <UsageBars
          failed={usageFailed}
          loading={usageLoading}
          usage={usage}
          options={usageOptions}
        />
      ) : null}
    </Card>
  );
}
