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

export function validListenHost(value: string) {
  const host = value.trim();
  if (!host || host.includes("://") || /[\s/\\?#]/.test(host)) return false;
  // IPv6 (bare or bracketed): must contain at least two colons and only IPv6 chars (+ optional %zone).
  if (host.includes(":")) {
    const bare = host.startsWith("[") && host.endsWith("]") ? host.slice(1, -1) : host;
    if (bare.split(":").length < 3) return false;
    const [addr, zone, ...extra] = bare.split("%");
    if (extra.length > 0 || (zone !== undefined && !zone)) return false;
    try {
      return new URL(`http://[${addr}]/`).hostname.startsWith("[");
    } catch {
      return false;
    }
  }
  // Dotted-numeric: validate strict IPv4 (4 octets, 0–255).
  if (/^\d+(?:\.\d+)*$/.test(host)) {
    const parts = host.split(".");
    return parts.length === 4 && parts.every((part) => {
      if (part.length > 1 && part.startsWith("0")) return false;
      const num = Number(part);
      return Number.isInteger(num) && num >= 0 && num <= 255;
    });
  }
  // Hostname labels (RFC 1123).
  return host.length <= 253 && host.split(".").every((label) =>
    /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/.test(label),
  );
}
