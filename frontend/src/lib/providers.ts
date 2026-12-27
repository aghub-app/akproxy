import ClaudeColor from "@lobehub/icons/es/Claude/components/Color";
import CodexColor from "@lobehub/icons/es/Codex/components/Color";
import CommandCodeColor from "@lobehub/icons/es/CommandCode/components/Color";
import DevinColor from "@lobehub/icons/es/Devin/components/Color";
import GeminiColor from "@lobehub/icons/es/Gemini/components/Color";
import GithubCopilotMono from "@lobehub/icons/es/GithubCopilot/components/Mono";
import GrokMono from "@lobehub/icons/es/Grok/components/Mono";
import KimiMono from "@lobehub/icons/es/Kimi/components/Mono";
import MetaAIColor from "@lobehub/icons/es/MetaAI/components/Color";
import OpenCodeMono from "@lobehub/icons/es/OpenCode/components/Mono";
import type { FC } from "react";

export const subscriptions = [
  { id: "codex", label: "Codex", icon: CodexColor },
  { id: "grok", label: "Grok", icon: GrokMono },
  { id: "claude", label: "Claude", icon: ClaudeColor },
  { id: "gemini", label: "Gemini", icon: GeminiColor },
  { id: "kimi", label: "Kimi", icon: KimiMono },
  { id: "devin", label: "Devin", icon: DevinColor },
  { id: "meta", label: "Meta", icon: MetaAIColor },
  { id: "copilot", label: "GitHub Copilot", icon: GithubCopilotMono },
  { id: "opencode-go", label: "OpenCode Go", icon: OpenCodeMono },
  { id: "commandcode", label: "Command Code Goat", icon: CommandCodeColor },
] as const satisfies readonly { id: string; label: string; icon: FC<{ size?: number }> }[];

export type Subscription = typeof subscriptions[number];
export type SubscriptionID = Subscription["id"];
export type KeySubscription = "opencode-go" | "commandcode";

export function usesKey(id: SubscriptionID): id is KeySubscription {
  return id === "opencode-go" || id === "commandcode";
}
