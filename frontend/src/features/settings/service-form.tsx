import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Popover, PopoverPopup } from "@/components/ui/popover";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { Select, SelectItem, SelectPopup, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { TabsPanel } from "@/components/ui/tabs";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import { api, errorText, type ServiceSettings } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { translatedLabel } from "@/lib/i18n";
import { validListenHost, validProxyURL } from "@/lib/service-settings";
import { usePresentation } from "@/presentation";

const strategies = [
  { value: "round-robin", label: "轮询" },
  { value: "weighted-round-robin", label: "加权轮询" },
  { value: "fill-first", label: "填满优先" },
] as const;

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
  const persisted = useRef(initial);
  const seq = useRef(0);
  const timer = useRef<number | null>(null);
  const writes = useRef(Promise.resolve());

  function write(
    snapshot: ServiceSettings,
    onSaved?: () => void,
    onError?: (error: unknown) => void,
  ) {
    if (!canPersistService(snapshot)) {
      return;
    }
    const id = ++seq.current;
    writes.current = writes.current
      .then(async () => {
        try {
          await api.saveService({ ...snapshot, baseKeys: persisted.current.clientKeyEntries });
          persisted.current = snapshot;
        } catch (error) {
          // Keep the draft retryable without rolling back newer edits in the queue.
          if (latest.current === snapshot) {
            const { proxyMode, proxyUrl, listenMode, customHost } = persisted.current;
            latest.current = { ...snapshot, proxyMode, proxyUrl, listenMode, customHost };
            setForm(latest.current);
          }
          throw error;
        }
      })
      .then(async () => {
        if (id === seq.current) {
          await client.invalidateQueries({ queryKey: ["status"] });
          await client.invalidateQueries({ queryKey: ["home"] });
        }
        onSaved?.();
      })
      .catch((error: unknown) => {
        if (onError) {
          onError(error);
        } else {
          notifyAppError(error, { client });
        }
      });
  }

  useEffect(() => () => {
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
      timer.current = null;
      write(latest.current);
    }
  }, []);

  function edit(
    patch: Partial<ServiceSettings>,
    immediate = false,
    onSaved?: () => void,
    onError?: (error: unknown) => void,
  ) {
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
      write(next, onSaved, onError);
      return writes.current;
    }
    timer.current = window.setTimeout(() => {
      timer.current = null;
      write(latest.current);
    }, 300);
  }

  return { form, edit };
}

type ServiceFormProps = {
  settings: ReturnType<typeof useServiceSettings>;
  active: boolean;
};

// A custom address is edited in a compact Popover anchored to the control.
// Only an explicit submit reaches the shared write queue.
function AddressField({ kind, settings: { form, edit }, active }: ServiceFormProps & {
  kind: "listen" | "proxy";
}) {
  const { t, locale } = usePresentation();
  const proxy = kind === "proxy";
  const label = t(proxy ? "出站代理" : "监听范围");
  const title = t(proxy ? "自定义代理地址" : "自定义监听地址");
  const savedMode = proxy ? form.proxyMode : form.listenMode;
  const savedValue = proxy ? form.proxyUrl : form.customHost;
  const controlRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(savedValue);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const mode = open ? "custom" : savedMode;
  const unchanged = savedMode === "custom" && draft.trim() === savedValue.trim();

  function openPopover() {
    setDraft(savedValue);
    setError("");
    setOpen(true);
  }

  function closePopover() {
    setOpen(false);
    setError("");
  }

  useEffect(() => {
    if (!active) closePopover();
  }, [active]);

  function selectMode(next: unknown) {
    if (next === "custom") {
      openPopover();
    } else if (proxy && next === "system") {
      closePopover();
      edit({ proxyMode: "system", proxyUrl: "" }, true);
    } else if (!proxy && (next === "local" || next === "all")) {
      closePopover();
      edit({ listenMode: next }, true);
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = draft.trim();
    if (!trimmed) {
      setError(t(proxy ? "请填写出站代理地址" : "请填写自定义监听地址"));
      return;
    }
    if (proxy && !validProxyURL(trimmed)) {
      setError(t("请填写有效的 HTTP、HTTPS、SOCKS5 或 SOCKS5H 代理地址"));
      return;
    }
    if (!proxy && !validListenHost(trimmed)) {
      setError(t("请填写有效的 IP 或主机名（不含端口）"));
      return;
    }
    const patch: Partial<ServiceSettings> = proxy
      ? { proxyMode: "custom", proxyUrl: trimmed }
      : { listenMode: "custom", customHost: trimmed };
    if (saving || unchanged) return;
    if (!canPersistService({ ...form, ...patch })) {
      setError(t("请先填写 1 到 65535 之间的端口"));
      return;
    }
    setDraft(trimmed);
    setSaving(true);
    void edit(
      patch,
      true,
      () => {
        closePopover();
        addSilentToast({ title: t("已保存"), type: "success" });
      },
      (err) => {
        setError(errorText(err, locale));
      },
    )?.finally(() => setSaving(false));
  }

  const description = !proxy && mode === "all"
    ? t("同一网络上的其他设备也能连接。")
    : savedMode === "custom" && savedValue
      ? savedValue
      : null;

  return (
    <Field className="setting-row">
      <div className="setting-row-copy">
        <FieldLabel>{label}</FieldLabel>
        {description ? (
          <FieldDescription className={savedMode === "custom" && savedValue && !(!proxy && mode === "all") ? "font-mono" : undefined}>
            {description}
          </FieldDescription>
        ) : null}
      </div>
      <div className="setting-row-control" ref={controlRef}>
        <SegmentedControl size="sm" aria-label={label} value={mode} onValueChange={selectMode}>
          {proxy ? (
            <SegmentedControlItem value="system">{t("跟随系统")}</SegmentedControlItem>
          ) : (
            <>
              <SegmentedControlItem value="local">{t("仅本机")}</SegmentedControlItem>
              <SegmentedControlItem value="all">{t("全部接口")}</SegmentedControlItem>
            </>
          )}
          <SegmentedControlItem
            value="custom"
            onClick={() => {
              if (savedMode === "custom" && !open) {
                openPopover();
              }
            }}
          >
            {t("自定义")}
          </SegmentedControlItem>
        </SegmentedControl>
        <Popover
          open={open}
          onOpenChange={(next) => {
            if (!next && !saving) {
              closePopover();
            }
          }}
        >
          <PopoverPopup align="end" sideOffset={8} flush anchor={controlRef} className="w-80">
            <form onSubmit={submit}>
              <div className="flex flex-col gap-3 p-4">
                <div className="field-label">{title}</div>
                <Field invalid={!!error}>
                  <Input
                    autoFocus
                    size="sm"
                    value={draft}
                    placeholder={proxy ? "http://127.0.0.1:7890" : "192.168.1.8"}
                    aria-label={title}
                    aria-invalid={!!error || undefined}
                    disabled={saving}
                    onChange={(event) => {
                      setDraft(event.target.value);
                      if (error) setError("");
                    }}
                  />
                  {error ? <p role="alert" className="caption text-destructive-foreground">{error}</p> : null}
                </Field>
              </div>
              <div className="popover-actions-sm">
                <Button type="button" size="sm" variant="outline" disabled={saving} onClick={closePopover}>
                  {t("取消")}
                </Button>
                <Button type="submit" size="sm" disabled={unchanged} loading={saving}>
                  {t("保存")}
                </Button>
              </div>
            </form>
          </PopoverPopup>
        </Popover>
      </div>
    </Field>
  );
}

export function ServiceForm({ settings, active }: ServiceFormProps) {
  const { t } = usePresentation();
  const { form, edit } = settings;
  const portInvalid = !Number.isInteger(form.port) || form.port < 1 || form.port > 65535;
  return (
    <TabsPanel value="service" className="flex flex-col gap-5">
      <div className="settings-section">
        <AddressField kind="listen" settings={settings} active={active} />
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
        <AddressField kind="proxy" settings={settings} active={active} />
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
                  {(value) => (typeof value === "string" ? translatedLabel(strategyLabels, value, t) : null)}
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
