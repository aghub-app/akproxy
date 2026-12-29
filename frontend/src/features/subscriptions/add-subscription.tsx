import { ExternalLink } from "kubai-icons-react/duotone";
import { ArrowLeft, ArrowRight } from "kubai-icons-react/line";
import { openExternalURL } from "@/lib/runtime";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { useDirectory } from "@/app/directory";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { toastManager } from "@/components/ui/toast";
import { catalogGuides, deviceLoginEvents, siteLabels } from "@/features/subscription-config";
import { api, errorText } from "@/lib/desktop";
import { translatedLabel } from "@/lib/i18n";
import { notifyAppError } from "@/lib/error-toast";
import { subscriptions, usesKey } from "@/lib/providers";
import { usePresentation } from "@/presentation";
import type { LoginSession } from "./use-login-session";

export function AddSubscription({ session }: { session: LoginSession }) {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const { services } = useDirectory();
  const { addOpen, selectedServiceId, setSelectedServiceId, loginActive, signingIn, deviceCode, runLogin } = session;
  const [loginSite, setLoginSite] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [keyError, setKeyError] = useState("");

  const addCatalogKey = useMutation({
    meta: { suppressErrorToast: true },
    mutationFn: async () => {
      if (!selectedServiceId || !usesKey(selectedServiceId)) {
        throw new Error(t("不支持的上游类型"));
      }
      return api.addCatalogSource(selectedServiceId, apiKey);
    },
    onSuccess: async (created) => {
      const addedPage = selectedServiceId;
      session.closeAddDialog();
      setApiKey("");
      setKeyError("");
      try {
        const fresh = await api.apiSources();
        client.setQueryData(["api-sources"], fresh);
      } catch {
        await client.invalidateQueries({ queryKey: ["api-sources"] });
      }
      if (addedPage) void client.invalidateQueries({ queryKey: ["account-usage", addedPage] });
      await client.invalidateQueries({ queryKey: ["home"] });
      void client.invalidateQueries({ queryKey: ["home", "models"] });
      await client.invalidateQueries({ queryKey: ["status"] });
      toastManager.add({
        title: t("添加成功，已同步 {count} 个模型", { count: created.modelCount }),
        type: "success",
      });
    },
    onError: (error) => {
      setKeyError(errorText(error, locale));
    },
  });

  function closeAddDialog() {
    if (signingIn) session.cancelLogin();
    if (!addCatalogKey.isPending) {
      session.closeAddDialog();
      setApiKey("");
      setKeyError("");
    }
  }

  function handleKeySubmit(event: FormEvent) {
    event.preventDefault();
    setKeyError("");
    addCatalogKey.mutate();
  }

  const selectedService = selectedServiceId
    ? subscriptions.find((item) => item.id === selectedServiceId) ?? null
    : null;
  const selectedKeyGuide = selectedServiceId && usesKey(selectedServiceId)
    ? catalogGuides[selectedServiceId]
    : null;
  const selectedDeviceLogin = selectedServiceId && deviceLoginEvents.has(selectedServiceId);

  return (
    <Dialog
      open={addOpen && !deviceCode && !session.callback}
      onOpenChange={(open) => { if (!open) closeAddDialog(); }}
    >
      <DialogPopup
        className={selectedService === null ? "max-w-xl" : undefined}
        closeProps={{ "aria-label": t("关闭") }}
      >
        {selectedService === null ? (
          <>
            <DialogHeader className="pb-4">
              <DialogTitle>{t("添加订阅")}</DialogTitle>
              <DialogDescription>{t("选择要接入的订阅服务。")}</DialogDescription>
            </DialogHeader>
            <div className="dialog-body">
              <div className="picker-grid">
                {services.map(({ id, icon: Icon, label, summary, sites }) => {
                  const count = summary?.count ?? 0;
                  const immediateLogin = sites.length === 1;
                  return (
                    <button
                      key={id}
                      type="button"
                      disabled={immediateLogin && loginActive}
                      className="picker-service-item"
                      onClick={() => {
                        setSelectedServiceId(id);
                        setLoginSite(sites[0] ?? "");
                        setApiKey("");
                        setKeyError("");
                        if (immediateLogin) {
                          void runLogin(sites[0], id);
                        }
                      }}
                    >
                      <span aria-hidden className="picker-icon-tile">
                        <Icon size={20} />
                      </span>
                      <span className="field-label min-w-0 flex-1 truncate">{label}</span>
                      {count > 0 ? (
                        <span className="caption soft shrink-0 tabular-nums">
                          {t("已接入 {count} 个", { count })}
                        </span>
                      ) : null}
                      <ArrowRight size={14} trigger="none" className="picker-item-arrow" />
                    </button>
                  );
                })}
              </div>
            </div>
          </>
        ) : selectedKeyGuide ? (
          <form onSubmit={handleKeySubmit}>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <selectedService.icon size={24} />
                <span>{t(selectedKeyGuide.title)}</span>
              </DialogTitle>
              <DialogDescription>{t("使用订阅附带的 API Key，添加后即可使用。")}</DialogDescription>
            </DialogHeader>
            <div className="field-stack dialog-body">
              <div className="form-notes">
                <ol className="list-decimal space-y-1.5 pl-4">
                  {selectedKeyGuide.steps.map((step) => (
                    <li key={step}>{t(step)}</li>
                  ))}
                </ol>
                <div className="pt-1">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      void openExternalURL(selectedKeyGuide.consoleURL).catch((error: unknown) =>
                        notifyAppError(error, { client, locale }),
                      );
                    }}
                  >
                    <ExternalLink size={15} trigger="auto" />
                    {t(selectedKeyGuide.consoleLabel)}
                  </Button>
                </div>
              </div>
              <Field>
                <FieldLabel>API Key</FieldLabel>
                <Input
                  autoFocus
                  type="password"
                  autoComplete="off"
                  placeholder={selectedKeyGuide.keyPlaceholder}
                  value={apiKey}
                  disabled={addCatalogKey.isPending}
                  onChange={(event) => setApiKey(event.target.value)}
                />
              </Field>
              {keyError ? (
                <p role="alert" className="text-xs wrap-anywhere text-destructive-foreground">
                  {keyError}
                </p>
              ) : null}
            </div>
            <DialogFooter className="sm:justify-between">
              <Button
                type="button"
                variant="ghost"
                disabled={addCatalogKey.isPending}
                onClick={() => {
                  setSelectedServiceId(null);
                  setKeyError("");
                }}
              >
                <ArrowLeft size={15} trigger="auto" />
                {t("返回")}
              </Button>
              <div className="flex flex-col-reverse gap-2 sm:flex-row">
                <Button type="button" variant="outline" disabled={addCatalogKey.isPending} onClick={closeAddDialog}>
                  {t("取消")}
                </Button>
                <Button type="submit" loading={addCatalogKey.isPending} disabled={!apiKey.trim()}>
                  {t("校验并添加")}
                </Button>
              </div>
            </DialogFooter>
          </form>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <selectedService.icon size={24} />
                <span>{t("添加 {name} 账号", { name: selectedService.label })}</span>
              </DialogTitle>
              <DialogDescription>
                {signingIn
                  ? selectedDeviceLogin
                    ? t("正在获取验证码…")
                    : t("正在等待授权…")
                  : selectedService.sites.length > 1
                    ? t("选择账号所在的站点。")
                    : t("使用已有账号在浏览器中登录。")}
              </DialogDescription>
            </DialogHeader>
            {selectedService.sites.length > 1 ? (
              <div className="dialog-body">
                <Field>
                  <FieldLabel>{t("账号站点")}</FieldLabel>
                  <SegmentedControl
                    disabled={signingIn}
                    aria-label={t("账号站点")}
                    value={loginSite}
                    onValueChange={(value) => { if (value) setLoginSite(value); }}
                  >
                    {selectedService.sites.map((site) => (
                      <SegmentedControlItem key={site} value={site}>{translatedLabel(siteLabels, site, t)}</SegmentedControlItem>
                    ))}
                  </SegmentedControl>
                </Field>
              </div>
            ) : null}
            <DialogFooter className={signingIn ? undefined : "sm:justify-between"}>
              {!signingIn ? (
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => setSelectedServiceId(null)}
                >
                  <ArrowLeft size={15} trigger="auto" />
                  {t("返回")}
                </Button>
              ) : null}
              <div className="flex flex-col-reverse gap-2 sm:flex-row">
                <Button type="button" variant="outline" onClick={closeAddDialog}>
                  {t(signingIn ? "取消登录" : "取消")}
                </Button>
                {!signingIn && (
                  <Button
                    disabled={loginActive}
                    onClick={() => void runLogin(loginSite, selectedService.id)}
                  >
                    {t("登录")}
                  </Button>
                )}
              </div>
            </DialogFooter>
          </>
        )}
      </DialogPopup>
    </Dialog>
  );
}
