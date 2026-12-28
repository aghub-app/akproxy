import type { KeySubscription } from "@/lib/providers";

export const sessionLimitProviders = new Set(["codex", "claude", "xai", "devin", "antigravity", "kimi", "kimi-ai", "kimi.ai", "meta", "copilot"]);

export const deviceLoginConfig: Record<string, { event: string; title: string }> = {
  meta: { event: "login:meta-code", title: "授权 Meta 账号" },
  copilot: { event: "login:copilot-code", title: "授权 GitHub Copilot 账号" },
};

type CatalogGuide = {
  title: string;
  consoleLabel: string;
  consoleURL: string;
  keyPlaceholder: string;
  steps: string[];
};

export const catalogGuides: Record<KeySubscription, CatalogGuide> = {
  "opencode-go": {
    title: "添加 OpenCode Go 账号",
    consoleLabel: "打开 OpenCode Console",
    consoleURL: "https://opencode.ai/console",
    keyPlaceholder: "oc_sk_...",
    steps: [
      "打开 OpenCode Console 选择工作区，确认已开通 OpenCode Go 订阅，从账号菜单进入「API keys」（所有者或管理员也可在侧边栏打开「API › API keys」）。",
      "点击「Create API key」并填写名称（如出现「For」选项请保持选择「Me」），按需调整有效期或权限后点击「Create」。",
      "完整密钥仅在创建后显示一次，立即复制生成的 Key，粘贴到下方输入框并提交校验。",
    ],
  },
  commandcode: {
    title: "添加 Command Code Goat 账号",
    consoleLabel: "打开 Command Code API keys",
    consoleURL: "https://commandcode.ai/settings/keys",
    keyPlaceholder: "CMD_API_KEY",
    steps: [
      "打开 Command Code「API keys」页面并登录账号，确认已订阅 GOAT 或更高套餐。",
      "在「User API Keys」卡片右上角点击「Generate API key」生成一把新的 API Key。",
      "复制生成的 Key，粘贴到下方输入框并提交校验。",
    ],
  },
};
