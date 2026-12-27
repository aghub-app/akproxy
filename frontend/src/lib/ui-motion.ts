import { useMediaQuery } from "@/hooks/use-media-query";

const easeOut = [0.23, 1, 0.32, 1] as const;

export function useUIMotion(duration: number) {
  const reduced = useMediaQuery("(prefers-reduced-motion: reduce)");
  return {
    reduced,
    transition: { type: "tween" as const, duration: reduced ? 0.1 : duration, ease: easeOut },
  };
}
