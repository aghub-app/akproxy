import { ArrowLeftIcon, CaretRightIcon, PlusIcon, PushPinIcon } from "@phosphor-icons/react";
import { motion } from "motion/react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { useDirectory } from "@/app/directory";
import { Button } from "@/components/ui/button";
import { errorText } from "@/lib/desktop";
import { subscriptions, type SubscriptionID } from "@/lib/providers";
import { usePresentation } from "@/presentation";

export function ReadError({ error, retry }: { error: unknown; retry: () => void }) {
  const { t, locale } = usePresentation();
  return <div role="alert" className="flex items-center gap-3 text-sm">
    <p className="min-w-0 break-words">{errorText(error, locale)}</p>
    <Button variant="outline" size="sm" onClick={retry}>{t("重试")}</Button>
  </div>;
}

export function SubscriptionIndex() {
  const { t } = usePresentation();
  const { services, accounts, sources } = useDirectory();
  const owned = services.flatMap(({ summary, ...service }) => summary?.count ? [{ ...service, summary }] : []);
  const available = services.filter(({ summary, query }) => summary?.count === 0 && !query.isError);
  const queries = [accounts, sources];
  const failure = queries.find((query) => query.isError);

  return (
    <div className="-mt-3 flex flex-col gap-7">
      {failure ? (
        <ReadError error={failure.error} retry={() => queries.forEach((query) => {
          if (query.isError) void query.refetch();
        })} />
      ) : queries.some((query) => query.isPending) ? (
        <p className="text-sm text-muted-foreground">{t("正在读取账号…")}</p>
      ) : null}
      {owned.length > 0 && (
        <section>
          <h2 className="mb-2 text-lg font-semibold leading-9 tracking-tight">{t("我的订阅")}</h2>
          <div className="-ml-3 grid grid-cols-2 gap-3">
            {owned.map(({ id, icon: Icon, label, summary }) => (
              <Link key={id} to={`/${id}`} className="flex h-20 min-w-0 items-center gap-3 rounded-2xl bg-muted/70 pr-4 pl-3 hover:bg-muted focus-visible:outline-2 focus-visible:outline-ring">
                <span aria-hidden><Icon size={28} /></span>
                <span className="min-w-0 flex-1">
                  <span className="block text-[15px] leading-[22px] font-semibold tracking-[-.1px]">{label}</span>
                  <span className="mt-[3px] block text-xs leading-[18px] text-muted-foreground">
                    {t(summary.count === 1 ? "1 个账号" : "{count} 个账号", { count: summary.count })}
                    {summary.warnings > 0 && <span className="text-red-700 dark:text-red-400"> · {t(summary.warnings === 1 ? "1 个需重新授权" : "{count} 个需重新授权", { count: summary.warnings })}</span>}
                  </span>
                </span>
                <CaretRightIcon size={16} className="text-muted-foreground" />
              </Link>
            ))}
          </div>
        </section>
      )}
      {available.length > 0 && (
        <section>
          <h2 className="mb-1 text-lg font-semibold leading-9 tracking-tight">{t("添加订阅")}</h2>
          <div className="-ml-3 grid grid-cols-2 gap-x-3 gap-y-1">
            {available.map(({ id, icon: Icon, label }) => (
              <Link key={id} to={`/${id}`} aria-label={t("添加 {name} 账号", { name: label })}
                className="flex h-13 items-center gap-3 rounded-lg pr-4 pl-3 text-sm font-[460] hover:bg-accent/70 focus-visible:outline-2 focus-visible:outline-ring">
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
  return (
    <div className="sticky top-0 z-10 -mt-6 shrink-0 bg-background pt-6">
      <div className="-mr-2 mb-[23px] flex items-center justify-between text-[13px] text-muted-foreground">
        <Link to="/subscriptions"
          className="group shrink-0 rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-foreground">
          <motion.span
            className="flex h-[30px] items-center gap-1.5 rounded-full bg-foreground/[0.07] px-3 font-medium whitespace-nowrap text-foreground group-hover:bg-foreground/[0.12] motion-safe:transition-transform motion-safe:duration-100 motion-safe:group-active:scale-[0.97]"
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
        <button className="flex h-[30px] cursor-pointer items-center gap-1.5 rounded-md px-2 hover:bg-accent hover:text-foreground"
          type="button" disabled={saving} aria-pressed={pinned} onClick={() => toggle(page)}
          aria-label={t(pinned ? "取消固定" : "固定到侧栏")} title={t(pinned ? "取消固定" : "固定到侧栏")}>
          <PushPinIcon size={15} weight={pinned ? "fill" : "regular"} />{t(pinned ? "已固定" : "固定到侧栏")}
        </button>
      </div>
      <div className="mb-[19px] flex flex-wrap items-center gap-2">
        <span aria-hidden><Icon size={27} /></span>
        <h1 className="mr-auto ml-0.5 text-xl font-semibold tracking-tight">{label}</h1>
        {children}
      </div>
    </div>
  );
}
