import type { UpdatePrefsStatus } from "../../bindings/akproxy/models";

const RELEASES_TAG_BASE = "https://github.com/aghub-app/akproxy/releases/tag/";

export type UpdateAction = "check" | "download" | "restart";

export function updatePrompt(state: `${UpdatePrefsStatus["state"]}`) {
  switch (state) {
    case "available":
      return { title: "发现新版本 v{version}", detail: "", action: "download", button: "下载", dismiss: "忽略" } as const;
    case "ready":
      return { title: "新版本 v{version} 已就绪", detail: "重启时代理会暂时停止", action: "restart", button: "重启更新", dismiss: "稍后" } as const;
    case "downloading":
      return { title: "正在更新到 v{version}", detail: "", action: null, button: "", dismiss: "关闭" } as const;
    case "check-failed":
      return { title: "检查失败", detail: "无法获取更新，请稍后重试", action: "check", button: "重试", dismiss: "关闭" } as const;
    case "download-failed":
      return { title: "更新失败", detail: "无法准备更新，请重新下载", action: "download", button: "重试", dismiss: "关闭" } as const;
    case "restart-failed":
      return { title: "重启失败", detail: "更新已保留，请再次尝试重启", action: "restart", button: "重试", dismiss: "关闭" } as const;
    default:
      return null;
  }
}

export function formatVersionTag(version: string) {
  const trimmed = version.trim();
  if (!trimmed || trimmed === "dev") return "";
  return trimmed.startsWith("v") ? trimmed : `v${trimmed}`;
}

export function releaseTagURL(version: string) {
  const tag = formatVersionTag(version);
  return tag ? `${RELEASES_TAG_BASE}${encodeURIComponent(tag)}` : "";
}

export function versionTransition(currentVersion: string, targetVersion: string) {
  const from = formatVersionTag(currentVersion);
  const to = formatVersionTag(targetVersion);
  if (!from || !to || from === to) return "";
  return `${from} → ${to}`;
}

export function downloadPercent(written: number, total: number) {
  if (total <= 0) return null;
  return Math.max(0, Math.min(100, Math.round((written / total) * 100)));
}
