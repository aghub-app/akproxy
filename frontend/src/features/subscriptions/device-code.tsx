import { Browser } from "@wailsio/runtime";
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
import { deviceLoginConfig } from "@/features/subscription-config";
import { notifyAppError } from "@/lib/error-toast";
import { usePresentation } from "@/presentation";
import type { LoginSession } from "./use-login-session";

export function DeviceCode({ session }: { session: LoginSession }) {
  const { t, locale } = usePresentation();
  const client = useQueryClient();
  const { deviceCode, deviceCopied, closeDeviceDialog, copyCode } = session;
  const activeDeviceCfg = deviceCode ? deviceLoginConfig.get(deviceCode.serviceId) : undefined;
  return (
    <Dialog
      open={deviceCode !== null}
      onOpenChange={(open) => {
        if (!open && deviceCode) closeDeviceDialog();
      }}
    >
      <DialogPopup closeProps={{ "aria-label": t("关闭") }}>
        <DialogHeader>
          <DialogTitle>{t(activeDeviceCfg?.title ?? "")}</DialogTitle>
          <DialogDescription>
            {deviceCopied === true
              ? t("验证码已复制。打开浏览器后，如需输入验证码，可直接粘贴。")
              : deviceCopied === false
                ? t("自动复制失败，请手动复制")
                : t("正在复制验证码…")}
          </DialogDescription>
        </DialogHeader>
        <div className="dialog-body">
          <code className="device-code">{deviceCode?.code}</code>
        </div>
        <DialogFooter>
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
                void Browser.OpenURL(deviceCode.url).catch((error: unknown) =>
                  notifyAppError(error, { client, locale }),
                );
              }
            }}
          >
            {t("打开浏览器")}
          </a>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
