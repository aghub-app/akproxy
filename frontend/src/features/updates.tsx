import { useMutation, useQuery } from "@tanstack/react-query";
import { Events } from "@wailsio/runtime";
import { createContext, type ReactNode, useContext, useEffect, useState } from "react";
import { toastManager } from "@/components/ui/toast";
import { api } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { currentLocale, translate } from "@/lib/i18n";
import { type UpdateAction, updatePrompt } from "@/lib/update-prompt";
import { UpdateCard } from "./update-card";

type UpdateActions = {
  run: (action: UpdateAction) => void;
  pending: UpdateAction | null;
};

const UpdateContext = createContext<UpdateActions | null>(null);

export function useUpdateActions() {
  const actions = useContext(UpdateContext);
  if (!actions) throw new Error("Update actions require the main window");
  return actions;
}

const operations = { check: api.checkUpdates, download: api.downloadPendingUpdate, restart: api.applyUpdate };

// The scheduler owns the release, including failures and silent downloads.
// Only dismissal and transient button feedback belong to the main WebView.
export function UpdateCenter({ children }: { children: ReactNode }) {
  const { data, refetch } = useQuery({ queryKey: ["update-prefs"], queryFn: api.updatePrefStatus });
  const build = useQuery({ queryKey: ["build-info"], queryFn: api.buildInfo, staleTime: Infinity });
  const [dismissed, setDismissed] = useState(false);
  const action = useMutation({
    mutationFn: (name: UpdateAction) => operations[name](),
    meta: { suppressErrorToast: true },
    onMutate: (name) => { if (name !== "restart") setDismissed(false); },
    onError: async (error) => {
      // Errors before a flow starts (e.g. dev builds) have no retry state.
      const result = await refetch();
      if (result.data?.state.endsWith("-failed")) setDismissed(false);
      else notifyAppError(error);
    },
  });
  const pending = action.isPending ? action.variables : null;
  const prompt = data && updatePrompt(data.state);
  const version = data?.readyVersion || data?.latestVersion || "";
  const showChangelog = data?.state === "available" || data?.state === "ready";

  useEffect(() => setDismissed(false), [data?.state, data?.prefs.updateChannel, version]);
  useEffect(() => Events.On("updates:up-to-date", () => {
    toastManager.add({ title: translate("已是最新版本", currentLocale()), type: "success" });
  }), []);

  return (
    <UpdateContext.Provider value={{ run: action.mutate, pending }}>
      {children}
      {data && prompt && !dismissed ? (
        <UpdateCard
          key={version}
          prompt={prompt}
          version={version}
          currentVersion={build.data?.version ?? ""}
          showChangelog={showChangelog}
          error={data.state.endsWith("-failed") ? (data.lastError ?? null) : null}
          pending={pending}
          run={action.mutate}
          dismiss={() => setDismissed(true)}
        />
      ) : null}
    </UpdateContext.Provider>
  );
}
