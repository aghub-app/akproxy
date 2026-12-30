import { useCallback, useEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useNavigate } from "react-router";
import { ChevronRight } from "kubai-icons-react/line";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { Dialog, DialogPopup } from "@/components/ui/dialog";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { toastManager } from "@/components/ui/toast";
import { ReadStatus } from "@/components/page";
import { usePresentation } from "@/presentation";
import { contains, pluginAPI, usePlugins, useReloadPlugins, type Listing } from "@/lib/plugins";
import { PluginLogo, SearchBox, useSummary } from "./common";
import { Review, ConfirmChange, Configure } from "./manage";

type Selection = { item: Listing; mode: "review" | "configure" | "disable" | "remove" };

const setupAfterInstall = new Set([
  "@magpie-community/middleware-model-map",
  "@magpie-community/middleware-system-prompt",
]);

export function PluginsPage() {
  const { t } = usePresentation();
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState("provider");
  const [selection, setSelection] = useState<Selection | null>(null);
  const { entries, local, catalog } = usePlugins(true);
  const navigate = useNavigate();
  const gateway = kind === "middleware";
  const setupToast = useRef<string | null>(null);
  const dismissSetup = useCallback(() => {
    if (setupToast.current) toastManager.close(setupToast.current);
    setupToast.current = null;
  }, []);
  useEffect(() => dismissSetup, [gateway, dismissSetup]);
  function select(next: Selection | null) {
    dismissSetup();
    setSelection(next);
  }
  const close = () => select(null);
  const filtered = entries.filter((item) => (item.kind === kind || item.kind === "dual") && contains(item, query));
  const failure = local.isError ? local : catalog.isError ? catalog : null;
  function installed(item: Listing) {
    close();
    const configure = gateway && setupAfterInstall.has(item.package);
    const canAdd = !gateway && item.services?.some((s) => s.active && !s.account);
    const id = toastManager.add({
      type: "success",
      title: t("已安装 {name}", { name: item.name }),
      actionProps: configure || canAdd
        ? {
            children: configure ? t("去配置") : t("添加订阅"),
            onClick: () => {
              if (configure) return select({ item, mode: "configure" });
              toastManager.close(id);
              void navigate("/subscriptions?add=1&plugin=" + encodeURIComponent(item.package));
            },
          }
        : undefined,
    });
    if (configure) setupToast.current = id;
  }
  return (
    <>
      <div className="page-header">
        <div className="page-row plugin-tools">
          <SegmentedControl aria-label={t("插件分类")} value={kind} onValueChange={setKind}>
            <SegmentedControlItem value="provider">{t("供应商")}</SegmentedControlItem>
            <SegmentedControlItem value="middleware">{t("网关重写")}</SegmentedControlItem>
          </SegmentedControl>
          <SearchBox value={query} onChange={setQuery} placeholder={t("搜索插件")} />
        </div>
      </div>
      {failure && (
        <div className="mb-4">
          <ReadStatus
            title={failure === catalog ? t("插件目录暂时无法更新") : undefined}
            error={failure.error}
            retry={() => void failure.refetch()}
          />
        </div>
      )}
      {[true, false].map((installed) => {
        const items = filtered.filter((x) => x.installed === installed);
        return (
          items.length > 0 && (
            <section key={String(installed)} className="plugin-collection">
              <h2>{installed ? t("已安装") : t("发现")}</h2>
              <div className="card-surface overflow-hidden">
                {items.map((item) => (
                  <Row key={item.package} item={item} select={select} />
                ))}
              </div>
            </section>
          )
        );
      })}
      {!filtered.length && !failure && (
        <p className="plugin-blank">
          {local.isPending || catalog.isFetching ? t("正在加载") : t("没有找到匹配的插件")}
        </p>
      )}
      <Dialog
        open={!!selection}
        onOpenChange={(v) => {
          if (!v) close();
        }}
      >
        <DialogPopup className="plugin-dialog max-w-md" closeProps={{ "aria-label": t("关闭") }}>
          {selection &&
            (selection.mode === "review" ? (
              <Review item={selection.item} fromGateway={gateway} back={close} done={installed} />
            ) : selection.mode === "configure" ? (
              <Configure
                item={selection.item}
                close={close}
                remove={() => select({ ...selection, mode: "remove" })}
              />
            ) : (
              <ConfirmChange item={selection.item} mode={selection.mode} close={close} />
            ))}
        </DialogPopup>
      </Dialog>
    </>
  );
}

function Row({ item, select }: { item: Listing; select: (v: Selection) => void }) {
  const { t } = usePresentation();
  const reload = useReloadPlugins();
  const summary = useSummary(item);
  const toggle = useMutation({
    mutationFn: (on: boolean) => pluginAPI.EnablePlugin(item.package, on),
    onSuccess: reload,
  });
  const open = () => select({ item, mode: item.installed ? "configure" : "review" });
  return (
    <div className="plugin-entry">
      <button className="plugin-left focus-outline" onClick={open}>
        <PluginLogo item={item} />
        <span className="min-w-0">
          <strong>
            {item.name}
            <ChevronRight size={13} className="plugin-hint" trigger="none" />
          </strong>
          <span className="plugin-explain line-clamp-2">{item.error ? t("加载失败，点击查看详情") : summary}</span>
        </span>
      </button>
      {item.installed ? (
        <Switch
          aria-label={t("启用 {name}", { name: item.name })}
          checked={item.enabled}
          disabled={toggle.isPending}
          onCheckedChange={(on) => {
            if (!on && item.services?.some((p) => p.account)) select({ item, mode: "disable" });
            else toggle.mutate(on);
          }}
        />
      ) : (
        <Button variant="outline" size="sm" aria-label={t("安装 {name}", { name: item.name })} onClick={open}>
          {t("安装")}
        </Button>
      )}
    </div>
  );
}
