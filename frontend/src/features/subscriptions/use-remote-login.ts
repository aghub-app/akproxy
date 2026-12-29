import { useEffect, useRef, useState } from "react";
import { api } from "@/lib/desktop";
import type { SubscriptionID } from "@/lib/providers";
import { usePresentation } from "@/presentation";

type Attempt = { id?: string };
export type CallbackLogin = {
  id: string;
  serviceId: SubscriptionID;
  loginId: string;
  reauthorize: boolean;
  url: string;
  redirect: string;
  failure?: string;
};

export function useRemoteLogin() {
  const { t } = usePresentation();
  const active = useRef<Attempt | null>(null);
  const [callback, setCallback] = useState<CallbackLogin | null>(null);

  useEffect(() => () => {
    const attempt = active.current;
    active.current = null;
    if (attempt?.id) void api.cancelRemoteLogin(attempt.id).catch(() => {});
  }, []);

  async function cancel() {
    const attempt = active.current;
    active.current = null;
    setCallback(null);
    if (attempt?.id) await api.cancelRemoteLogin(attempt.id);
    else if (!attempt && !callback) await api.cancelLogin(); // Orphaned after reload.
  }

  async function start(
    loginId: string, serviceId: SubscriptionID, reauthorize: boolean,
    showDevice: (code: string, url: string) => void,
  ) {
    const attempt: Attempt = {};
    active.current = attempt;
    let prompt: CallbackLogin | undefined;
    let deviceShown = false;
    try {
      const id = await api.beginRemoteLogin(loginId, reauthorize);
      attempt.id = id;
      if (active.current !== attempt) {
        await api.cancelRemoteLogin(id);
        return false;
      }
      while (active.current === attempt) {
        const { phase, code, url, redirect } = await api.remoteLoginStatus(id);
        if (active.current !== attempt) return false;
        if (phase === "device" && code && url) {
          if (!deviceShown) {
            setCallback(null);
            showDevice(code, url);
            deviceShown = true;
          }
        } else if (phase === "callback" && url && redirect) {
          if (!prompt) {
            prompt = { id, serviceId, loginId, reauthorize, url, redirect };
            setCallback(prompt);
          }
        } else if (phase === "complete") {
          setCallback(null);
          return true;
        } else if (phase !== "pending" && phase !== "submitting") {
          const failure = phase === "expired" ? t("本次授权链接已超时失效。")
            : phase === "mismatch" ? t("无法确认是原账号，已保留原凭据。请使用原账号重试，或单独添加订阅。")
            : t("未能完成授权，请重试。");
          if (!prompt) throw new Error(failure);
          setCallback({ ...prompt, url: "", failure });
          return false;
        }
        await new Promise((resolve) => window.setTimeout(resolve, 750));
      }
      return false;
    } catch (error) {
      if (active.current !== attempt) return false;
      if (attempt.id) void api.cancelRemoteLogin(attempt.id).catch(() => {});
      if (!prompt) throw error;
      setCallback({ ...prompt, url: "", failure: t("未能完成授权，请重试。") });
      return false;
    } finally {
      if (active.current === attempt) active.current = null;
    }
  }

  return { callback, start, cancel };
}
