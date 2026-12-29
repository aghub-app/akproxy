import { LoaderCircleIcon } from "kubai-icons-react/line";
import type React from "react";
import { usePresentation } from "@/presentation";
import { cn } from "@/lib/utils";

export function Spinner({
  className,
  ...props
}: React.ComponentProps<typeof LoaderCircleIcon>): React.ReactElement {
  const { t } = usePresentation();
  return (
    <LoaderCircleIcon
      aria-label={t("正在加载")}
      className={cn("animate-spin", className)}
      role="status"
      {...props}
    />
  );
}
