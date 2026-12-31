import { useLayoutEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Trash } from "kubai-icons-react/duotone";
import { ChevronDown } from "kubai-icons-react/line";
import { Button } from "@/components/ui/button";
import { DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Switch } from "@/components/ui/switch";
import { addSilentToast } from "@/components/ui/toast";
import { pluginAPI, useReloadPlugins, type Listing } from "@/lib/plugins";
import { usePresentation } from "@/presentation";
import { PluginError, PluginLogo, useSummary } from "./common";
import { ConfirmChange, HostEditor, HostList, splitHosts } from "./manage";
import { OptionsEditor, usePluginOptions } from "./options";
import "./configure.css";

// Match the desktop grant rules in internal/plugins/directory.go.
const dnsHost = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;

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
  const advanced = useRef<HTMLDivElement>(null);
  const [auto, setAuto] = useState(item.auto);
  const [access, setAccess] = useState<"closed" | "read" | "edit">("closed");
  const [hostsText, setHostsText] = useState<string>();
  const [submitted, setSubmitted] = useState(false);
  const state = usePluginOptions(item);
  const provider = item.kind !== "middleware";
  const wide = state.heading !== null;
  const hosts = hostsText === undefined ? (item.hosts ?? []) : splitHosts(hostsText);
  const invalidHost = hosts.some((h) => h.length > 253 || !dnsHost.test(h) || h.endsWith(".localhost"));
  const hostError = !provider ? null : hosts.length > 64
    ? t("最多允许 64 个域名。")
    : invalidHost
      ? t("请填写有效域名，不要包含协议或路径。")
      : null;
  const save = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      await pluginAPI.SavePlugin(item.package, state.options.trim(), hosts, auto);
      await reload();
    },
    onSuccess: () => {
      close();
      addSilentToast({ title: t("已保存"), type: "success" });
    },
  });

  const showHostError = submitted && !!hostError;
  useLayoutEffect(() => {
    if (save.isError && !wide) {
      form.current?.querySelector(".plugin-management > [role=alert]:last-child")?.scrollIntoView({ block: "nearest" });
    } else if (access !== "closed") {
      advanced.current?.scrollIntoView({ block: "nearest" });
    }
  }, [access, showHostError, removing, save.isError, wide]);

  if (removing) return <ConfirmChange item={item} mode="remove" close={close} cancel={cancelRemove} />;

  function submit() {
    setSubmitted(true);
    if (hostError) setAccess("edit");
    if (hostError || state.error) {
      // Wait for a collapsed host editor to open and invalid fields to render.
      requestAnimationFrame(() => {
        form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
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
            <PluginLogo item={item} />
            <span className="min-w-0 wrap-anywhere">{item.name}</span>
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
            {provider && (
              <div ref={advanced}>
                <button
                  className="caption soft flex items-center gap-1 hover:text-foreground"
                  aria-expanded={access !== "closed"}
                  onClick={() => setAccess(access === "closed" ? "read" : "closed")}
                >
                  {t("高级")}
                  <ChevronDown size={13} className={access !== "closed" ? "rotate-180" : undefined} />
                </button>
                {access !== "closed" && (
                  <div className="mt-3">
                    {access === "read" ? (
                      <div className="plugin-access-preview">
                        <span className="caption soft">{t("允许访问的域名")}</span>
                        <div className="plugin-identifier"><HostList hosts={hosts} /></div>
                        <Button variant="ghost" size="xs" className="-my-1 -me-1" onClick={() => setAccess("edit")}>
                          {t("编辑")}
                        </Button>
                      </div>
                    ) : (
                      <HostEditor
                        settings
                        value={hostsText ?? hosts.join("\n")}
                        invalid={showHostError}
                        change={setHostsText}
                      />
                    )}
                    {showHostError && <PluginError error={hostError} />}
                  </div>
                )}
              </div>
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
