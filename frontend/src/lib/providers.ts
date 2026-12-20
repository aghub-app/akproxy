import ClaudeColor from "@lobehub/icons/es/Claude/components/Color";
import CodexColor from "@lobehub/icons/es/Codex/components/Color";
import DevinColor from "@lobehub/icons/es/Devin/components/Color";
import GeminiColor from "@lobehub/icons/es/Gemini/components/Color";
import GithubCopilotMono from "@lobehub/icons/es/GithubCopilot/components/Mono";
import GrokMono from "@lobehub/icons/es/Grok/components/Mono";
import KimiMono from "@lobehub/icons/es/Kimi/components/Mono";
import MetaAIColor from "@lobehub/icons/es/MetaAI/components/Color";
import { CodeBlockIcon, PlugsConnectedIcon, TerminalWindowIcon } from "@phosphor-icons/react";
import { createElement, type FC } from "react";

const OpenCodeGoIcon: FC<{ size?: number }> = ({ size }) =>
  createElement(TerminalWindowIcon, { size, weight: "duotone" });

const CommandCodeIcon: FC<{ size?: number }> = ({ size }) =>
  createElement(CodeBlockIcon, { size, weight: "duotone" });

const CustomAPIIcon: FC<{ size?: number }> = ({ size }) =>
  createElement(PlugsConnectedIcon, { size, weight: "duotone" });

export const providerPages: { to: string; label: string; icon: FC<{ size?: number }> }[] = [
  { to: "/codex", label: "Codex", icon: CodexColor },
  { to: "/grok", label: "Grok", icon: GrokMono },
  { to: "/claude", label: "Claude", icon: ClaudeColor },
  { to: "/gemini", label: "Gemini", icon: GeminiColor },
  { to: "/kimi", label: "Kimi", icon: KimiMono },
  { to: "/devin", label: "Devin", icon: DevinColor },
  { to: "/meta", label: "Meta", icon: MetaAIColor },
  { to: "/copilot", label: "GitHub Copilot", icon: GithubCopilotMono },
  { to: "/opencode-go", label: "OpenCode Go", icon: OpenCodeGoIcon },
  { to: "/commandcode", label: "Command Code Goat", icon: CommandCodeIcon },
  { to: "/custom", label: "自定义", icon: CustomAPIIcon },
];
