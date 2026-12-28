import { useDirectory } from "@/app/directory";
import { sessionLimitProviders } from "@/features/subscription-config";
import type { Account, APISource } from "@/lib/desktop";
import { usesKey, type Subscription } from "@/lib/providers";

type AccountRow =
  | { kind: "oauth"; service: Subscription; account: Account }
  | { kind: "key"; service: Subscription; source: APISource };

export function useSubscriptionItems() {
  const { services, accounts, sources, running, prefs, usageQueriesByService } = useDirectory();
  const rows: AccountRow[] = [];
  for (const service of services) {
    if (usesKey(service.id)) {
      for (const source of sources.data?.[service.id] ?? []) rows.push({ kind: "key", service, source });
    } else {
      for (const account of accounts.data?.[service.id] ?? []) rows.push({ kind: "oauth", service, account });
    }
  }

  const usageEnabled = prefs.data?.prefs.usageEnabled ?? false;
  return rows.map((item) => {
    const id = item.kind === "oauth" ? item.account.id : item.source.id;
    const supportsUsage = item.kind === "key"
      ? item.service.supportsUsage
      : sessionLimitProviders.has(item.account.provider);
    const needsReauth = item.kind === "oauth" && running && item.account.needsReauthorization;
    const state = usageQueriesByService.get(item.service.id);
    const usage = usageEnabled ? state?.data?.find((entry) => entry.id === id) : undefined;
    return {
      ...item, id, supportsUsage, needsReauth, usage,
      showUsage: usageEnabled && !needsReauth && supportsUsage,
      usageLoading: !!state?.isLoading || (!usage && !!state?.isFetching),
      usageFailed: state?.isError ?? false,
    };
  });
}

export type SubscriptionItem = ReturnType<typeof useSubscriptionItems>[number];
