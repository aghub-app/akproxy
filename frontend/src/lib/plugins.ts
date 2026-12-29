import * as app from "../../bindings/akproxy/app";
import type { Listing, ServiceInfo } from "../../bindings/akproxy/internal/plugins/models";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { isServer } from "./runtime";
export type {
  Listing,
  ServiceInfo,
  Approval,
  Authorization,
} from "../../bindings/akproxy/internal/plugins/models";
export { app as pluginAPI };

export const directoryKey = ["plugins"] as const;
export const pluginUsageKey = ["plugin-usage"] as const;

export function usePlugins(discover = false) {
  const client = useQueryClient();
  const local = useQuery({
    queryKey: directoryKey,
    queryFn: async () => (await app.PluginDirectory(false)) ?? [],
    enabled: !isServer,
    staleTime: 15_000,
  });
  const catalog = useQuery({
    queryKey: ["community-catalog"],
    queryFn: async () => {
      await app.PluginDirectory(true);
      await client.invalidateQueries({ queryKey: directoryKey });
      return true;
    },
    staleTime: 30 * 60_000,
    retry: false,
    meta: { suppressErrorToast: true },
    enabled: !isServer && discover,
  });
  return { local, catalog, entries: local.data ?? [] };
}

export type Choice = { item: Listing; service?: ServiceInfo };
export function providerChoices(entries: Listing[]): Choice[] {
  return entries.flatMap<Choice>((item) => {
    const known = (item.services ?? []).filter((s) => s.active || s.account);
    if (known.length) return known.map((service) => ({ item, service }));
    return item.kind === "provider" ? [{ item }] : [];
  });
}
export function choiceName({ item, service }: Choice) {
  return service && (item.services?.length ?? 0) > 1 ? service.name || service.id : item.name;
}
export function contains(entry: Listing, query: string) {
  return [
    entry.name,
    entry.package,
    entry.description,
    entry.descriptionEN,
    ...(entry.services ?? []).flatMap((s) => [s.id, s.name]),
  ]
    .join(" ")
    .toLowerCase()
    .includes(query.trim().toLowerCase());
}

export function useReloadPlugins() {
  const client = useQueryClient();
  return async () => {
    await Promise.all(
      [directoryKey, ["home"], ["status"]].map((queryKey) => client.invalidateQueries({ queryKey })),
    );
    return client.getQueryData<Listing[]>(directoryKey) ?? [];
  };
}
