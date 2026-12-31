import { useLayoutEffect, useRef } from "react";

// A single background follows the selected item. Measuring layout offsets
// keeps press transforms out of the geometry and supports unequal labels.
export function SelectionIndicator({ value, selector }: { value: string; selector: string }) {
  const ref = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const indicator = ref.current;
    const parent = indicator?.parentElement;
    if (!indicator || !parent) return;
    const active = parent.querySelector<HTMLElement>(selector);
    if (!active) {
      delete parent.dataset.indicator;
      return;
    }

    let last = "";
    const measure = (animate: boolean) => {
      const { offsetTop: top, offsetLeft: left, offsetWidth, offsetHeight } = active;
      const right = Math.max(0, parent.clientWidth - left - offsetWidth);
      const bottom = Math.max(0, parent.clientHeight - top - offsetHeight);
      const clip = `inset(${top}px ${right}px ${bottom}px ${left}px round var(--indicator-radius, var(--taste-radius)))`;
      // ResizeObserver also fires on subscription. Don't cancel a transition
      // already in progress when the measured target hasn't moved.
      if (last === clip) return;
      last = clip;
      indicator.dataset.animate = String(animate);
      indicator.style.clipPath = clip;
      parent.dataset.indicator = "ready";
    };

    measure(parent.dataset.indicator === "ready");
    const observer = new ResizeObserver(() => measure(false));
    observer.observe(parent);
    observer.observe(active);
    return () => observer.disconnect();
  }, [value, selector]);

  return <span ref={ref} aria-hidden className="selection-indicator" />;
}
