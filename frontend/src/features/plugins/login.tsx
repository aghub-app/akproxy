import { useRef, useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowLeft } from "kubai-icons-react/line";
import { Button } from "@/components/ui/button";
import { DialogHeader, DialogTitle, DialogDescription, DialogFooter } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { toastManager } from "@/components/ui/toast";
import { ReadStatus } from "@/components/page";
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
import { PluginLogo } from "./common";

type Labels = Record<string, string>;
type Prompt = {
  key: string;
  type: string;
  message: string;
  messages?: Labels;
  placeholder?: string;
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
              (q.type === "select" &&
                Array.isArray(q.options) &&
                q.options.every((o) => typeof o?.value === "string" && typeof o.label === "string"))),
        )
      : [];
  } catch {
    return [];
  }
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
  const fields = prompts(method?.prompts ?? "");
  const localized = (s: string, labels?: Labels) => labels?.[locale] || labels?.[locale.split("-")[0]] || s;
  async function submit() {
    if (pending) return;
    wait(true);
    error(undefined);
    const token = current.current || crypto.getRandomValues(new Uint32Array(4)).join("-");
    current.current = token;
    try {
      if (!challenge) {
        const input = Object.fromEntries(fields.map((q) => [q.key, values[q.key] ?? q.options?.[0]?.value ?? ""]));
        const auth = await pluginAPI.BeginPluginLogin(token, item.package, service.id, index, key.trim(), input);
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
  const api = method?.type === "api";
  return (
    <form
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
        <DialogDescription>
          {challenge
            ? challenge.Instructions || t("请在浏览器中完成授权")
            : !method
              ? t("此服务没有可用的登录方式")
              : api
                ? t("使用订阅附带的 API Key 接入。")
                : t("在浏览器中登录 {name}。", { name })}
        </DialogDescription>
      </DialogHeader>
      <div className="dialog-body grid gap-3">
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
              <label className="field-label grid gap-2">
                {t("登录方式")}
                <select
                  className="field-control w-full"
                  disabled={pending}
                  value={index}
                  onChange={(e) => {
                    choose(Number(e.target.value));
                    setKey("");
                    setValues({});
                    error(undefined);
                  }}
                >
                  {methods.map((m, i) => (
                    <option value={i} key={i}>
                      {m.label || m.type}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {fields.map((q) => (
              <label key={q.key} className="field-label grid gap-2">
                {localized(q.message, q.messages)}
                {q.type === "select" ? (
                  <select
                    className="field-control w-full"
                    disabled={pending}
                    value={values[q.key] ?? q.options?.[0]?.value ?? ""}
                    onChange={(e) => setValues({ ...values, [q.key]: e.target.value })}
                  >
                    {q.options?.map((o) => (
                      <option key={o.value} value={o.value}>
                        {localized(o.label, o.labels)}
                      </option>
                    ))}
                  </select>
                ) : (
                  <Input
                    type={/token|secret|password|key/i.test(q.key) ? "password" : "text"}
                    autoComplete="off"
                    disabled={pending}
                    value={values[q.key] ?? ""}
                    placeholder={q.placeholder}
                    onChange={(e) => setValues({ ...values, [q.key]: e.target.value })}
                  />
                )}
              </label>
            ))}
            {api && (
              <label className="field-label grid gap-2">
                {t("API Key")}
                <Input
                  autoFocus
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
        {failure != null && <ReadStatus error={failure} />}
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
            (challenge ? challenge.Method !== "auto" && !code.trim() : api && !key.trim() && !fields.length)
          }
        >
          {challenge ? t("完成授权") : api ? t("添加") : t("登录")}
        </Button>
      </DialogFooter>
    </form>
  );
}
