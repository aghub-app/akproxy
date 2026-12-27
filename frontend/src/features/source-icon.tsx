import DeepSeek from "@lobehub/icons/es/DeepSeek/components/Color";
import OpenRouter from "@lobehub/icons/es/OpenRouter/components/Color";
import OpenCode from "@lobehub/icons/es/OpenCode/components/Mono";
import Qwen from "@lobehub/icons/es/Qwen/components/Color";
import Minimax from "@lobehub/icons/es/Minimax/components/Color";
import Moonshot from "@lobehub/icons/es/Moonshot/components/Mono";
import SiliconCloud from "@lobehub/icons/es/SiliconCloud/components/Color";
import Nvidia from "@lobehub/icons/es/Nvidia/components/Color";
import Zhipu from "@lobehub/icons/es/Zhipu/components/Color";
import Mistral from "@lobehub/icons/es/Mistral/components/Color";
import Fireworks from "@lobehub/icons/es/Fireworks/components/Color";
import Cohere from "@lobehub/icons/es/Cohere/components/Color";
import Groq from "@lobehub/icons/es/Groq/components/Mono";
import Volcengine from "@lobehub/icons/es/Volcengine/components/Color";
import Poe from "@lobehub/icons/es/Poe/components/Color";
import Ollama from "@lobehub/icons/es/Ollama/components/Mono";
import HuggingFace from "@lobehub/icons/es/HuggingFace/components/Color";
import ZenMux from "@lobehub/icons/es/ZenMux/components/Mono";
import Novita from "@lobehub/icons/es/Novita/components/Color";
import { CubeIcon } from "@phosphor-icons/react";
import type { FC } from "react";

const brands: Record<string, FC<{ size?: number }>> = {
  deepseek: DeepSeek, openrouter: OpenRouter, opencode: OpenCode, alibaba: Qwen,
  "alibaba-cn": Qwen, qwen: Qwen, minimax: Minimax, "minimax-cn": Minimax,
  "minimax-coding-plan": Minimax, "minimax-cn-coding-plan": Minimax,
  moonshotai: Moonshot, "moonshotai-cn": Moonshot, siliconflow: SiliconCloud,
  "siliconflow-cn": SiliconCloud, nvidia: Nvidia, zai: Zhipu, zhipuai: Zhipu,
  "zhipuai-coding-plan": Zhipu, volcengine: Volcengine, poe: Poe,
  "ollama-cloud": Ollama, huggingface: HuggingFace, zenmux: ZenMux, "novita-ai": Novita,
  mistral: Mistral, "fireworks-ai": Fireworks, cohere: Cohere, groq: Groq,
};

export function SourceIcon({ templateId, size = 16 }: { templateId?: string; size?: number }) {
  const Icon = templateId && Object.hasOwn(brands, templateId) ? brands[templateId] : null;
  return Icon ? <Icon size={size} /> : <CubeIcon size={size} weight="duotone" />;
}
