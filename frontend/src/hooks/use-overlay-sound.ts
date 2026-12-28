import { type Ref, useCallback, useEffect, useRef } from "react";
import { playUiSound } from "@/lib/ui-sounds";

/**
 * Plays `open` when an overlay popup mounts and `close` the instant Base UI
 * transitions the popup into `data-closed`, preventing double-fires with
 * triggers and avoiding late unmount sounds after exit animations.
 */
export function useOverlaySound<T extends HTMLElement = HTMLDivElement>(
  externalRef?: Ref<T>,
) {
  const observerRef = useRef<MutationObserver | null>(null);
  const closedRef = useRef(false);

  useEffect(() => () => {
    observerRef.current?.disconnect();
    observerRef.current = null;
  }, []);

  return useCallback((node: T | null) => {
    if (typeof externalRef === "function") {
      externalRef(node);
    } else if (externalRef && typeof externalRef === "object") {
      (externalRef as { current: T | null }).current = node;
    }

    observerRef.current?.disconnect();
    observerRef.current = null;
    if (!node) {
      return;
    }
    closedRef.current = node.hasAttribute("data-closed");
    if (!closedRef.current && document.visibilityState === "visible") {
      playUiSound("open");
    }
    const observer = new MutationObserver(() => {
      const nowClosed = node.hasAttribute("data-closed");
      if (nowClosed && !closedRef.current) {
        closedRef.current = true;
        playUiSound("close");
      } else if (!nowClosed && closedRef.current) {
        closedRef.current = false;
        if (document.visibilityState === "visible") {
          playUiSound("open");
        }
      }
    });
    observer.observe(node, { attributes: true, attributeFilter: ["data-closed"] });
    observerRef.current = observer;
  }, [externalRef]);
}
