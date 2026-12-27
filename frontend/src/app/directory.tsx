import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useRef } from "react";
import { toastManager } from "@/components/ui/toast";
import { api, errorText } from "@/lib/desktop";
import { reconcilePins, subscriptionSummary, togglePin } from "@/lib/navigation";
import { subscriptions, usesKey } from "@/lib/providers";
import { usePresentation } from "@/presentation";

const background = {
  staleTime: 60_000,
  refetchInterval: 60_000,
  refetchIntervalInBackground: true,
  refetchOnWindowFocus: true,
};

export function useDirectoryState(running: boolean) {
  const { t } = usePresentation();
  const client = useQueryClient();
  const prefs = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const accounts = useQuery({
    ...background,
    queryKey: ["accounts"],
    queryFn: ({ signal }) => api.subscriptionAccounts(signal),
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
    return { ...service, summary, query };
  });

  useQueries({
    queries: services.filter(({ id }) => id !== "copilot").map(({ id, summary }) => ({
      ...background,
      queryKey: ["account-usage", id],
      queryFn: () => api.accountUsage(id),
      enabled: prefs.data?.prefs.usageEnabled === true && !!summary?.count,
    })),
  });

  const saved = prefs.data?.prefs.sidebarPins.filter(Boolean) ?? [];
  const counts = new Map(services.map(({ id, query, summary }) => [id, query.isSuccess ? summary?.count : undefined]));
  const pins = reconcilePins(saved, counts, sources.isSuccess ? sources.data.custom : undefined);
  const save = useMutation({
    mutationFn: api.saveSidebarPins,
    onSuccess: (next) => { client.setQueryData(["update-prefs"], next); },
    onError: (error) => toastManager.add({ title: errorText(error), type: "error" }),
  });

  // Prune deleted entries after a successful read, without retrying a failed write on each poll.
  const attempted = useRef("");
  const cleanup = saved.length !== pins.length ? saved.join(",") : "";
  const { mutate, isPending } = save;
  useEffect(() => {
    if (!cleanup) {
      attempted.current = "";
    } else if (!isPending && attempted.current !== cleanup) {
      attempted.current = cleanup;
      mutate(pins);
    }
  }, [cleanup, pins, mutate, isPending]);

  function toggle(id: string) {
    const next = togglePin(pins, id);
    if (!next) {
      toastManager.add({ title: t("最多固定 4 项，请先取消一项。"), type: "error" });
    } else if (!prefs.data) {
      void prefs.refetch();
    } else if (!save.isPending) {
      save.mutate(next);
    }
  }

  return { services, accounts, sources, pins, toggle, saving: save.isPending, running, prefs };
}

export const DirectoryContext = createContext<ReturnType<typeof useDirectoryState> | null>(null);

export function useDirectory() {
  const directory = useContext(DirectoryContext);
  if (!directory) throw new Error("Missing directory provider");
  return directory;
}
