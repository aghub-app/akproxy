import { useQueries, useQuery } from "@tanstack/react-query";
import { createContext, useContext } from "react";
import { api } from "@/lib/desktop";
import { subscriptionSummary } from "@/lib/navigation";
import { subscriptions, usesKey } from "@/lib/providers";

const background = {
  staleTime: 60_000,
  refetchInterval: 60_000,
  refetchIntervalInBackground: true,
  refetchOnWindowFocus: true,
};

export function useDirectoryState(running: boolean) {
  const prefs = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const accounts = useQuery({
    ...background,
    queryKey: ["accounts"],
    queryFn: () => api.subscriptionAccounts(),
    refetchInterval: running ? 5000 : 60_000,
  });
  const sources = useQuery({
    ...background,
    queryKey: ["api-sources"],
    queryFn: api.apiSources,
  });
  const services = subscriptions.map((service) => {
    const id = service.id;
    const query = usesKey(id) ? sources : accounts;
    const rows = usesKey(id) ? sources.data?.[id] : accounts.data?.[id];
    const summary = rows ? subscriptionSummary(rows, running) : undefined;
    return { ...service, rows, summary, query };
  });

  const usageQueries = useQueries({
    queries: services.map(({ id, summary, supportsUsage }) => ({
      ...background,
      queryKey: ["account-usage", id],
      queryFn: () => api.accountUsage(id),
      enabled: supportsUsage && prefs.data?.prefs.usageEnabled === true && !!summary?.count,
    })),
  });
  const usageQueriesByService = new Map(
    services.map(({ id }, index) => [
      id,
      {
        data: usageQueries[index]?.data,
        isLoading: usageQueries[index]?.isLoading ?? false,
        isFetching: usageQueries[index]?.isFetching ?? false,
        isError: usageQueries[index]?.isError ?? false,
      },
    ]),
  );

  return { services, accounts, sources, usageQueriesByService, running, prefs };
}

export const DirectoryContext = createContext<ReturnType<typeof useDirectoryState> | null>(null);

export function useDirectory() {
  const directory = useContext(DirectoryContext);
  if (!directory) throw new Error("Missing directory provider");
  return directory;
}
