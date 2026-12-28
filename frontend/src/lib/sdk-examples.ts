export const sdkOptions = [
  { id: "openai-python", label: "Python", lang: "python" },
  { id: "openai-node", label: "Node.js", lang: "typescript" },
  { id: "ai-sdk", label: "AI SDK", lang: "typescript" },
  { id: "xsai", label: "xsAI", lang: "typescript" },
  { id: "litellm", label: "LiteLLM", lang: "python" },
] as const;

export type SdkId = (typeof sdkOptions)[number]["id"];

export function isSdkId(value: unknown): value is SdkId {
  return sdkOptions.some((item) => item.id === value);
}

function codeString(value: string): string {
  const escaped = value.replaceAll("\\", "\\\\").replaceAll('"', '\\"').replaceAll("\n", "\\n").replaceAll("\r", "\\r");
  return `"${escaped}"`;
}

export function sdkExample(id: SdkId, address: string, key: string, model = "<MODEL_ID>"): string {
  const base = codeString(address.replace(/\/$/, "") + "/v1");
  const baseWithSlash = codeString(address.replace(/\/$/, "") + "/v1/");
  const secret = codeString(key);
  const modelValue = codeString(model);
  const litellmModel = codeString(`openai/${model}`);
  switch (id) {
    case "openai-python":
      return `from openai import OpenAI\n\nclient = OpenAI(\n    api_key=${secret},\n    base_url=${base},\n)`;
    case "openai-node":
      return `import OpenAI from "openai";\n\nconst client = new OpenAI({\n  apiKey: ${secret},\n  baseURL: ${base},\n});`;
    case "ai-sdk":
      return `import { createOpenAI } from "@ai-sdk/openai";\n\nconst openai = createOpenAI({\n  apiKey: ${secret},\n  baseURL: ${base},\n});`;
    case "xsai":
      return `import { chat, generateText } from "xsai";\n\nconst { text } = await generateText(\n  chat({\n    apiKey: ${secret},\n    baseURL: ${baseWithSlash},\n    model: ${modelValue},\n  }),\n  { input: "Hello!" },\n);`;
    case "litellm":
      return `from litellm import completion\n\nresponse = completion(\n    model=${litellmModel},\n    api_base=${base},\n    api_key=${secret},\n    messages=[{"role": "user", "content": "Hello!"}],\n)`;
  }
}
