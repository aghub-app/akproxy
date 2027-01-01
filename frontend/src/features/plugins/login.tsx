import { useRef, useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowLeft } from "kubai-icons-react/line";
import { Button } from "@/components/ui/button";
import { DialogHeader, DialogTitle, DialogDescription, DialogFooter } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { toastManager } from "@/components/ui/toast";
import { Select, SelectItem, SelectPopup, SelectTrigger, SelectValue } from "@/components/ui/select";
import { usePresentation } from "@/presentation";
import { openExternalURL } from "@/lib/runtime";
import {
  choiceName,
  pluginAPI,
  pluginUsageKey,
  useReloadPlugins,
  type Authorization,
  type Listing,
  type ServiceInfo,
} from "@/lib/plugins";
import { PluginError, PluginLogo } from "./common";

type Labels = Record<string, string>;
type Prompt = {
  key: string;
  type: string;
  message: string;
  messages?: Labels;
  placeholder?: string;
  required?: boolean;
  options?: { label: string; labels?: Labels; value: string }[];
};
function prompts(json: string): Prompt[] {
  try {
    const list: Prompt[] = JSON.parse(json);
    return Array.isArray(list)
      ? list.filter(
          (q) =>
            typeof q?.key === "string" &&
            typeof q.message === "string" &&
            (q.type === "text" ||
              q.type === "input" ||
              q.type === "password" ||
              (q.type === "select" &&
                Array.isArray(q.options) &&
                q.options.every((o) => typeof o?.value === "string" && typeof o.label === "string"))),
        )
      : [];
  } catch {
    return [];
  }
}

function LoginSelect({ label, options, value, disabled, onChange }: {
  label: string;
  options: { value: string; label: string }[];
  value: string;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  return (
    <div className="field-label grid gap-2">
      {label}
      <Select
        items={options}
        value={value}
        disabled={disabled}
        onValueChange={(next) => {
          if (next !== null && next !== value) onChange(next);
        }}
      >
        <SelectTrigger aria-label={label}>
          <SelectValue />
        </SelectTrigger>
        <SelectPopup>
          {options.map((option) => (
            <SelectItem key={option.value} value={option.value}>
              {option.label}
            </SelectItem>
          ))}
        </SelectPopup>
      </Select>
    </div>
  );
}

export function Login({
  item,
  service,
  back,
  close,
}: {
  item: Listing;
  service: ServiceInfo;
  back: () => void;
  close: () => void;
}) {
  const { t, locale } = usePresentation();
  const methods = service.methods ?? [];
  const name = choiceName({ item, service });
  const [index, choose] = useState(0);
  const method = methods[index];
  const [key, setKey] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [challenge, setChallenge] = useState<Authorization>();
  const [code, setCode] = useState("");
  const [failure, error] = useState<unknown>();
  const [pending, wait] = useState(false);
  const current = useRef("");
  const reload = useReloadPlugins();
  const client = useQueryClient();
  function cancel() {
    const token = current.current;
    current.current = "";
    if (token) void pluginAPI.CancelPluginLogin(token);
  }
  useEffect(() => cancel, []);
  // Never put sign-in answers in React Query keys or a persistent cache.
  const [questions, setQuestions] = useState<{
    index: number; values: typeof values; fields: Prompt[]; error?: unknown;
  }>();
  useEffect(() => {
    if (!method?.dynamic || challenge) return;
    let stale = false;
    const timer = setTimeout(() => {
      void pluginAPI.PluginLoginFields(item.package, service.id, index, values).then(
        (json) => { if (!stale) setQuestions({ index, values, fields: prompts(json) }); },
        (error) => { if (!stale) setQuestions({ index, values, fields: [], error }); },
      );
    }, 100);
    return () => { stale = true; clearTimeout(timer); };
  }, [method, challenge, item.package, service.id, index, values]);
  const active = method?.dynamic && questions?.index === index ? questions : undefined;
  const fields = method?.dynamic ? active?.fields ?? [] : prompts(method?.prompts ?? "");
  const resolving = method?.dynamic && (active?.values !== values || !!active?.error);
  const localized = (s: string, labels?: Labels) => labels?.[locale] || labels?.[locale.split("-")[0]] || s;
  const api = method?.type === "api";
  const needsKey = api && !method.keyless;
  const missing = fields.some((q) => q.required === true && !(values[q.key] ?? q.options?.[0]?.value)?.trim());
  async function submit() {
    if (pending || (!challenge && resolving)) return;
    wait(true);
    error(undefined);
    const token = current.current || crypto.getRandomValues(new Uint32Array(4)).join("-");
    current.current = token;
    try {
      if (!challenge) {
        const input = Object.fromEntries(fields.map((q) => [q.key, values[q.key] ?? q.options?.[0]?.value ?? ""]));
        const auth = await pluginAPI.BeginPluginLogin(token, item.package, service.id, index, needsKey ? key.trim() : "", input);
        if (current.current !== token) return;
        if (auth.Method || auth.URL || auth.Instructions) {
          setChallenge(auth);
          if (auth.URL) await openExternalURL(auth.URL);
          if (auth.Method !== "auto" || current.current !== token) return;
          await pluginAPI.CompletePluginLogin(token, "");
        }
      } else await pluginAPI.CompletePluginLogin(token, code.trim());
      if (current.current !== token) return;
      current.current = "";
      setKey("");
      setValues({});
      close();
      void client.invalidateQueries({ queryKey: [...pluginUsageKey, item.package, service.id] });
      toastManager.add({ type: "success", title: t("已接入 {name}", { name }) });
      try {
        await pluginAPI.DiscoverPluginModels(item.package, service.id);
      } catch {
        toastManager.add({ type: "error", title: t("已登录，可在账号详情中重试刷新模型") });
      }
      await reload();
    } catch (e) {
      if (current.current !== token) return;
      cancel();
      setChallenge(undefined);
      setCode("");
      error(e);
    } finally {
      wait(false);
    }
  }
  const description = challenge
    ? challenge.Instructions || t("请在浏览器中完成授权")
    : !method
      ? t("此服务没有可用的登录方式")
      : fields.length || method.keyless
        ? ""
        : api
          ? t("使用订阅附带的 API Key 接入。")
          : t("在浏览器中登录 {name}。", { name });
  return (
    <form
      className="flex min-h-0 flex-col"
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      <DialogHeader>
        <DialogTitle className="flex items-center gap-2">
          <PluginLogo item={item} tile={false} size={24} />
          {service.account ? t("重新授权 {name}", { name }) : t("添加 {name} 账号", { name })}
        </DialogTitle>
      </DialogHeader>
      <div className="dialog-body grid grid-cols-1 gap-3">
        {description && <DialogDescription>{description}</DialogDescription>}
        {challenge ? (
          <>
            {challenge.URL && (
              <Button type="button" variant="outline" onClick={() => void openExternalURL(challenge.URL)}>
                {t("打开授权页")}
              </Button>
            )}
            {challenge.Method !== "auto" && (
              <Input
                value={code}
                autoFocus
                aria-label={t("授权码")}
                placeholder={t("粘贴授权码或回调地址")}
                onChange={(e) => setCode(e.target.value)}
              />
            )}
          </>
        ) : (
          <>
            {methods.length > 1 && (
              <LoginSelect
                label={fields.some((q) => q.type === "select") ? t("接入类型") : t("登录方式")}
                options={methods.map((m, i) => ({ value: String(i), label: m.label || m.type }))}
                disabled={pending}
                value={String(index)}
                onChange={(value) => {
                  choose(Number(value));
                  setQuestions(undefined);
                  setKey("");
                  setValues({});
                  error(undefined);
                }}
              />
            )}
            {fields.map((q) =>
              q.type === "select" ? (
                <LoginSelect
                  key={q.key}
                  label={localized(q.message, q.messages)}
                  options={(q.options ?? []).map((o) => ({ value: o.value, label: localized(o.label, o.labels) }))}
                  disabled={pending}
                  value={values[q.key] ?? q.options?.[0]?.value ?? ""}
                  onChange={(value) => {
                    const next = { ...values, [q.key]: value };
                    if (method.dynamic) for (const other of fields.slice(fields.indexOf(q) + 1)) delete next[other.key];
                    setValues(next);
                  }}
                />
              ) : (
                <label key={q.key} className="field-label grid gap-2">
                  {localized(q.message, q.messages)}
                  <Input
                    type={
                      q.type === "password" ||
                      /token|secret|password|key|cookie|session|^jwt$|^pat$/i.test(q.key) ||
                      (method.keyless && q.key === "value")
                        ? "password"
                        : "text"
                    }
                    required={q.required === true}
                    autoComplete="off"
                    disabled={pending}
                    value={values[q.key] ?? ""}
                    placeholder={q.placeholder}
                    onChange={(e) => setValues({ ...values, [q.key]: e.target.value })}
                  />
                </label>
              ),
            )}
            {needsKey && (
              <label className="field-label grid gap-2">
                {t("API Key")}
                <Input
                  autoFocus={!fields.length}
                  type="password"
                  autoComplete="off"
                  value={key}
                  disabled={pending}
                  onChange={(e) => setKey(e.target.value)}
                />
              </label>
            )}
          </>
        )}
        {active?.error != null && <PluginError error={active.error} />}
        {failure != null && <PluginError error={failure} />}
      </div>
      <DialogFooter className="sm:justify-between">
        <Button
          type="button"
          variant="ghost"
          onClick={() => {
            cancel();
            back();
          }}
        >
          <ArrowLeft />
          {t("返回")}
        </Button>
        <Button
          type="submit"
          loading={pending}
          disabled={
            !method ||
            (challenge ? challenge.Method !== "auto" && !code.trim() : resolving || missing || (needsKey && !key.trim()))
          }
        >
          {challenge ? t("完成授权") : api ? t("添加") : t("登录")}
        </Button>
      </DialogFooter>
    </form>
  );
}
