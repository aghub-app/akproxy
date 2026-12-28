import { useQueryClient } from "@tanstack/react-query";
import { AnimatePresence } from "motion/react";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { AnimatedField } from "@/components/animated-field";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { Select, SelectItem, SelectPopup, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { TabsPanel } from "@/components/ui/tabs";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import { api, type ServiceSettings } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { usePresentation } from "@/presentation";

const strategies = [
  { value: "round-robin", label: "轮询" },
  { value: "weighted-round-robin", label: "加权轮询" },
  { value: "fill-first", label: "填满优先" },
];

const strategyLabels = Object.fromEntries(strategies.map((item) => [item.value, item.label]));

function canPersistService(next: ServiceSettings) {
  if (next.port < 1 || next.port > 65535) {
    return false;
  }
  if (next.listenMode === "custom" && next.customHost.trim() === "") {
    return false;
  }
  return next.clientApiKeys.some((key) => key.trim() !== "");
}

// Service and client keys edit one snapshot. Keep the write queue alive across tab changes.
export function useServiceSettings(initial: ServiceSettings) {
  const { t } = usePresentation();
  const client = useQueryClient();
  const [form, setForm] = useState(initial);
  const latest = useRef(initial);
  const seq = useRef(0);
  const timer = useRef<number | null>(null);
  const writes = useRef(Promise.resolve());

  function write(snapshot: ServiceSettings, onSaved?: () => void) {
    if (!canPersistService(snapshot)) {
      return;
    }
    const id = ++seq.current;
    writes.current = writes.current
      .then(() => api.saveService(snapshot))
      .then(async () => {
        if (id === seq.current) {
          await client.invalidateQueries({ queryKey: ["status"] });
          await client.invalidateQueries({ queryKey: ["home"] });
        }
        onSaved?.();
      })
      .catch((error: unknown) => notifyAppError(error, { client }));
  }

  useEffect(() => () => {
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
      timer.current = null;
      write(latest.current);
    }
  }, []);

  function edit(patch: Partial<ServiceSettings>, immediate = false, onSaved?: () => void) {
    const next = { ...latest.current, ...patch };
    if (patch.clientApiKeys && !next.clientApiKeys.some((key) => key.trim() !== "")) {
      toastManager.add({ title: t("至少保留一把客户端密钥"), type: "error" });
      return;
    }
    latest.current = next;
    setForm(next);
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
      timer.current = null;
    }
    if (immediate) {
      write(next, onSaved);
      return writes.current;
    }
    timer.current = window.setTimeout(() => {
      timer.current = null;
      write(latest.current);
    }, 300);
  }

  return { form, edit };
}

export function ServiceForm({ settings, active }: {
  settings: ReturnType<typeof useServiceSettings>;
  active: boolean;
}) {
  const { t } = usePresentation();
  const { form, edit } = settings;
  const [listenModeUi, setListenModeUi] = useState(form.listenMode);
  const [customHostDraft, setCustomHostDraft] = useState(form.customHost);
  const [customHostError, setCustomHostError] = useState(false);
  const [customHostSaving, setCustomHostSaving] = useState(false);
  const portInvalid = !Number.isInteger(form.port) || form.port < 1 || form.port > 65535;
  const customHostUnchanged =
    form.listenMode === "custom" && customHostDraft.trim() === form.customHost.trim();

  function handleSaveCustomHost(event: FormEvent) {
    event.preventDefault();
    const trimmed = customHostDraft.trim();
    if (!trimmed) {
      setCustomHostError(true);
      return;
    }
    setCustomHostError(false);
    const patch = { listenMode: "custom", customHost: trimmed } as const;
    if (!canPersistService({ ...form, ...patch })) return;
    setCustomHostDraft(trimmed);
    setCustomHostSaving(true);
    void edit(patch, true, () => {
      addSilentToast({ title: t("已保存"), type: "success" });
    })?.finally(() => setCustomHostSaving(false));
  }

  useEffect(() => {
    if (!active && listenModeUi === "custom" && form.listenMode !== "custom") {
      setListenModeUi(form.listenMode);
      setCustomHostDraft(form.customHost);
      setCustomHostError(false);
    }
  }, [active, listenModeUi, form.listenMode, form.customHost]);

  function revertUnsavedCustomHost() {
    if (listenModeUi === "custom" && form.listenMode !== "custom" && !customHostSaving) {
      setListenModeUi(form.listenMode);
      setCustomHostDraft(form.customHost);
      setCustomHostError(false);
    }
  }

  return (
    <TabsPanel value="service" className="flex flex-col gap-5">
      <div className="settings-section">
        <Field
          className="setting-row-column"
          onBlur={(event) => {
            const nextFocus = event.relatedTarget as Node | null;
            if (nextFocus && event.currentTarget.contains(nextFocus)) {
              return;
            }
            if (
              listenModeUi === "custom" &&
              form.listenMode !== "custom" &&
              !customHostSaving &&
              (customHostDraft.trim() === "" || customHostDraft.trim() === form.customHost.trim())
            ) {
              revertUnsavedCustomHost();
            }
          }}
        >
          <div className="setting-row-main">
            <div className="setting-row-copy">
              <FieldLabel>{t("监听范围")}</FieldLabel>
              {listenModeUi === "all" ? (
                <FieldDescription>
                  {t("同一网络上的其他设备也能连接。")}
                </FieldDescription>
              ) : null}
            </div>
            <div className="setting-row-control">
              <SegmentedControl
                size="sm"
                aria-label={t("监听范围")}
                value={listenModeUi}
                onValueChange={(value) => {
                  if (value === "local" || value === "all") {
                    setListenModeUi(value);
                    setCustomHostError(false);
                    edit({ listenMode: value }, true);
                  } else if (value === "custom") {
                    setListenModeUi("custom");
                    setCustomHostError(false);
                  }
                }}
              >
                <SegmentedControlItem value="local">{t("仅本机")}</SegmentedControlItem>
                <SegmentedControlItem value="all">{t("全部接口")}</SegmentedControlItem>
                <SegmentedControlItem value="custom">{t("自定义")}</SegmentedControlItem>
              </SegmentedControl>
            </div>
          </div>
          <AnimatePresence initial={false}>
            {listenModeUi === "custom" ? (
              <AnimatedField key="custom-host">
                {(present) => (
                  <form className="flex flex-col gap-1.5 pt-2.5" onSubmit={handleSaveCustomHost}>
                    <div className="flex items-center gap-2">
                      <Input
                        autoFocus={form.listenMode !== "custom"}
                        className="min-w-0 flex-1"
                        value={customHostDraft}
                        placeholder="192.168.1.8"
                        aria-label={t("自定义地址")}
                        aria-invalid={customHostError || undefined}
                        disabled={!present || customHostSaving}
                        onChange={(event) => {
                          setCustomHostDraft(event.target.value);
                          if (customHostError && event.target.value.trim() !== "") {
                            setCustomHostError(false);
                          }
                        }}
                        onKeyDown={(event) => {
                          if (event.key === "Escape" && form.listenMode !== "custom") {
                            event.preventDefault();
                            revertUnsavedCustomHost();
                          }
                        }}
                      />
                      <Button
                        type="submit"
                        disabled={!present || customHostUnchanged}
                        loading={customHostSaving}
                      >
                        {t("保存")}
                      </Button>
                    </div>
                    {customHostError ? (
                      <p role="alert" className="caption text-destructive-foreground">
                        {t("请填写自定义监听地址")}
                      </p>
                    ) : null}
                  </form>
                )}
              </AnimatedField>
            ) : null}
          </AnimatePresence>
        </Field>
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("端口")}</FieldLabel>
            {portInvalid ? (
              <FieldDescription role="alert" className="text-destructive-foreground">
                {t("请填写 1 到 65535 之间的端口")}
              </FieldDescription>
            ) : null}
          </div>
          <div className="setting-row-control">
            <Input
              type="number"
              className="setting-control-port"
              min={1}
              max={65535}
              step={1}
              aria-invalid={portInvalid || undefined}
              value={form.port || ""}
              onChange={(event) => {
                const raw = event.target.value;
                edit({ port: raw === "" ? 0 : Number(raw) });
              }}
            />
          </div>
        </Field>
      </div>
      <div className="settings-section">
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("出站代理")}</FieldLabel>
          </div>
          <div className="setting-row-control">
            <Input
              className="setting-control-url"
              value={form.proxyUrl}
              placeholder="http://127.0.0.1:7890"
              onChange={(event) => edit({ proxyUrl: event.target.value })}
            />
          </div>
        </Field>
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("路由")}</FieldLabel>
          </div>
          <div className="setting-row-control">
            <Select
              value={form.routingStrategy}
              onValueChange={(value) => {
                if (typeof value === "string") {
                  edit({ routingStrategy: value }, true);
                }
              }}
            >
              <SelectTrigger className="setting-control-select">
                <SelectValue>
                  {(value) => (typeof value === "string" ? t(strategyLabels[value]) : null)}
                </SelectValue>
              </SelectTrigger>
              <SelectPopup>
                {strategies.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {t(item.label)}
                  </SelectItem>
                ))}
              </SelectPopup>
            </Select>
          </div>
        </Field>
        <Field className="setting-row">
          <div className="setting-row-copy">
            <FieldLabel>{t("调试日志")}</FieldLabel>
          </div>
          <div className="setting-row-control">
            <Switch checked={form.debug} onCheckedChange={(checked) => edit({ debug: checked }, true)} />
          </div>
        </Field>
      </div>
    </TabsPanel>
  );
}
