import { Eye, EyeOff } from "kubai-icons-react/duotone";
import { Button } from "@/components/ui/button";
import { usePresentation } from "@/presentation";

export function maskClientKey(key: string): string {
  if (key.length <= 8) return "•".repeat(Math.max(key.length, 8));
  return `${key.slice(0, 6)}${"•".repeat(12)}`;
}

export function ClientKeyDisplay({ value, visible, onToggle }: {
  value: string;
  visible: boolean;
  onToggle: () => void;
}) {
  const { t } = usePresentation();
  return <div className="flex min-w-0 items-center gap-2">
    <span className="truncate">{visible ? value : maskClientKey(value)}</span>
    <Button
      size="icon-sm"
      type="button"
      variant="ghost"
      aria-label={visible ? t("隐藏客户端密钥") : t("显示客户端密钥")}
      aria-pressed={visible}
      disabled={!value}
      onClick={onToggle}
    >
      {visible ? <Eye size={16} trigger="auto" /> : <EyeOff size={16} trigger="auto" />}
    </Button>
  </div>;
}
