export const subscriptionDescriptors = [
  {"id":"codex","order":0,"name":"Codex","authKind":"oauth","supportsUsage":true,"sites":["codex"],"providerAliases":["codex"],"deviceEvent":""},
  {"id":"grok","order":1,"name":"Grok","authKind":"oauth","supportsUsage":true,"sites":["grok"],"providerAliases":["xai"],"deviceEvent":""},
  {"id":"claude","order":2,"name":"Claude","authKind":"oauth","supportsUsage":true,"sites":["claude"],"providerAliases":["claude"],"deviceEvent":""},
  {"id":"gemini","order":3,"name":"Gemini","authKind":"oauth","supportsUsage":true,"sites":["gemini"],"providerAliases":["antigravity"],"deviceEvent":""},
  {"id":"kimi","order":4,"name":"Kimi","authKind":"oauth","supportsUsage":true,"sites":["kimi","kimi-ai"],"providerAliases":["kimi","kimi-ai","kimi.ai"],"deviceEvent":""},
  {"id":"devin","order":5,"name":"Devin","authKind":"oauth","supportsUsage":true,"sites":["devin"],"providerAliases":["devin"],"deviceEvent":""},
  {"id":"meta","order":6,"name":"Meta","authKind":"device","supportsUsage":true,"sites":["meta"],"providerAliases":["meta"],"deviceEvent":"login:meta-code"},
  {"id":"copilot","order":7,"name":"GitHub Copilot","authKind":"device","supportsUsage":true,"sites":["copilot"],"providerAliases":["copilot"],"deviceEvent":"login:copilot-code"},
  {"id":"opencode-go","order":8,"name":"OpenCode Go","authKind":"api-key","supportsUsage":true,"sites":[],"providerAliases":[],"deviceEvent":""},
  {"id":"commandcode","order":9,"name":"Command Code Goat","authKind":"api-key","supportsUsage":true,"sites":[],"providerAliases":[],"deviceEvent":""},
] as const;
