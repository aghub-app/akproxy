import ClaudeColor from "@lobehub/icons/es/Claude/components/Color";
import CodexColor from "@lobehub/icons/es/Codex/components/Color";
import OpenCodeMono from "@lobehub/icons/es/OpenCode/components/Mono";
import { Download } from "kubai-icons-react/duotone";
import type { FC } from "react";
import ccSwitchIcon from "@/assets/images/cc-switch.png";
import magpieIcon from "@/assets/images/magpie.png";

const imageIcons: Record<string, string> = {
  magpie: magpieIcon,
  "cc-switch": ccSwitchIcon,
};

const brandIcons: Record<string, FC<{ size?: number }>> = {
  "claude-code": ClaudeColor,
  "codex-cli": CodexColor,
  opencode: OpenCodeMono,
};

export function LocalOriginIcon({
  originId,
  label,
  size = 24,
}: {
  originId: string;
  label?: string;
  size?: number;
}) {
  const imageSrc = Object.hasOwn(imageIcons, originId) ? imageIcons[originId] : null;
  if (imageSrc) {
    const imgSize = size + 4;
    return (
      <img
        src={imageSrc}
        alt={label ?? originId}
        width={imgSize}
        height={imgSize}
        decoding="async"
        className="shrink-0 rounded-md object-contain"
        style={{ width: imgSize, height: imgSize }}
      />
    );
  }
  const Brand = Object.hasOwn(brandIcons, originId) ? brandIcons[originId] : null;
  if (Brand) {
    return <Brand size={size} />;
  }
  return <Download size={size} trigger="none" />;
}
