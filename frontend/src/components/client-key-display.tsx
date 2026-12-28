import { Eye, EyeOff } from "kubai-icons-react/duotone";
import { Button } from "@/components/ui/button";
import { Tooltip, TooltipPopup, TooltipTrigger } from "@/components/ui/tooltip";
import { usePresentation } from "@/presentation";

export function maskClientKey(key: string): string {
  const chars = Array.from(key.trim());
  if (chars.length <= 8) return "•".repeat(Math.max(chars.length, 8));
  const prefixLen = key.startsWith("sk-") ? 5 : 4;
  return `${chars.slice(0, prefixLen).join("")}…${chars.slice(-4).join("")}`;
}

export function ClientKeyDisplay({ value, visible, onToggle }: {
  value: string;
  visible: boolean;
  onToggle: () => void;
}) {
  const { t } = usePresentation();
  const label = visible ? t("隐藏客户端密钥") : t("显示客户端密钥");
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="min-w-0 flex-1 truncate">{visible ? value : maskClientKey(value)}</span>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              size="icon-sm"
              type="button"
              variant="ghost"
              aria-label={label}
              aria-pressed={visible}
              disabled={!value}
              onClick={onToggle}
            />
          }
        >
          {visible ? <Eye size={16} trigger="auto" /> : <EyeOff size={16} trigger="auto" />}
        </TooltipTrigger>
        <TooltipPopup>{label}</TooltipPopup>
      </Tooltip>
    </div>
  );
}
