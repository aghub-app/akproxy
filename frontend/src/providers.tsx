import { MutationCache, QueryCache, QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { type ReactNode, useEffect, useState } from "react";
import { ToastProvider } from "@/components/ui/toast";
import { TooltipProvider } from "@/components/ui/tooltip";
import { isServer } from "@/lib/runtime";
import { ReadStatus } from "@/components/page";
import { api, type Status } from "@/lib/desktop";
import { notifyAppError } from "@/lib/error-toast";
import { playInteractionSound } from "@/lib/ui-sounds";
import { Events } from "@wailsio/runtime";
import { PresentationProvider, usePresentation } from "@/presentation";

export function Providers({ children }: { children: ReactNode }) {
  const [client] = useState(() => {
    const reported = new WeakSet<object>();
    const queryClient = new QueryClient({
      queryCache: new QueryCache({
        onError: (error, query) => {
          if (!query.meta?.suppressErrorToast && !reported.has(query)) {
            reported.add(query);
            notifyAppError(error, { client: queryClient });
          }
        },
        onSuccess: (_data, query) => reported.delete(query),
      }),
      mutationCache: new MutationCache({
        onError: (error, _variables, _context, mutation) => {
          if (mutation.options.meta?.suppressErrorToast) {
            return;
          }
          notifyAppError(error, { client: queryClient });
        },
      }),
      defaultOptions: {
        queries: { retry: false, refetchOnWindowFocus: false },
      },
    });
    return queryClient;
  });

  useEffect(() => {
    function onClick(event: MouseEvent) {
      if (event.target instanceof Element) {
        playInteractionSound(event.target);
      }
    }
    document.addEventListener("click", onClick);
    return () => document.removeEventListener("click", onClick);
  }, []);

  useEffect(() => {
    const offStatus = Events.On("server:status", (event) => {
      if (isServer || !event.data) {
        for (const key of ["status", "home", "accounts"]) void client.invalidateQueries({ queryKey: [key] });
        return;
      }
      const next = event.data as Status;
      const previous = client.getQueryData<Status>(["status"]);
      client.setQueryData(["status"], next);
      void client.invalidateQueries({ queryKey: ["home"] });
      if (previous?.running !== next.running) {
        void client.invalidateQueries({ queryKey: ["accounts"] });
      }
      if ((next.errorDetail || next.error) && previous?.running && !next.running) {
        notifyAppError(next.errorDetail ?? next.error, { client });
      }
    });
    const offPlugins = Events.On("plugins:status", () => {
      if (!isServer) {
        void client.invalidateQueries({queryKey:["plugins"]});
        void client.invalidateQueries({queryKey:["home"]});
      }
    });
    const offLogin = Events.On("login:done", () => {
      void api.subscriptionAccounts()
        .then((groups) => {
          client.setQueryData(["accounts"], groups);
        })
        .catch(() => client.invalidateQueries({ queryKey: ["accounts"] }))
        .finally(() => {
          void client.invalidateQueries({ queryKey: ["home"] });
          void client.invalidateQueries({ queryKey: ["home", "models"] });
          void client.invalidateQueries({ queryKey: ["account-usage"] });
          void client.invalidateQueries({ queryKey: ["tray-usage"] });
        });
    });
    // A save can race a fast channel check. Read the latest scheduler
    // snapshot so a late preference event cannot restore an obsolete card.
    const refreshUpdates = () => void client.invalidateQueries({ queryKey: ["update-prefs"] });
    const offUpdateChecked = Events.On("updates:checked", refreshUpdates);
    const offUpdatePrefs = Events.On("updates:prefs", refreshUpdates);
    return () => {
      offStatus();
      offPlugins();
      offLogin();
      offUpdateChecked();
      offUpdatePrefs();
    };
  }, [client]);

  return (
    <QueryClientProvider client={client}>
      <RuntimeGate>
        <PresentationProvider>
          <TooltipProvider delay={450} closeDelay={0} timeout={400}>
            <ToastProvider position="bottom-center">
              {children}
            </ToastProvider>
          </TooltipProvider>
        </PresentationProvider>
      </RuntimeGate>
    </QueryClientProvider>
  );
}

function RuntimeGate({ children }: { children: ReactNode }) {
  const { t } = usePresentation();
  const build = useQuery({ queryKey: ["build-info"], queryFn: api.buildInfo, staleTime: Infinity });
  if (!build.data && build.isError) return <ReadStatus retry={() => void build.refetch()}>{t("无法读取运行模式")}</ReadStatus>;
  return build.data ? children : null;
}
