import { useMutation } from "@tanstack/react-query";
import { Check, ChevronRight } from "kubai-icons-react/line";
import { Switch } from "@/components/ui/switch";
import { pluginAPI, useReloadPlugins, type Listing } from "@/lib/plugins";
import { usePresentation } from "@/presentation";
import { categories, categoryOf, type Entry } from "./catalog";
import { PluginLogo, useSummary } from "./common";

type Open = (item: Listing) => void;

export function InstalledList({ entries, open, disable, hiddenKey }: {
  entries: Entry[];
  open: Open;
  disable: Open;
  hiddenKey: string | null;
}) {
  const { t } = usePresentation();
  return categories.map((kind) => {
    const group = entries.filter((e) => categoryOf(e.item) === kind);
    if (!group.length) return null;
    return (
      <section className="plugin-collection" key={kind}>
        <h2>{kind === "provider" ? t("供应商") : t("网关重写")}</h2>
        <div className="card-surface overflow-hidden">
          {group.map((e) => (
            <Row key={e.item.package} entry={e} open={open} disable={disable} hidden={hiddenKey === e.item.package} />
          ))}
        </div>
      </section>
    );
  });
}

function Row({ entry, open, disable, hidden }: { entry: Entry; open: Open; disable: Open; hidden: boolean }) {
  const { item, summary } = entry;
  const { t } = usePresentation();
  const reload = useReloadPlugins();
  const description = useSummary(item);
  const toggle = useMutation({
    mutationFn: (on: boolean) => pluginAPI.EnablePlugin(item.package, on),
    onSuccess: reload,
  });
  return (
    <div className={hidden ? "plugin-entry invisible" : "plugin-entry"} data-morph-card={item.package}>
      <button className="plugin-left focus-outline" data-sound="none" onClick={() => open(item)}>
        <PluginLogo item={item} morph="card" />
        <span className="min-w-0">
          <strong>
            <span data-morph-title={item.package} className="inline-block max-w-full align-bottom">{item.name}</span>
            <ChevronRight size={13} className="plugin-hint" trigger="none" />
          </strong>
          <span className="plugin-explain line-clamp-2">
            {item.error ? t("加载失败，点击查看详情") : summary || description}
          </span>
        </span>
      </button>
      <Switch
        aria-label={t("启用 {name}", { name: item.name })}
        checked={item.enabled}
        disabled={toggle.isPending}
        onCheckedChange={(on) => {
          if (!on && item.services?.some((s) => s.account)) disable(item);
          else toggle.mutate(on);
        }}
      />
    </div>
  );
}

export function PluginStore({ entries, open }: { entries: Entry[]; open: Open }) {
  return (
    <div className="plugin-store">
      {[...entries].sort((a, b) => a.rank - b.rank || a.item.name.localeCompare(b.item.name)).map((e) =>
        <StoreCard key={e.item.package} entry={e} open={open} />,
      )}
    </div>
  );
}

function StoreCard({ entry: { item, summary }, open }: { entry: Entry; open: Open }) {
  const { t } = usePresentation();
  const description = useSummary(item);
  return (
    <button
      className="card-surface plugin-store-card"
      aria-label={item.installed ? t("配置 {name}", { name: item.name }) : t("安装 {name}", { name: item.name })}
      onClick={() => open(item)}
    >
      <PluginLogo item={item} size={24} />
      <strong>{item.name}</strong>
      {item.installed ? (
        <span className="plugin-acquired"><Check size={14} trigger="none" />{t("已安装")}</span>
      ) : (
        <span className="action action-compact action-outline plugin-install">{t("安装")}</span>
      )}
      <span className="plugin-explain line-clamp-2">{summary || description}</span>
    </button>
  );
}
