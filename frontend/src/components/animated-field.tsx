import { type ReactNode } from "react";
import { motion, useIsPresent } from "motion/react";
import { useUIMotion } from "@/lib/ui-motion";

export function AnimatedField({ children }: { children: (present: boolean) => ReactNode }) {
  const present = useIsPresent();
  const { reduced, transition } = useUIMotion(0.2);
  const collapsed = reduced
    ? { opacity: 0 }
    : { height: 0, opacity: 0, y: -4 };
  const expanded = reduced
    ? { opacity: 1 }
    : { height: "auto", opacity: 1, y: 0 };

  return (
    <motion.div
      initial={collapsed}
      animate={expanded}
      exit={collapsed}
      transition={transition}
      className="overflow-hidden"
      inert={!present}
      aria-hidden={!present}
    >
      {children(present)}
    </motion.div>
  );
}
