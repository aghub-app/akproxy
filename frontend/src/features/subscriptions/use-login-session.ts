import { Clipboard, Events } from "@wailsio/runtime";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router";
import { addSilentToast, toastManager } from "@/components/ui/toast";
import { deviceLoginConfig } from "@/features/subscription-config";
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
  const [addOpen, setAddOpen] = useState(false);
  const [selectedServiceId, setSelectedServiceId] = useState<SubscriptionID | null>(null);
  const [signingIn, setSigningIn] = useState(false);
  const [deviceCode, setDeviceCode] = useState<{ serviceId: SubscriptionID; code: string; url: string } | null>(null);
  const [deviceCopied, setDeviceCopied] = useState<boolean | null>(null);
  const deviceLoginServiceRef = useRef<SubscriptionID | null>(null);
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
    if (deviceLoginServiceRef.current) void api.cancelLogin();
  }, []);

  function copyCode(code: string, automatic: boolean) {
    void Clipboard.SetText(code).then(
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
    const offs = Array.from(deviceLoginConfig, ([serviceId, cfg]) => {
      return Events.On(cfg.event, (event) => {
        if (deviceLoginServiceRef.current !== serviceId) return;
        const code = event.data as { code: string; url: string };
        setDeviceCode({ serviceId, code: code.code, url: code.url });
        setDeviceCopied(null);
        copyCode(code.code, true);
      });
    });
    return () => { offs.forEach((off) => off()); };
  }, [t]);

  async function runLogin(loginId: string, serviceId: SubscriptionID, reauthorize = false) {
    if (deviceLoginConfig.has(serviceId)) {
      deviceLoginServiceRef.current = serviceId;
    }
    setSigningIn(true);
    try {
      if (reauthorize) await api.reauthorizeAccount(loginId);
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
      setDeviceCode(null);
      setSelectedServiceId(null);
      notifyAppError(error, { client, locale });
    } finally {
      deviceLoginServiceRef.current = null;
      setSigningIn(false);
    }
  }

  function cancelLogin() {
    deviceLoginServiceRef.current = null;
    void api.cancelLogin().catch((error: unknown) => notifyAppError(error, { client, locale }));
  }

  function closeDeviceDialog() {
    setDeviceCode(null);
    closeAddDialog();
    cancelLogin();
  }

  return {
    addOpen, openAddDialog, closeAddDialog, selectedServiceId, setSelectedServiceId,
    loginActive, signingIn, runLogin, cancelLogin,
    deviceCode, deviceCopied, copyCode, closeDeviceDialog,
  };
}

export type LoginSession = ReturnType<typeof useLoginSession>;
