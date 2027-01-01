import { useLayoutEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Trash } from "kubai-icons-react/duotone";
import { Button } from "@/components/ui/button";
import { DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Switch } from "@/components/ui/switch";
import { addSilentToast } from "@/components/ui/toast";
import { pluginAPI, useReloadPlugins, type Listing } from "@/lib/plugins";
import { usePresentation } from "@/presentation";
import { PluginError, PluginLogo, useSummary } from "./common";
import { ConfirmChange } from "./manage";
import { OptionsEditor, usePluginOptions } from "./options";
import "./configure.css";

function PluginInfo({ item }: { item: Listing }) {
  const { t } = usePresentation();
  const description = useSummary(item);
  const split = item.package.lastIndexOf("/") + 1;
  return (
    <>
      {description && <DialogDescription>{description}</DialogDescription>}
      <dl className="detail-meta-grid">
        <div>
          <dt className="caption soft">{t("来源")}</dt>
          <dd className="mt-0.5">{item.local ? t("本地") : t("Magpie 社区")}</dd>
        </div>
        <div>
          <dt className="caption soft">{t("版本")}</dt>
          <dd className="mt-0.5 wrap-anywhere">v{item.version}</dd>
        </div>
        <div className="col-span-2 min-w-0">
          <dt className="caption soft">{t("包名")}</dt>
          <dd className="mt-1 plugin-identifier wrap-anywhere select-text">
            {item.package.slice(0, split)}<span className="inline-block max-w-full">{item.package.slice(split)}</span>
          </dd>
        </div>
      </dl>
    </>
  );
}

export function Configure({ item, close, removing, remove, cancelRemove }: {
  item: Listing;
  close: () => void;
  removing: boolean;
  remove: () => void;
  cancelRemove: () => void;
}) {
  const { t } = usePresentation();
  const reload = useReloadPlugins();
  const form = useRef<HTMLDivElement>(null);
  const [auto, setAuto] = useState(item.auto);
  const [submitted, setSubmitted] = useState(false);
  const state = usePluginOptions(item);
  const wide = state.heading !== null;
  const save = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      await pluginAPI.SavePlugin(item.package, state.options.trim(), auto);
      await reload();
    },
    onSuccess: () => {
      close();
      addSilentToast({ title: t("已保存"), type: "success" });
    },
  });

  useLayoutEffect(() => {
    if (save.isError && !wide) {
      form.current?.querySelector(".plugin-management > [role=alert]:last-child")?.scrollIntoView({ block: "nearest" });
    }
  }, [removing, save.isError, wide]);

  if (removing) return <ConfirmChange item={item} mode="remove" close={close} cancel={cancelRemove} />;

  function submit() {
    setSubmitted(true);
    if (state.error) {
      requestAnimationFrame(() => {
        const field = form.current?.querySelector<HTMLElement>('[aria-invalid="true"]');
        const details = field?.closest("details");
        if (details) details.open = true;
        field?.focus();
      });
      return;
    }
    save.mutate();
  }
  return (
    <>
      <div
        ref={form}
        className={wide ? "plugin-settings body-copy detail-layout" : "plugin-settings body-copy detail-compact p-6"}
        onChange={() => {
          if (save.isError) save.reset();
        }}
      >
        <aside className="detail-aside">
          <DialogTitle className="plugin-identity flex shrink-0 items-center gap-3">
            <PluginLogo item={item} morph="dialog" />
            <span data-morph-modal-title="" className="min-w-0 wrap-anywhere">{item.name}</span>
          </DialogTitle>
          <div className="plugin-management">
            <PluginInfo item={item} />
            {item.error && <PluginError error={{ code: "PLUGIN_ERROR", params: { reason: item.error } }} />}
            {!item.local && (
              <label className="flex cursor-pointer items-center justify-between gap-3">
                {t("自动更新")}
                <Switch aria-label={t("自动更新")} checked={auto} disabled={!item.enabled} onCheckedChange={setAuto} />
              </label>
            )}
            {!wide && save.isError && <PluginError error={save.error} />}
          </div>
        </aside>
        {wide && (
          <section className="plugin-editor">
            <h3 className="card-title flex min-h-9 items-center pe-8">{state.heading}</h3>
            <div className="plugin-fields">
              <OptionsEditor state={state} submitted={submitted} />
            </div>
            {submitted && state.error && <PluginError error={state.error} />}
            {save.isError && <PluginError error={save.error} />}
          </section>
        )}
      </div>
      <DialogFooter className="flex-row items-center justify-between sm:justify-between">
        <Button
          variant="ghost"
          size="sm"
          className="-ms-2 text-destructive-foreground"
          disabled={save.isPending}
          onClick={remove}
        >
          <Trash size={14} trigger="auto" />{t("卸载")}
        </Button>
        <div className="flex items-center gap-2">
          <Button variant="outline" disabled={save.isPending} onClick={close}>{t("取消")}</Button>
          <Button loading={save.isPending} onClick={submit}>{t("保存")}</Button>
        </div>
      </DialogFooter>
    </>
  );
}
