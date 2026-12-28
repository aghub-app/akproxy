import type { ServiceSettings as WireServiceSettings } from "../../bindings/akproxy/internal/desktop/models";
import type { ServiceSettings } from "./desktop";

export function normalizeService(input: WireServiceSettings): ServiceSettings {
  const proxyUrl = input.proxyUrl?.trim() ?? "";
  const proxyMode = input.proxyMode === "custom" || input.proxyMode === "system"
    ? input.proxyMode
    : proxyUrl ? "custom" : "system";
  const keys = input.clientApiKeys ?? [];
  const entries = (input.clientKeyEntries && input.clientKeyEntries.length > 0)
    ? input.clientKeyEntries.map((item) => ({
        key: item.key ?? "",
        label: item.label ?? "",
        createdAt: item.createdAt ?? "",
      }))
    : keys.map((key) => ({ key, label: "", createdAt: "" }));
  return {
    ...input,
    listenMode: input.listenMode === "all" || input.listenMode === "custom" ? input.listenMode : "local",
    customHost: input.customHost ?? "",
    clientApiKeys: keys,
    clientKeyEntries: entries,
    proxyMode,
    proxyUrl: proxyMode === "custom" ? proxyUrl : "",
    routingStrategy: input.routingStrategy || "round-robin",
  };
}

export function validProxyURL(value: string) {
  if (!/^(?:https?|socks5h?):\/\/[^/?#\s]+\/?$/i.test(value) || value.includes("\\")) return false;
  try {
    const url = new URL(value);
    return url.hostname !== "" && url.port !== "0" && !url.host.endsWith(":") && !/:\/?$/.test(value);
  } catch {
    return false;
  }
}
