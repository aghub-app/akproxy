import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { Puzzle, Store } from "kubai-icons-react/duotone";
import { ArrowLeft, ArrowRight } from "kubai-icons-react/line";
import { SelectionIndicator } from "@/components/selection-indicator";
import { Button } from "@/components/ui/button";
import { Dialog, DialogPopup } from "@/components/ui/dialog";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { toastManager } from "@/components/ui/toast";
import { ReadStatus } from "@/components/page";
import { useCardMorph } from "@/hooks/use-card-morph";
import { usePresentation } from "@/presentation";
import type { Listing } from "@/lib/plugins";
import { InstalledList, PluginStore } from "./browser";
import { SearchBox } from "./common";
import { usePluginBrowser } from "./use-plugin-browser";
import { Review, ConfirmChange } from "./manage";
import { Configure } from "./configure";

type Confirmation = { item: Listing; mode: "review" | "disable" };

const setupAfterInstall = new Set([
  "@magpie-community/middleware-model-map",
  "@magpie-community/middleware-system-prompt",
]);

export function PluginsPage() {
  const { t } = usePresentation();
  const { header, view, store, navigate, query, search, failure, visible, installed, loading } = usePluginBrowser();
  const details = useCardMorph<Listing>((item) => item.package);
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null);
  const [removing, setRemoving] = useState(false);
  const go = useNavigate();
  const gateway = view === "middleware";
  const setupToast = useRef<string | null>(null);
  const dismissSetup = useCallback(() => {
    if (setupToast.current) toastManager.close(setupToast.current);
    setupToast.current = null;
  }, []);
  useEffect(() => dismissSetup, [view, dismissSetup]);
  function open(item: Listing) {
    dismissSetup();
    if (item.installed) details.open(item);
    else setConfirmation({ item, mode: "review" });
  }
  const closeConfirmation = () => setConfirmation(null);
  const closeSettings = () => {
    details.close({ instant: removing || store });
    setRemoving(false);
  };
  const dismissSettings = () => {
    if (removing) setRemoving(false);
    else closeSettings();
  };
  function onInstalled(item: Listing) {
    closeConfirmation();
    const configure = gateway && setupAfterInstall.has(item.package);
    const canAdd = !gateway && item.services?.some((s) => s.active && !s.account);
    const id = toastManager.add({
      type: "success",
      title: t("已安装 {name}", { name: item.name }),
      actionProps: configure || canAdd
        ? {
            children: configure ? t("去配置") : t("添加订阅"),
            onClick: () => {
              if (configure) return open(item);
              toastManager.close(id);
              void go("/subscriptions?add=1&plugin=" + encodeURIComponent(item.package));
            },
          }
        : undefined,
    });
    if (configure || canAdd) setupToast.current = id;
  }
  const placeholder = store ? (gateway ? t("搜索网关重写") : t("搜索供应商")) : t("搜索已安装插件");
  return (
    <>
      <div ref={header} className="page-header plugin-header">
        {view && (store || installed.length > 0) && (
          <div className="page-row plugin-tools">
            {store ? (
              <div className="plugin-store-nav">
                <Button variant="ghost" size="sm" onClick={() => navigate("installed")}>
                  <ArrowLeft trigger="none" />{t("已安装")}
                </Button>
                <SegmentedControl
                  className="plugin-category"
                  aria-label={t("插件分类")}
                  value={view}
                  onValueChange={(kind) => navigate(kind === "middleware" ? "middleware" : "provider")}
                >
                  <SelectionIndicator value={view} selector='[role="radio"][aria-checked="true"]' />
                  <SegmentedControlItem value="provider">{t("供应商")}</SegmentedControlItem>
                  <SegmentedControlItem value="middleware">{t("网关重写")}</SegmentedControlItem>
                </SegmentedControl>
              </div>
            ) : (
              <Button onClick={() => navigate("provider")}><Store trigger="none" />{t("插件商城")}</Button>
            )}
            <SearchBox value={query} onChange={search} placeholder={placeholder} />
          </div>
        )}
      </div>
      {failure && (
        <div className="mb-4">
          <ReadStatus
            title={store ? t("插件目录暂时无法更新") : undefined}
            error={failure.error}
            retry={() => void failure.refetch()}
          />
        </div>
      )}
      <div className="plugin-browser" key={view}>
        {view && visible.length > 0 ? (
          store ? (
            <PluginStore entries={visible} open={open} />
          ) : (
            <InstalledList
              entries={visible}
              hiddenKey={details.canMorph ? details.activeKey : null}
              open={open}
              disable={(item) => setConfirmation({ item, mode: "disable" })}
            />
          )
        ) : !failure && (
          <div className="plugin-empty">
            {loading ? <ReadStatus>{t("正在加载")}</ReadStatus> : !store && !installed.length ? (
              <>
                <Puzzle size={38} trigger="none" />
                <h2 className="section-title">{t("还没有安装插件")}</h2>
                <Button variant="outline" onClick={() => navigate("provider")}>{t("浏览插件商城")}</Button>
              </>
            ) : !store ? (
              <>
                <h2 className="section-title">{t("已安装的插件里没有找到")}</h2>
                <Button variant="outline" onClick={() => navigate("provider", true)}>
                  {t("去商城搜索")}<ArrowRight trigger="none" />
                </Button>
              </>
            ) : query.trim() ? (
              <>
                <h2 className="section-title">{t("没有找到匹配的插件")}</h2>
                <Button variant="outline" onClick={() => search("")}>{t("清空搜索")}</Button>
              </>
            ) : (
              <ReadStatus>{t("暂无可安装的插件")}</ReadStatus>
            )}
          </div>
        )}
      </div>
      <Dialog open={!!confirmation} onOpenChange={(v) => { if (!v) closeConfirmation(); }}>
        <DialogPopup className="plugin-dialog max-w-md" closeProps={{ "aria-label": t("关闭") }}>
          {confirmation && (confirmation.mode === "review" ? (
            <Review item={confirmation.item} back={closeConfirmation} done={onInstalled} />
          ) : (
            <ConfirmChange item={confirmation.item} mode="disable" close={closeConfirmation} />
          ))}
        </DialogPopup>
      </Dialog>
      {/* The installed view removes the popup during the native snapshot.
          The store keeps it mounted for Base UI's own exit animation. */}
      {(store || details.active) && (
        <Dialog open={!!details.active} onOpenChange={(v) => { if (!v) dismissSettings(); }}>
          <DialogPopup
            morph={!store && details.canMorph}
            className="plugin-dialog max-w-md"
            initialFocus={false}
            closeProps={{ "aria-label": t("关闭") }}
          >
            {details.active && (
              <Configure
                item={details.active}
                close={closeSettings}
                removing={removing}
                remove={() => setRemoving(true)}
                cancelRemove={dismissSettings}
              />
            )}
          </DialogPopup>
        </Dialog>
      )}
    </>
  );
}
