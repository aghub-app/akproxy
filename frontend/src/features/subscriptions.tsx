import { ArrowLeftIcon, CaretRightIcon, PlusIcon, PushPinIcon } from "@phosphor-icons/react";
import { motion } from "motion/react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { useDirectory } from "@/app/directory";
import { useSubscriptionIconTransition } from "@/app/view-transition";
import { PageHeader, ReadStatus } from "@/components/page";
import { Button } from "@/components/ui/button";
import { errorText } from "@/lib/desktop";
import { subscriptions, type Subscription, type SubscriptionID } from "@/lib/providers";
import { cn } from "@/lib/utils";
import { usePresentation } from "@/presentation";

function OwnedSubscriptionCard({ id, icon: Icon, label, summary }: Subscription & {
  summary: { count: number; warnings: number };
}) {
  const { t } = usePresentation();
  const iconTransition = useSubscriptionIconTransition(id);
  return (
    <Link to={`/${id}`} viewTransition className="card-surface focus-outline flex h-20 items-center gap-3 pr-4 pl-3 hover:bg-muted">
      <span aria-hidden className={cn("inline-flex size-7 shrink-0 items-center justify-center", iconTransition && "vt-subscription-icon")}>
        <Icon size={28} />
      </span>
      <span className="min-w-0 flex-1">
        <span className="card-title block">{label}</span>
        <span className="mt-1 block text-xs text-muted-foreground">
          {t(summary.count === 1 ? "1 个账号" : "{count} 个账号", { count: summary.count })}
          {summary.warnings > 0 && <span className="text-destructive-foreground"> · {t(summary.warnings === 1 ? "1 个需重新授权" : "{count} 个需重新授权", { count: summary.warnings })}</span>}
        </span>
      </span>
      <CaretRightIcon size={16} className="text-muted-foreground" />
    </Link>
  );
}

export function SubscriptionIndex() {
  const { t } = usePresentation();
  const { services, accounts, sources } = useDirectory();
  const owned = services.flatMap(({ summary, ...service }) => summary?.count ? [{ ...service, summary }] : []);
  const available = services.filter(({ summary, query }) => summary?.count === 0 && !query.isError);
  const queries = [accounts, sources];
  const failure = queries.find((query) => query.isError);

  return (
    <div className="flex flex-col gap-6">
      {failure ? (
        <ReadStatus page retry={() => queries.forEach((query) => {
          if (query.isError) void query.refetch();
        })}>{errorText(failure.error)}</ReadStatus>
      ) : queries.some((query) => query.isPending) ? (
        <ReadStatus page>{t("正在读取账号…")}</ReadStatus>
      ) : null}
      {owned.length > 0 && (
        <section className="first:mt-3">
          <h2 className="page-row section-title mb-4">{t("我的订阅")}</h2>
          <div className="content-grid -ml-3">
            {owned.map((item) => (
              <OwnedSubscriptionCard key={item.id} {...item} />
            ))}
          </div>
        </section>
      )}
      {available.length > 0 && (
        <section className="first:mt-3">
          <h2 className="page-row section-title mb-4">{t("添加订阅")}</h2>
          <div className="content-grid -ml-3 gap-y-1">
            {available.map(({ id, icon: Icon, label }) => (
              <Link key={id} to={`/${id}`} aria-label={t("添加 {name} 账号", { name: label })}
                className="focus-outline flex h-13 items-center gap-3 rounded-lg pr-4 pl-3 text-sm font-medium hover:bg-accent">
                <span aria-hidden><Icon size={20} /></span>
                <span className="flex-1">{label}</span>
                <PlusIcon size={16} className="text-muted-foreground" />
              </Link>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}

export function SubscriptionHeader({ page, children }: { page: SubscriptionID; children: ReactNode }) {
  const { t } = usePresentation();
  const { pins, toggle, saving } = useDirectory();
  const { icon: Icon, label } = subscriptions.find(({ id }) => id === page)!;
  const pinned = pins.includes(page);
  const iconTransition = useSubscriptionIconTransition(page);
  return (
    <PageHeader navigation={(
      <>
        <Link to="/subscriptions" viewTransition
          className="group shrink-0 rounded-full text-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-foreground">
          <motion.span
            className="flex h-8 items-center gap-1.5 rounded-full bg-foreground/[0.07] px-3 whitespace-nowrap text-foreground group-hover:bg-foreground/[0.12] motion-safe:transition-transform motion-safe:duration-100 motion-safe:group-active:scale-[0.97]"
            whileHover="hover"
          >
            <motion.span
              aria-hidden
              className="motion-reduce:transform-none!"
              variants={{ hover: { x: [0, -3, 0] } }}
              transition={{ duration: 0.2, ease: "easeInOut" }}
            >
              <ArrowLeftIcon size={16} weight="bold" />
            </motion.span>
            {t("全部订阅")}
          </motion.span>
        </Link>
        <Button variant="ghost" className="ml-auto text-muted-foreground hover:text-foreground"
          type="button" disabled={saving} aria-pressed={pinned} onClick={() => toggle(page)}
          aria-label={t(pinned ? "取消固定" : "固定到侧栏")} title={t(pinned ? "取消固定" : "固定到侧栏")}>
          <PushPinIcon weight={pinned ? "fill" : "regular"} />{t(pinned ? "已固定" : "固定到侧栏")}
        </Button>
      </>
    )}>
      <span aria-hidden className={cn("inline-flex size-7 shrink-0 items-center justify-center", iconTransition && "vt-subscription-icon")}>
        <Icon size={28} />
      </span>
      <h1 className="page-title mr-auto">{label}</h1>
      {children}
    </PageHeader>
  );
}
