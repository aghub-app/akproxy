import { ArrowLeft, ArrowRight, ChevronRight, Download } from "kubai-icons-react/line";
import { useDirectory } from "@/app/directory";
import { ReadStatus } from "@/components/page";
import { DialogHeader, DialogTitle, DialogDescription } from "@/components/ui/dialog";
import { usePresentation } from "@/presentation";
import { isServer } from "@/lib/runtime";
import { choiceName, contains, providerChoices, usePlugins, type Choice } from "@/lib/plugins";
import { PluginLogo, SearchBox } from "./common";

type BuiltIn = ReturnType<typeof useDirectory>["services"][number];

function ServiceLabel({ name, source }: { name: string; source?: string }) {
  return (
    <span className="min-w-0 flex-1">
      <span className="field-label block truncate">{name}</span>
      {source && <span className="caption soft block wrap-anywhere">{source}</span>}
    </span>
  );
}

export function ServicePicker({
  active,
  loginActive,
  select,
  pick,
  query,
  setQuery,
  more,
  setMore,
}: {
  active: boolean;
  loginActive: boolean;
  select: (s: BuiltIn) => void;
  pick: (c: Choice) => void;
  query: string;
  setQuery: (s: string) => void;
  more: boolean;
  setMore: (b: boolean) => void;
}) {
  const { t } = usePresentation();
  const { services } = useDirectory();
  const { entries, catalog, local } = usePlugins(active);
  const q = query.trim().toLowerCase();
  const expanded = more && !q;
  const native = expanded ? [] : services.filter((s) => (s.label + " " + s.id).toLowerCase().includes(q));
  const choices = providerChoices(entries);
  const pending = choices.filter((c) => !c.service?.active);
  const matches = q
    ? choices.filter((c) => contains(c.item, q))
    : expanded
      ? pending
      : choices.filter((c) => c.service?.active);
  const status = local.isError ? local : catalog;
  const nativeNames = new Set(native.map((s) => s.label.toLowerCase()));
  const pluginCounts = new Map<string, number>();
  for (const choice of matches) {
    const name = choiceName(choice).toLowerCase();
    pluginCounts.set(name, (pluginCounts.get(name) ?? 0) + 1);
  }
  function pluginSource(c: Choice) {
    const name = choiceName(c).toLowerCase();
    if ((pluginCounts.get(name) ?? 0) > 1) return c.item.package;
    if (nativeNames.has(name)) return c.item.local ? t("本地") : t("Magpie 社区");
  }
  return (
    <>
      <DialogHeader className="pb-4">
        <DialogTitle>{expanded ? t("更多订阅服务") : t("添加订阅")}</DialogTitle>
        {isServer && <DialogDescription>{t("选择要接入的订阅服务。")}</DialogDescription>}
      </DialogHeader>
      <div className="dialog-body">
        {!isServer && (
          <SearchBox value={query} onChange={setQuery} placeholder={t("搜索订阅服务，如 Cursor、v0")} focus />
        )}
        <div key={String(expanded) + q} className={isServer ? "picker-grid" : "picker-grid plugin-choices mt-3"}>
          {native.map((s) => {
            const { id, icon: Icon, label, summary, sites } = s;
            const count = summary?.count ?? 0;
            return (
              <button
                key={id}
                type="button"
                disabled={sites.length === 1 && loginActive}
                className="picker-service-item"
                onClick={() => select(s)}
              >
                <span aria-hidden className="picker-icon-tile">
                  <Icon size={20} />
                </span>
                <ServiceLabel name={label} source={pluginCounts.has(label.toLowerCase()) ? t("内置") : undefined} />
                {count > 0 && (
                  <span className="caption soft shrink-0 tabular-nums">{t("已接入 {count} 个", { count })}</span>
                )}
                <ArrowRight size={14} trigger="none" className="picker-item-arrow" />
              </button>
            );
          })}
          {matches.map((c) => (
            <button
              key={JSON.stringify([c.item.package, c.service?.id])}
              type="button"
              className="picker-service-item"
              disabled={loginActive}
              onClick={() => pick(c)}
            >
              <PluginLogo item={c.item} size={20} />
              <ServiceLabel name={choiceName(c)} source={pluginSource(c)} />
              {!c.service?.active ? (
                <span className="caption soft flex items-center gap-1 shrink-0">
                  {c.item.installed ? (
                    t("已停用")
                  ) : (
                    <>
                      <Download size={14} />
                      {t("需安装")}
                    </>
                  )}
                </span>
              ) : (
                <>
                  {c.service.account && (
                    <span className="caption soft shrink-0">{t("已接入 {count} 个", { count: 1 })}</span>
                  )}
                  <ArrowRight size={14} trigger="none" className="picker-item-arrow" />
                </>
              )}
            </button>
          ))}
        </div>
        {!isServer && !q && (pending.length > 0 || expanded) && (
          <button type="button" className="plugin-more" onClick={() => setMore(!more)}>
            {expanded ? (
              <>
                <ArrowLeft size={14} />
                {t("返回")}
              </>
            ) : (
              <>
                {t("更多订阅服务")}
                <ChevronRight size={14} />
              </>
            )}
          </button>
        )}
        {(expanded || q || !entries.length) && status.isError && (
          <ReadStatus title={t("插件目录暂时无法更新")} error={status.error} retry={() => void status.refetch()} />
        )}
        {!native.length && !matches.length && !status.isError && (
          <p className="plugin-blank">{status.isFetching ? t("正在加载") : t("没有找到匹配的服务")}</p>
        )}
      </div>
    </>
  );
}
