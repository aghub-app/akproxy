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
  { id: "codex", label: "Codex", hint: "ChatGPT Plus · Pro · Business", icon: CodexColor },
  { id: "grok", label: "Grok", hint: "SuperGrok · X Premium+", icon: GrokMono },
  { id: "claude", label: "Claude", hint: "Pro · Max · Team", icon: ClaudeColor },
  { id: "gemini", label: "Gemini", hint: "Antigravity · AI Pro · Ultra", icon: GeminiColor },
  { id: "kimi", label: "Kimi", hint: "Coding Plan · 中文 / 国际站", icon: KimiMono },
  { id: "devin", label: "Devin", hint: "Core · Team · Enterprise", icon: DevinColor },
  { id: "meta", label: "Meta", hint: "Muse 订阅 · 设备码登录", icon: MetaAIColor },
  { id: "copilot", label: "GitHub Copilot", hint: "Pro · Pro+ · 设备码登录", icon: GithubCopilotMono },
  { id: "opencode-go", label: "OpenCode Go", hint: "Go 订阅 · API Key 绑定", icon: OpenCodeMono },
  { id: "commandcode", label: "Command Code Goat", hint: "GOAT 套餐 · API Key 绑定", icon: CommandCodeColor },
] as const satisfies readonly { id: string; label: string; hint: string; icon: FC<{ size?: number }> }[];

export type Subscription = typeof subscriptions[number];
export type SubscriptionID = Subscription["id"];
export type KeySubscription = "opencode-go" | "commandcode";

export function usesKey(id: SubscriptionID): id is KeySubscription {
  return id === "opencode-go" || id === "commandcode";
}
