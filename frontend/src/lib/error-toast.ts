import type { QueryClient } from "@tanstack/react-query";
import { toastManager } from "@/components/ui/toast";
import { api } from "@/lib/desktop";
import { formatAppError, resolveRawErrorDetail, type ErrorFix } from "@/lib/errors";
import { currentLocale, translate, type Locale } from "@/lib/i18n";

export type NotifyAppErrorOptions = {
  client?: QueryClient;
  locale?: Locale;
};

export function fixActionLabel(fix: ErrorFix, locale: Locale = currentLocale()): string {
  switch (fix) {
    case "switch_free_port":
      return translate("换个可用端口", locale);
    case "start_service":
      return translate("启动服务", locale);
    case "open_settings_service":
      return translate("前往设置", locale);
    case "open_settings_keys":
      return translate("前往密钥", locale);
  }
}

export async function runErrorFix(fix: ErrorFix, options: NotifyAppErrorOptions = {}): Promise<void> {
  const locale = options.locale ?? currentLocale();
  const { client } = options;

  switch (fix) {
    case "switch_free_port": {
      const port = await api.switchToAvailablePort();
      if (client) {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["status"] }),
          client.invalidateQueries({ queryKey: ["home"] }),
          client.invalidateQueries({ queryKey: ["service"] }),
        ]);
      }
      toastManager.add({
        title: translate("已切换至端口 {port}", locale, { port }),
        type: "success",
      });
      return;
    }
    case "start_service": {
      await api.start();
      if (client) {
        await Promise.all([
          client.invalidateQueries({ queryKey: ["status"] }),
          client.invalidateQueries({ queryKey: ["home"] }),
        ]);
      }
      return;
    }
    case "open_settings_service":
      window.location.hash = "#/settings?tab=service";
      return;
    case "open_settings_keys":
      window.location.hash = "#/settings?tab=clients";
      return;
  }
}

export function notifyAppError(error: unknown, options: NotifyAppErrorOptions = {}): void {
  const locale = options.locale ?? currentLocale();
  const formatted = formatAppError(error, locale);
  const rawDetail = resolveRawErrorDetail(error, formatted);
  const fix = formatted.fix;

  let toastId = "";
  const actionProps = fix
    ? {
        children: fixActionLabel(fix, locale),
        onClick: () => {
          if (toastId) {
            toastManager.close(toastId);
          }
          void runErrorFix(fix, options).catch((fixError: unknown) => {
            notifyAppError(fixError, options);
          });
        },
      }
    : undefined;

  toastId = toastManager.add({
    title: formatted.title,
    type: "error",
    actionProps,
    data: rawDetail
      ? {
          errorDetail: {
            code: formatted.code,
            detail: rawDetail,
            locale,
            onOpenChange: (open: boolean) => {
              if (!toastId) return;
              // Hold the toast open while the user inspects or copies raw error detail.
              toastManager.update(toastId, { timeout: open ? 0 : 5000 });
            },
          },
        }
      : undefined,
  });
}
