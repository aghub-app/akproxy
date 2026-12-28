import { useLayoutEffect, useRef } from "react";
import { useLocation, useViewTransitionState } from "react-router";
import { subscriptions, type SubscriptionID } from "@/lib/providers";
import { classifyPageTransition, type PageTransitionKind } from "@/lib/view-transition";

const subscriptionIds: ReadonlySet<string> = new Set([...subscriptions.map(({ id }) => id), "subscriptions/add"]);

export function usePageViewTransition(): void {
  const { pathname } = useLocation();
  const isTransitioning = useViewTransitionState("/*");
  const involvesOverview = useViewTransitionState("/subscriptions");
  const involvesAdd = useViewTransitionState("/subscriptions/add");
  // Static 10-item tuple keeps hook call count and order constant across renders.
  const subscriptionMatches = subscriptions.map(({ id }) => useViewTransitionState(`/${id}`));
  const involvesSubscription = involvesAdd || subscriptionMatches.some(Boolean);

  const startPathnameRef = useRef<string | null>(null);
  const kindRef = useRef<PageTransitionKind | null>(null);

  if (!isTransitioning) {
    startPathnameRef.current = null;
    kindRef.current = null;
  } else {
    if (startPathnameRef.current === null) {
      startPathnameRef.current = pathname;
    }
    if (pathname === startPathnameRef.current) {
      kindRef.current = classifyPageTransition(
        startPathnameRef.current,
        involvesOverview,
        involvesSubscription,
        subscriptionIds,
      );
    }
  }

  const activeKind = isTransitioning ? (kindRef.current ?? "fade") : null;

  useLayoutEffect(() => {
    const root = document.documentElement;
    if (activeKind) {
      root.dataset.viewTransition = activeKind;
    } else {
      delete root.dataset.viewTransition;
    }
  }, [activeKind]);

  useLayoutEffect(() => () => {
    delete document.documentElement.dataset.viewTransition;
  }, []);
}

export function useSubscriptionIconTransition(id: SubscriptionID): boolean {
  const involvesOverview = useViewTransitionState("/subscriptions");
  const involvesDetail = useViewTransitionState(`/${id}`);
  return involvesOverview && involvesDetail;
}
