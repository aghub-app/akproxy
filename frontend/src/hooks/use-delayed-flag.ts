import { useEffect, useRef, useState } from "react";

/**
 * Delays showing a transient indicator (e.g. a loading spinner) until `active`
 * stays true for `delayMs`, and once shown keeps it visible for at least
 * `minVisibleMs` so quick local IPC calls never flash.
 */
export function useDelayedFlag(
  active: boolean,
  delayMs = 300,
  minVisibleMs = 500,
): boolean {
  const [visible, setVisible] = useState(false);
  const shownAtRef = useRef<number | null>(null);

  useEffect(() => {
    if (active) {
      if (visible) return;
      const timer = window.setTimeout(() => {
        shownAtRef.current = Date.now();
        setVisible(true);
      }, delayMs);
      return () => window.clearTimeout(timer);
    }

    if (!visible) {
      shownAtRef.current = null;
      return;
    }

    const elapsed = shownAtRef.current === null ? minVisibleMs : Date.now() - shownAtRef.current;
    const remaining = Math.max(0, minVisibleMs - elapsed);
    const timer = window.setTimeout(() => {
      shownAtRef.current = null;
      setVisible(false);
    }, remaining);
    return () => window.clearTimeout(timer);
  }, [active, delayMs, minVisibleMs, visible]);

  return visible;
}
