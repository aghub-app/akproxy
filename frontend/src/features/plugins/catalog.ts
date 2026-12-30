import type { TranslateFn, TranslationKey } from "@/lib/i18n";
import { contains, type Listing } from "@/lib/plugins";

export type Category = "provider" | "middleware";
export const categories: Category[] = ["provider", "middleware"];

// Short shelf copy only. Review and configuration always show the full publisher description.
const introductions: [string, TranslationKey][] = [
  ["opencode-cursor-auth", "使用 Cursor 订阅中的模型，支持工具调用。"],
  ["opencode-copilot-auth", "连接个人或企业账号，查看剩余额度。"],
  ["opencode-zed-auth", "使用 Zed 托管的 Claude、GPT 和 Gemini。"],
  ["opencode-v0-auth", "接入 v0 Mini、Pro 和 Max。"],
  ["opencode-kiro-auth", "接入 Kiro 订阅，支持沿用 CLI 登录。"],
  ["opencode-minimax-auth", "接入国内站或国际站的编程套餐。"],
  ["opencode-devin-auth", "登录 Devin 或沿用 CLI 的登录状态。"],
  ["opencode-cloudflare-workers-ai-auth", "在 Cloudflare 上调用开源模型。"],
  ["opencode-colab-auth", "在自己的 Colab 运行时上运行开源模型。"],
  ["opencode-cline-auth", "使用 Cline 账号接入可用模型。"],
  ["middleware-model-map", "替换请求中的模型，回复保留原名。"],
  ["middleware-system-prompt", "给指定模型或客户端的请求加上系统提示词。"],
  ["middleware-fix-tool-args", "修复工具调用参数的格式错误。"],
  ["middleware-codex-image-history", "保留本轮图片，减少重复发送历史图片。"],
  ["middleware-history-trim", "精简重复消息，截短过长的工具输出。"],
  ["middleware-empty-reply", "遇到空回复时，让客户端发起重试。"],
];

const featured = new Map(
  introductions.map(([name, key], rank) => ["@magpie-community/" + name, { key, rank }] as const),
);

export function categoryOf(item: Listing): Category {
  // A dual entry has one management row. Its provider is also available in Add subscription.
  return item.kind === "provider" ? "provider" : "middleware";
}

export function browseEntries(entries: Listing[], t: TranslateFn) {
  return entries.map((item) => {
    const info = item.local ? undefined : featured.get(item.package);
    const summary = info ? t(info.key) : "";
    return {
      item,
      summary,
      rank: info?.rank ?? featured.size,
      matches: (q: string) => contains(item, q) || summary.toLowerCase().includes(q.trim().toLowerCase()),
    };
  });
}

export type Entry = ReturnType<typeof browseEntries>[number];
