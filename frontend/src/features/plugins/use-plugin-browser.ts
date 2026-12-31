import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { useSearchParams } from "react-router";
import { usePlugins } from "@/lib/plugins";
import { usePresentation } from "@/presentation";
import { browseEntries, categoryOf, type Category, type Entry } from "./catalog";

type View = Category | "installed";

// Both levels live at /plugins. Use the same content snapshot as the router
// for explicit pushes and pops, leaving category changes to the segmented control.
function useStoreTransition() {
  const cancel = useRef<(() => void) | null>(null);
  useLayoutEffect(() => () => cancel.current?.(), []);

  return (direction: "enter" | "back", update: () => void) => {
    cancel.current?.();
    const root = document.documentElement;
    if (!document.startViewTransition || root.dataset.viewTransition || root.dataset.cardTransition) {
      update();
      return;
    }

    root.dataset.viewTransition = direction;
    const transition = document.startViewTransition(() => flushSync(update));
    const controller = new AbortController();
    const clear = () => {
      if (controller.signal.aborted) return;
      controller.abort();
      cancel.current = null;
      if (root.dataset.viewTransition === direction) delete root.dataset.viewTransition;
    };
    // Drop the snapshot before a new click opens a dialog or starts a card morph.
    cancel.current = () => {
      transition.skipTransition();
      clear();
    };
    for (const event of ["pointerdown", "keydown", "wheel"]) {
      document.addEventListener(event, cancel.current, { capture: true, passive: true, signal: controller.signal });
    }
    void transition.ready.catch(() => {}); // A skipped transition rejects ready.
    void transition.finished.then(clear, clear);
  };
}

function parseView(value: string | null): View | undefined {
  return value === "installed" || value === "provider" || value === "middleware" ? value : undefined;
}

function matchCategory(entries: Entry[], query: string) {
  const name = query.trim().toLowerCase();
  const match = entries.find((e) => e.item.name.toLowerCase().includes(name)) ?? entries.find((e) => e.matches(query));
  return match ? categoryOf(match.item) : "provider";
}

export function usePluginBrowser() {
  const { t } = usePresentation();
  const [params, setParams] = useSearchParams();
  const requested = parseView(params.get("view"));
  const [view, setView] = useState<View>();
  const [queries, setQueries] = useState({ installed: "", provider: "", middleware: "" });
  const [lookup, setLookup] = useState(false);
  const [previouslyInstalled, setPreviouslyInstalled] = useState(new Set<string>());
  const effectiveView = view ?? requested;
  const store = effectiveView === "provider" || effectiveView === "middleware";
  const { entries, local, catalog } = usePlugins(store);
  const items = browseEntries(entries, t);
  const installed = items.filter((e) => e.item.installed);
  const query = lookup ? queries.installed : view ? queries[view] : "";
  const header = useRef<HTMLDivElement>(null);
  const positions = useRef({ installed: 0, provider: 0, middleware: 0 });
  const changeLevel = useStoreTransition();

  // Choose only on entry. Installing the first package or removing the last
  // must not move the user to another page under a dialog.
  useEffect(() => {
    if (!local.isSuccess) return;
    if (requested) {
      if (requested !== "installed") {
        setPreviouslyInstalled(new Set(installed.map(({ item }) => item.package)));
      }
      setLookup(false);
      setView(requested);
      const next = new URLSearchParams(params);
      next.delete("view");
      setParams(next, { replace: true });
      return;
    }
    if (!view) setView(installed.length ? "installed" : "provider");
  }, [view, requested, local.isSuccess, installed.length]);

  useLayoutEffect(() => {
    const viewport = header.current?.closest<HTMLElement>('[data-slot="scroll-area-viewport"]');
    if (!viewport || !view) return;
    viewport.scrollTop = positions.current[view];
    const remember = () => { positions.current[view] = viewport.scrollTop; };
    viewport.addEventListener("scroll", remember);
    return () => viewport.removeEventListener("scroll", remember);
  }, [view]);

  function search(value: string, target = view) {
    if (!target) return;
    setLookup(false);
    positions.current[target] = 0;
    if (target === view) header.current?.closest('[data-slot="scroll-area-viewport"]')?.scrollTo(0, 0);
    setQueries((prev) => ({ ...prev, [target]: value }));
  }

  // An installed-only search may be the first time the catalog is loaded.
  // Re-evaluate the destination once the refresh has populated the cache.
  useEffect(() => {
    if (!lookup || catalog.isFetching || local.isFetching) return;
    const target = matchCategory(items, queries.installed);
    setView(target);
    search(queries.installed, target);
  }, [lookup, catalog.isFetching, local.isFetching, entries, queries.installed]);

  function navigate(target: View, carry = false) {
    const entering = target !== "installed";
    const update = () => {
      setLookup(carry);
      // Freeze exclusions on entry so installing a package doesn't remove its card.
      if (!store && entering) {
        setPreviouslyInstalled(new Set(installed.map(({ item }) => item.package)));
      }
      setView(target);
    };
    if (store === entering) update();
    else changeLevel(entering ? "enter" : "back", update);
  }

  return {
    header, view, query, search, navigate, store, installed,
    failure: local.isError ? local : store && catalog.isError ? catalog : null,
    loading: !view || lookup || (store && catalog.isFetching),
    visible: lookup ? [] : (store ? items : installed).filter(({ item, matches }) =>
      matches(query) && (!store || (categoryOf(item) === view &&
        (!item.installed || query.trim() || !previouslyInstalled.has(item.package)))),
    ),
  };
}
