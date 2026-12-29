import { ArrowLeft, ArrowUpRight } from "kubai-icons-react/line";
import { subscriptions } from "@/lib/providers";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { openExternalURL, isServer } from "@/lib/runtime";
import { useQueryClient } from "@tanstack/react-query";
import { Button, buttonVariants } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from "@/components/ui/dialog";
import { deviceLoginConfig, siteLabels } from "@/features/subscription-config";
import { notifyAppError } from "@/lib/error-toast";
import { usePresentation } from "@/presentation";
import type { LoginSession } from "./use-login-session";

export function DeviceCode({ session }: { session: LoginSession }) {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const { deviceCode, deviceCopied, closeDeviceDialog, copyCode } = session;
  const service = subscriptions.find((entry) => entry.id === deviceCode?.serviceId);
  const back = isServer && !deviceCode?.reauthorize;
  const activeDeviceCfg = deviceCode ? deviceLoginConfig.get(deviceCode.serviceId) : undefined;
  return (
    <Dialog
      open={deviceCode !== null}
      onOpenChange={(open) => {
        if (!open && deviceCode) closeDeviceDialog();
      }}
    >
      <DialogPopup className={isServer ? "max-w-md" : undefined} closeProps={{ "aria-label": t("关闭") }}>
        <DialogHeader>
          {isServer && service ? (
            <DialogTitle className="flex items-center gap-2">
              <service.icon size={24} />
              {t(deviceCode?.reauthorize ? "重新授权 {name} 账号" : "授权 {name} 账号", { name: service.name })}
            </DialogTitle>
          ) : <DialogTitle>{t(activeDeviceCfg?.title ?? "")}</DialogTitle>}
          <DialogDescription>
            {isServer && deviceCode?.reauthorize && t("请使用原账号登录。")}
            {deviceCopied === true
              ? t(isServer ? "验证码已复制。在新标签页打开浏览器后，如需输入验证码可直接粘贴，完成后这里会自动同步。" : "验证码已复制。打开浏览器后，如需输入验证码，可直接粘贴。")
              : deviceCopied === false
                ? t("自动复制失败，请手动复制")
                : t("正在复制验证码…")}
          </DialogDescription>
        </DialogHeader>
        <div className="dialog-body">
          {back && service && service.sites.length > 1 && (
            <div className="mb-4 flex flex-col items-start gap-2">
              <span className="field-label">{t("账号站点")}</span>
              <SegmentedControl aria-label={t("账号站点")} value={deviceCode?.loginId}
                onValueChange={async (site) => {
                  if (!site || site === deviceCode?.loginId) return;
                  await session.cancelLogin();
                  void session.runLogin(site, service.id);
                }}>
                {service.sites.map((site) => (
                  <SegmentedControlItem key={site} value={site}>{t(siteLabels[site] ?? site)}</SegmentedControlItem>
                ))}
              </SegmentedControl>
            </div>
          )}
          <code className="device-code">{deviceCode?.code}</code>
        </div>
        <DialogFooter>
          {back && (
            <Button type="button" variant="ghost" className="mr-auto" onClick={session.backToPicker}>
              <ArrowLeft size={15} trigger="auto" />{t("返回")}
            </Button>
          )}
          <Button
            variant="outline"
            data-sound="none"
            onClick={() => { if (deviceCode) copyCode(deviceCode.code, false); }}
          >
            {t("复制验证码")}
          </Button>
          <a
            href={deviceCode?.url ?? "#"}
            className={buttonVariants({ variant: "default" })}
            onClick={(event) => {
              event.preventDefault();
              if (deviceCode) {
                void openExternalURL(deviceCode.url).catch((error: unknown) =>
                  notifyAppError(error, { client, locale }),
                );
              }
            }}
          >
            {t("打开浏览器")}{isServer && <ArrowUpRight size={15} trigger="auto" />}
          </a>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
