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
import { subscriptionDescriptors } from "./subscriptions.generated";

type Descriptor = typeof subscriptionDescriptors[number];
export type SubscriptionID = Descriptor["id"];
export type KeySubscription = Extract<Descriptor, { authKind: "api-key" }>["id"];

const branding = {
  "codex": { hint: "ChatGPT Plus · Pro · Business", icon: CodexColor },
  "grok": { hint: "SuperGrok · X Premium+", icon: GrokMono },
  "claude": { hint: "Pro · Max · Team", icon: ClaudeColor },
  "gemini": { hint: "Antigravity · AI Pro · Ultra", icon: GeminiColor },
  "kimi": { hint: "Coding Plan · 中文 / 国际站", icon: KimiMono },
  "devin": { hint: "Core · Team · Enterprise", icon: DevinColor },
  "meta": { hint: "Muse 订阅 · 设备码登录", icon: MetaAIColor },
  "copilot": { hint: "Pro · Pro+ · 设备码登录", icon: GithubCopilotMono },
  "opencode-go": { hint: "Go 订阅 · API Key 绑定", icon: OpenCodeMono },
  "commandcode": { hint: "GOAT 套餐 · API Key 绑定", icon: CommandCodeColor },
} satisfies Record<SubscriptionID, { hint: string; icon: FC<{ size?: number }> }>;

export const subscriptions = subscriptionDescriptors.map((service) => ({
  ...service, label: service.name, ...branding[service.id],
}));
export type Subscription = typeof subscriptions[number];

export function usesKey(id: string): id is KeySubscription {
  return subscriptionDescriptors.some((service) => service.id === id && service.authKind === "api-key");
}
