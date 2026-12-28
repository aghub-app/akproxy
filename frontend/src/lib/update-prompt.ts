import type { UpdatePrefsStatus } from "../../bindings/akproxy/models";

export type UpdateAction = "check" | "download" | "restart";

export function updatePrompt(state: `${UpdatePrefsStatus["state"]}`) {
  switch (state) {
    case "available":
      return { title: "发现新版本 v{version}", detail: "下载后可选择重启时间", action: "download", button: "下载", dismiss: "忽略" } as const;
    case "ready":
      return { title: "新版本 v{version} 已就绪", detail: "重启即可完成更新，代理将停止运行", action: "restart", button: "重启更新", dismiss: "稍后" } as const;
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

export function downloadPercent(written: number, total: number) {
  if (total <= 0) return null;
  return Math.max(0, Math.min(100, Math.round((written / total) * 100)));
}
