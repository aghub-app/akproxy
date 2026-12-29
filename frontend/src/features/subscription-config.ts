import type { TranslationKey } from "@/lib/i18n";
import type { KeySubscription, SubscriptionID } from "@/lib/providers";
import { subscriptionDescriptors } from "../lib/subscriptions.generated.ts";

export const sessionLimitProviders = new Set<string>();
export const deviceLoginEvents = new Map<SubscriptionID, string>();
export const siteLabels: Record<string, TranslationKey> = { kimi: "中文站", "kimi-ai": "国际站" };

for (const service of subscriptionDescriptors) {
  if (service.supportsUsage && service.authKind !== "api-key") {
    for (const provider of service.providerAliases) sessionLimitProviders.add(provider);
  }
  if (service.authKind === "device") {
    deviceLoginEvents.set(service.id, service.deviceEvent);
  }
}

type CatalogGuide = {
  title: TranslationKey;
  consoleLabel: TranslationKey;
  consoleURL: string;
  keyPlaceholder: string;
  steps: TranslationKey[];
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
