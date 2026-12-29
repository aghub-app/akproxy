import { useCallback, useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { useMediaQuery } from "@/hooks/use-media-query";
import { playUiSound } from "@/lib/ui-sounds";

type ViewTransitionLike = {
  ready?: Promise<void>;
  finished: Promise<void>;
  skipTransition?: () => void;
};

type DocumentWithVT = Document & {
  startViewTransition?: (update: () => void | Promise<void>) => ViewTransitionLike;
};

// Navigating away before the first frame rejects ready with AbortError.
function handleSkippedTransition(error: unknown) {
  if (!(error instanceof DOMException && error.name === "AbortError")) throw error;
}

function clearCardMarkers() {
  for (const el of document.querySelectorAll<HTMLElement>("[data-vt-card-active]")) {
    el.style.viewTransitionName = "";
    delete el.dataset.vtCardActive;
  }
}

function escapeAttr(value: string): string {
  if (typeof CSS !== "undefined" && typeof CSS.escape === "function") {
    return CSS.escape(value);
  }
  return value.replace(/["\\]/g, "\\$&");
}

function findCardElements(key: string) {
  const escaped = escapeAttr(key);
  const card = document.querySelector<HTMLElement>(`[data-morph-card="${escaped}"]`);
  if (!card) return null;
  const icon = card.querySelector<HTMLElement>(`[data-morph-icon="${escaped}"]`);
  const title = card.querySelector<HTMLElement>(`[data-morph-title="${escaped}"]`);
  return { card, icon, title };
}

function applyCardMarkers(key: string): boolean {
  clearCardMarkers();
  const els = findCardElements(key);
  if (!els) return false;
  els.card.style.viewTransitionName = "card-morph-surface";
  els.card.dataset.vtCardActive = "1";
  if (els.icon) {
    els.icon.style.viewTransitionName = "card-morph-icon";
    els.icon.dataset.vtCardActive = "1";
  }
  if (els.title) {
    els.title.style.viewTransitionName = "card-morph-title";
    els.title.dataset.vtCardActive = "1";
  }
  return true;
}

function isCardInViewport(key: string): boolean {
  const els = findCardElements(key);
  if (!els) return false;
  const rect = els.card.getBoundingClientRect();
  return rect.width > 0 && rect.height > 0 && rect.bottom > 56 && rect.top < window.innerHeight;
}

/**
 * Coordinates a shared-element card-to-dialog morph (card surface + brand icon +
 * title text) using the browser View Transitions API, with automatic reduced-motion
 * and unsupported-browser fallback.
 */
export function useCardMorph<T>(getKey: (value: T) => string) {
  const reduced = useMediaQuery("(prefers-reduced-motion: reduce)");
  const [active, setActive] = useState<T | null>(null);
  const activeRef = useRef<T | null>(null);
  activeRef.current = active;
  const transitionRef = useRef<ViewTransitionLike | null>(null);
  const getKeyRef = useRef(getKey);
  getKeyRef.current = getKey;

  const canMorph =
    !reduced &&
    typeof document !== "undefined" &&
    typeof (document as DocumentWithVT).startViewTransition === "function";

  useEffect(() => () => {
    transitionRef.current?.skipTransition?.();
    transitionRef.current = null;
    clearCardMarkers();
    delete document.documentElement.dataset.cardTransition;
  }, []);

  const open = useCallback((value: T) => {
    const key = getKeyRef.current(value);
    const startVT = (document as DocumentWithVT).startViewTransition?.bind(document);
    if (!canMorph || !startVT || !isCardInViewport(key)) {
      setActive(value);
      return;
    }

    transitionRef.current?.skipTransition?.();
    if (!applyCardMarkers(key)) {
      setActive(value);
      return;
    }
    document.documentElement.dataset.cardTransition = "open";

    const vt = startVT(() => {
      clearCardMarkers();
      flushSync(() => {
        setActive(value);
      });
      if (!document.querySelector('[data-slot="dialog-popup"][data-morph="true"]')) {
        return new Promise<void>((resolve) => {
          requestAnimationFrame(() => resolve());
        });
      }
    });
    void vt.ready?.catch(handleSkippedTransition);
    transitionRef.current = vt;
    void vt.finished.finally(() => {
      if (transitionRef.current === vt) {
        transitionRef.current = null;
        clearCardMarkers();
        delete document.documentElement.dataset.cardTransition;
      }
    });
  }, [canMorph]);

  const close = useCallback((options?: { instant?: boolean }) => {
    const current = activeRef.current;
    if (!current) return;

    if (!options?.instant) {
      playUiSound("close");
    }

    const key = getKeyRef.current(current);
    const startVT = (document as DocumentWithVT).startViewTransition?.bind(document);
    if (!canMorph || options?.instant || !startVT || !isCardInViewport(key)) {
      clearCardMarkers();
      delete document.documentElement.dataset.cardTransition;
      setActive(null);
      return;
    }

    transitionRef.current?.skipTransition?.();
    document.documentElement.dataset.cardTransition = "close";

    const vt = startVT(() => {
      flushSync(() => {
        setActive(null);
      });
      applyCardMarkers(key);
    });
    void vt.ready?.catch(handleSkippedTransition);
    transitionRef.current = vt;
    void vt.finished.finally(() => {
      if (transitionRef.current === vt) {
        transitionRef.current = null;
        clearCardMarkers();
        delete document.documentElement.dataset.cardTransition;
      }
    });
  }, [canMorph]);

  return {
    active,
    activeKey: active ? getKey(active) : null,
    canMorph,
    open,
    close,
  };
}
