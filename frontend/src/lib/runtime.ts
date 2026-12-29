import { Browser, Clipboard } from "@wailsio/runtime";
import { currentLocale, translate } from "./i18n";

// The mode is fixed for the lifetime of this renderer, before routes mount.
export let isServer = false;

export function setRuntimeMode(mode: string) {
  isServer = mode === "server";
}

export async function openExternalURL(url: string): Promise<void> {
  if (isServer) {
    if (!["https:", "http:"].includes(new URL(url).protocol)) throw new Error(translate("不支持此链接", currentLocale()));
    window.open(url, "_blank", "noopener,noreferrer");
    return;
  }
  await Browser.OpenURL(url);
}

export async function copyText(text: string): Promise<void> {
  if (!isServer) {
    try {
      const copied: unknown = await Clipboard.SetText(text);
      if (copied !== false) return;
    } catch {
      // A webview may still offer browser clipboard access.
    }
  }
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // Permission denied or an insecure HTTP origin.
    }
  }

  const previous = document.activeElement;
  const field = document.createElement("textarea");
  field.readOnly = true;
  field.value = text;
  field.style.cssText = "position:fixed;left:-9999px;top:0;opacity:0";
  // Modal dialogs make elements outside the popup inert.
  const root = previous?.closest('[role="dialog"]') ?? document.body;
  root.appendChild(field);
  try {
    field.focus({ preventScroll: true });
    field.select();
    if (!document.execCommand("copy")) throw new Error(translate("复制失败", currentLocale()));
  } finally {
    field.remove();
    if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
  }
}
