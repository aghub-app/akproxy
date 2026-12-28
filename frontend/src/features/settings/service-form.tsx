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
import { validProxyURL } from "@/lib/service-settings";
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
  const persisted = useRef(initial);
  const seq = useRef(0);
  const timer = useRef<number | null>(null);
  const writes = useRef(Promise.resolve());

  function write(snapshot: ServiceSettings, onSaved?: () => void) {
    if (!canPersistService(snapshot)) {
      return;
    }
    const id = ++seq.current;
    writes.current = writes.current
      .then(async () => {
        try {
          await api.saveService(snapshot);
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

type ServiceFormProps = {
  settings: ReturnType<typeof useServiceSettings>;
  active: boolean;
};

// An expanded draft belongs to this row. Only the explicit submit reaches
// the shared write queue, so editing another setting cannot commit a draft.
function AddressField({ kind, settings: { form, edit }, active }: ServiceFormProps & {
  kind: "listen" | "proxy";
}) {
  const { t } = usePresentation();
  const proxy = kind === "proxy";
  const label = t(proxy ? "出站代理" : "监听范围");
  const savedMode = proxy ? form.proxyMode : form.listenMode;
  const savedValue = proxy ? form.proxyUrl : form.customHost;
  const [draft, setDraft] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const mode = draft === null ? savedMode : "custom";
  const value = draft ?? savedValue;
  const unchanged = savedMode === "custom" && value.trim() === savedValue.trim();

  function discardDraft() {
    setDraft(null);
    setError("");
  }

  useEffect(() => {
    if (!active) discardDraft();
  }, [active]);

  function selectMode(next: unknown) {
    if (next === "custom") {
      setDraft(savedValue);
      setError("");
    } else if (proxy && next === "system") {
      discardDraft();
      edit({ proxyMode: "system", proxyUrl: "" }, true);
    } else if (!proxy && (next === "local" || next === "all")) {
      discardDraft();
      edit({ listenMode: next }, true);
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = value.trim();
    if (!trimmed) {
      setError(proxy ? "请填写出站代理地址" : "请填写自定义监听地址");
      return;
    }
    if (proxy && !validProxyURL(trimmed)) {
      setError("请填写有效的 HTTP、HTTPS、SOCKS5 或 SOCKS5H 代理地址");
      return;
    }
    const patch: Partial<ServiceSettings> = proxy
      ? { proxyMode: "custom", proxyUrl: trimmed }
      : { listenMode: "custom", customHost: trimmed };
    if (saving || unchanged || !canPersistService({ ...form, ...patch })) return;
    setDraft(trimmed);
    setSaving(true);
    void edit(patch, true, () => {
      discardDraft();
      addSilentToast({ title: t("已保存"), type: "success" });
    })?.finally(() => setSaving(false));
  }

  return (
    <Field
      className="setting-row-column items-stretch"
      onBlur={(event) => {
        if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
        if (!saving && savedMode !== "custom" && (!value.trim() || value.trim() === savedValue.trim())) {
          discardDraft();
        }
      }}
      onKeyDown={(event) => {
        if (event.key === "Escape" && draft !== null && !saving) {
          event.preventDefault();
          discardDraft();
        }
      }}
    >
      <div className="setting-row-main">
        <div className="setting-row-copy">
          <FieldLabel>{label}</FieldLabel>
          {mode === "all" ? (
            <FieldDescription>{t("同一网络上的其他设备也能连接。")}</FieldDescription>
          ) : null}
        </div>
        <div className="setting-row-control">
          <SegmentedControl size="sm" aria-label={label} value={mode} onValueChange={selectMode}>
            {proxy ? (
              <SegmentedControlItem value="system">{t("跟随系统")}</SegmentedControlItem>
            ) : (
              <>
                <SegmentedControlItem value="local">{t("仅本机")}</SegmentedControlItem>
                <SegmentedControlItem value="all">{t("全部接口")}</SegmentedControlItem>
              </>
            )}
            <SegmentedControlItem value="custom">{t("自定义")}</SegmentedControlItem>
          </SegmentedControl>
        </div>
      </div>
      <AnimatePresence initial={false}>
        {mode === "custom" ? (
          <AnimatedField key={kind}>
            {(present) => (
              <form className="flex flex-col gap-1.5 pt-2.5" onSubmit={submit}>
                <div className="flex items-center gap-2">
                  <Input
                    autoFocus={savedMode !== "custom"}
                    className="min-w-0 flex-1"
                    value={value}
                    placeholder={proxy ? "http://127.0.0.1:7890" : "192.168.1.8"}
                    aria-label={t(proxy ? "自定义代理地址" : "自定义地址")}
                    aria-invalid={!!error || undefined}
                    disabled={!present || saving}
                    onChange={(event) => {
                      setDraft(event.target.value);
                      setError("");
                    }}
                  />
                  <Button
                    type="submit"
                    disabled={!present || unchanged}
                    loading={saving}
                    onMouseDown={(event) => event.preventDefault()}
                  >
                    {t("保存")}
                  </Button>
                </div>
                {error ? <p role="alert" className="caption text-destructive-foreground">{t(error)}</p> : null}
              </form>
            )}
          </AnimatedField>
        ) : null}
      </AnimatePresence>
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
