import { useRemoteLogin } from "./use-remote-login";
import { Events } from "@wailsio/runtime";
import { copyText, isServer } from "@/lib/runtime";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import { deviceLoginEvents } from "@/features/subscription-config";
import { api } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import type { SubscriptionID } from "@/lib/providers";
import { playUiSound } from "@/lib/ui-sounds";
import { usePresentation } from "@/presentation";

export function useLoginSession() {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const [params, setParams] = useSearchParams();
  const statusQuery = useQuery({ queryKey: ["status"], queryFn: api.status });
  const remote = useRemoteLogin();
  const generation = useRef(0);
  const [addOpen, setAddOpen] = useState(false);
  const [selectedServiceId, setSelectedServiceId] = useState<SubscriptionID | null>(null);
  const [signingIn, setSigningIn] = useState(false);
  const [deviceCode, setDeviceCode] = useState<{ serviceId: SubscriptionID; loginId?: string; reauthorize?: boolean; code: string; url: string } | null>(null);
  const [deviceCopied, setDeviceCopied] = useState<boolean | null>(null);
  const deviceLoginRef = useRef<{ serviceId: SubscriptionID; reauthorize: boolean } | null>(null);
  const loginActive = signingIn || statusQuery.data?.loginActive === true;

  function openAddDialog() {
    setSelectedServiceId(null);
    setAddOpen(true);
  }

  function closeAddDialog() {
    setAddOpen(false);
    setSelectedServiceId(null);
  }

  // Support deep link `/subscriptions?add=1` (e.g. from Home empty state).
  useEffect(() => {
    if (params.get("add") === "1") {
      openAddDialog();
      setParams({}, { replace: true });
    }
  }, [params, setParams]);

  useEffect(() => () => {
    generation.current++;
    if (deviceLoginRef.current) void api.cancelLogin();
  }, []);

  function copyCode(code: string, automatic: boolean) {
    void copyText(code).then(
      () => {
        setDeviceCopied(true);
        playUiSound("copy");
        addSilentToast({ title: t("验证码已复制"), type: "success" });
      },
      () => {
        if (automatic) setDeviceCopied(false);
        addSilentToast({ title: t(automatic ? "自动复制失败，请手动复制" : "复制失败"), type: "error" });
      },
    );
  }

  useEffect(() => {
    if (isServer) return;
    const offs = Array.from(deviceLoginEvents, ([serviceId, eventName]) => {
      return Events.On(eventName, (event) => {
        const login = deviceLoginRef.current;
        if (login?.serviceId !== serviceId) return;
        const code = event.data as { code: string; url: string };
        setDeviceCode({ ...login, code: code.code, url: code.url });
        setDeviceCopied(null);
        copyCode(code.code, true);
      });
    });
    return () => { offs.forEach((off) => off()); };
  }, [t]);

  async function runLogin(loginId: string, serviceId: SubscriptionID, reauthorize = false) {
    const current = ++generation.current;
    if (!isServer && deviceLoginEvents.has(serviceId)) {
      deviceLoginRef.current = { serviceId, reauthorize };
    }
    setSigningIn(true);
    try {
      if (isServer) {
        const complete = await remote.start(loginId, serviceId, reauthorize, (code, url) => {
          setDeviceCode({ serviceId, code, url, loginId, reauthorize });
          setDeviceCopied(null);
          copyCode(code, true);
        });
        if (!complete || current !== generation.current) return;
      } else if (reauthorize) await api.reauthorizeAccount(loginId);
      else await api.login(loginId);
      setDeviceCode(null);
      closeAddDialog();
      try {
        const fresh = await api.subscriptionAccounts();
        client.setQueryData(["accounts"], fresh);
      } catch {
        await client.invalidateQueries({ queryKey: ["accounts"] });
      }
      void client.invalidateQueries({ queryKey: ["home"] });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
      void client.invalidateQueries({ queryKey: ["account-usage", serviceId] });
      toastManager.add({ title: t(reauthorize ? "重新授权完成" : "登录完成"), type: "success" });
    } catch (error) {
      if (current !== generation.current) return;
      setDeviceCode(null);
      setSelectedServiceId(null);
      notifyAppError(error, { client, locale });
    } finally {
      if (current === generation.current) {
        deviceLoginRef.current = null;
        setSigningIn(false);
        if (isServer) void client.invalidateQueries({ queryKey: ["status"] });
      }
    }
  }

  async function cancelLogin() {
    if (isServer) {
      generation.current++;
      setDeviceCode(null);
      setSigningIn(false);
      try {
        await remote.cancel();
      } catch (error) {
        notifyAppError(error, { client, locale });
      } finally {
        void client.invalidateQueries({ queryKey: ["status"] });
      }
      return;
    }
    deviceLoginRef.current = null;
    void api.cancelLogin().catch((error: unknown) => notifyAppError(error, { client, locale }));
  }

  function backToPicker() {
    setSelectedServiceId(null);
    void cancelLogin();
  }

  function closeDeviceDialog() {
    setDeviceCode(null);
    closeAddDialog();
    void cancelLogin();
  }

  return {
    addOpen, openAddDialog, closeAddDialog, selectedServiceId, setSelectedServiceId,
    loginActive, signingIn, runLogin, cancelLogin,
    callback: remote.callback, backToPicker, deviceCode, deviceCopied, copyCode, closeDeviceDialog,
  };
}

export type LoginSession = ReturnType<typeof useLoginSession>;
