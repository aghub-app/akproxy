import { RotateCw } from "kubai-icons-react/duotone";
import { Check } from "kubai-icons-react/line";
import { useEffect, useRef, useState } from "react";
import { Button, type ButtonProps } from "@/components/ui/button";
import { cn } from "@/lib/utils";

const SPIN_PERIOD_MS = 560;
const DECEL_EASING = "cubic-bezier(0.61, 1, 0.88, 1)";
const DECEL_SLOPE = 1.64;
const DECEL_ARC_MAX = 115;
const MIN_DECEL_ARC = 55;
const MIN_SPIN_BEFORE_SHORT_SETTLE_MS = 220;
const DONE_HOLD_MS = 1100;

function prefersReducedMotion(): boolean {
  return typeof window !== "undefined"
    && typeof window.matchMedia === "function"
    && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

function readAngleFromElement(el: HTMLElement): number {
  const transform = getComputedStyle(el).transform;
  if (!transform || transform === "none") return 0;
  const match = transform.match(/^matrix\(([^)]+)\)$/);
  if (!match) return 0;
  const parts = match[1].split(",").map(Number);
  if (parts.length < 2 || Number.isNaN(parts[0]) || Number.isNaN(parts[1])) return 0;
  const deg = Math.atan2(parts[1], parts[0]) * (180 / Math.PI);
  return ((deg % 360) + 360) % 360;
}

function readAnimationTimeMs(anim: Animation): number {
  const ct = anim.currentTime;
  if (typeof ct === "number") return ct;
  if (ct && "value" in ct) return Number(ct.value);
  return 0;
}

export function RefreshIcon({
  refreshing,
  failed = false,
  size = 15,
  className,
  onDoneChange,
}: {
  refreshing: boolean;
  failed?: boolean;
  size?: number;
  className?: string;
  onDoneChange?: (done: boolean) => void;
}) {
  const spinElRef = useRef<HTMLSpanElement | null>(null);
  const animRef = useRef<Animation | null>(null);
  const modeRef = useRef<"idle" | "spinning" | "settling">("idle");
  const spinStartDegRef = useRef(0);
  const spinStartMsRef = useRef(0);
  const wasRefreshingRef = useRef(false);
  const failedRef = useRef(failed);
  const doneTimerRef = useRef<number | null>(null);
  const [done, setDone] = useState(false);
  const [reducedSpinning, setReducedSpinning] = useState(false);

  failedRef.current = failed;

  function updateDone(next: boolean) {
    setDone(next);
    onDoneChange?.(next);
  }

  function clearDoneTimer() {
    if (doneTimerRef.current !== null) {
      window.clearTimeout(doneTimerRef.current);
      doneTimerRef.current = null;
    }
  }

  function cancelAnim() {
    const anim = animRef.current;
    if (anim) {
      anim.onfinish = null;
      anim.cancel();
      animRef.current = null;
    }
    modeRef.current = "idle";
  }

  function showDoneBriefly() {
    if (failedRef.current) return;
    clearDoneTimer();
    updateDone(true);
    doneTimerRef.current = window.setTimeout(() => {
      doneTimerRef.current = null;
      updateDone(false);
    }, DONE_HOLD_MS);
  }

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia("(prefers-reduced-motion: reduce)");
    const onChange = () => {
      if (mq.matches && animRef.current) {
        const wasSpinning = modeRef.current === "spinning";
        cancelAnim();
        setReducedSpinning(wasSpinning);
      }
    };
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);

  useEffect(() => {
    const el = spinElRef.current;
    const prev = wasRefreshingRef.current;
    wasRefreshingRef.current = refreshing;

    if (refreshing && !prev) {
      clearDoneTimer();
      updateDone(false);

      if (prefersReducedMotion() || !el || typeof el.animate !== "function") {
        cancelAnim();
        setReducedSpinning(true);
        return;
      }

      setReducedSpinning(false);
      const startDeg = modeRef.current === "settling" ? readAngleFromElement(el) : 0;
      cancelAnim();

      spinStartDegRef.current = startDeg;
      spinStartMsRef.current = performance.now();
      modeRef.current = "spinning";
      animRef.current = el.animate(
        [
          { transform: `rotate(${startDeg}deg)` },
          { transform: `rotate(${startDeg + 360}deg)` },
        ],
        {
          duration: SPIN_PERIOD_MS,
          iterations: Infinity,
          easing: "linear",
        },
      );
      return;
    }

    if (!refreshing && prev) {
      setReducedSpinning(false);

      if (prefersReducedMotion() || !el || typeof el.animate !== "function") {
        cancelAnim();
        showDoneBriefly();
        return;
      }

      const activeAnim = animRef.current;
      const currentDeg = activeAnim && modeRef.current === "spinning"
        ? ((spinStartDegRef.current + (readAnimationTimeMs(activeAnim) / SPIN_PERIOD_MS) * 360) % 360 + 360) % 360
        : readAngleFromElement(el);
      const elapsedMs = performance.now() - spinStartMsRef.current;
      cancelAnim();

      let remaining = (360 - currentDeg) % 360;
      if (
        remaining < MIN_DECEL_ARC
        || (elapsedMs < MIN_SPIN_BEFORE_SHORT_SETTLE_MS && remaining < 180)
      ) {
        remaining += 360;
      }

      const targetDeg = currentDeg + remaining;
      const decelArc = Math.min(remaining, DECEL_ARC_MAX);
      const linearArc = remaining - decelArc;
      const linearMs = (linearArc / 360) * SPIN_PERIOD_MS;
      const decelMs = DECEL_SLOPE * (decelArc / 360) * SPIN_PERIOD_MS;
      const totalMs = Math.max(160, Math.round(linearMs + decelMs));

      const keyframes: Keyframe[] = linearArc > 1
        ? [
            { transform: `rotate(${currentDeg}deg)`, easing: "linear" },
            {
              transform: `rotate(${targetDeg - decelArc}deg)`,
              offset: linearMs / (linearMs + decelMs),
              easing: DECEL_EASING,
            },
            { transform: `rotate(${targetDeg}deg)` },
          ]
        : [
            { transform: `rotate(${currentDeg}deg)`, easing: DECEL_EASING },
            { transform: `rotate(${targetDeg}deg)` },
          ];

      modeRef.current = "settling";
      const settleAnim = el.animate(keyframes, {
        duration: totalMs,
        iterations: 1,
      });
      animRef.current = settleAnim;
      settleAnim.onfinish = () => {
        if (animRef.current === settleAnim) {
          animRef.current = null;
          modeRef.current = "idle";
          showDoneBriefly();
        }
      };
    }
  }, [refreshing]);

  useEffect(() => () => {
    clearDoneTimer();
    cancelAnim();
  }, []);

  const slotSize = size <= 14 ? "size-3.5" : "size-4";

  return (
    <span aria-hidden="true" className={cn("refresh-icon-slot", slotSize, className)}>
      <span className="refresh-icon-layer" data-role="spin" data-visible={done ? "false" : "true"}>
        <span
          ref={spinElRef}
          className="refresh-icon-spin"
          data-reduced-spinning={reducedSpinning ? "true" : undefined}
        >
          <RotateCw size={size} trigger="none" className="size-full" />
        </span>
      </span>
      <span className="refresh-icon-layer" data-role="check" data-visible={done ? "true" : "false"}>
        <Check size={size} trigger="none" className="size-full" />
      </span>
    </span>
  );
}

export interface RefreshButtonProps extends Omit<ButtonProps, "loading"> {
  refreshing: boolean;
  failed?: boolean;
  iconSize?: number;
}

export function RefreshButton({
  refreshing,
  failed = false,
  iconSize,
  size,
  className,
  disabled,
  onClick,
  children,
  ...props
}: RefreshButtonProps) {
  const [done, setDone] = useState(false);
  const resolvedIconSize = iconSize ?? (size === "sm" ? 14 : 15);

  return (
    <Button
      size={size}
      data-sound="refresh"
      data-refreshing={refreshing ? "true" : undefined}
      data-refresh-done={done ? "true" : undefined}
      aria-busy={refreshing || undefined}
      aria-disabled={refreshing || undefined}
      disabled={disabled}
      className={cn("refresh-btn", className)}
      onClick={(event) => {
        if (refreshing || disabled) return;
        onClick?.(event);
      }}
      {...props}
    >
      <RefreshIcon
        refreshing={refreshing}
        failed={failed}
        size={resolvedIconSize}
        onDoneChange={setDone}
      />
      {children}
    </Button>
  );
}
