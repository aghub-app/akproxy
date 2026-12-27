export type PageTransitionKind = "fade" | "enter" | "back";

function splitTarget(target: string): { pathname: string; search: string } {
  const queryIndex = target.indexOf("?");
  if (queryIndex === -1) {
    return { pathname: target, search: "" };
  }
  return {
    pathname: target.slice(0, queryIndex),
    search: target.slice(queryIndex),
  };
}

export function pageTransitionKey(pathname: string, search: string): string {
  return pathname === "/custom" ? pathname + search : pathname;
}

export function shouldStartPageTransition(
  current: { pathname: string; search: string },
  target: string,
): boolean {
  const next = splitTarget(target);
  return pageTransitionKey(current.pathname, current.search) !== pageTransitionKey(next.pathname, next.search);
}

export function classifyPageTransition(
  fromPathname: string,
  involvesOverview: boolean,
  involvesSubscription: boolean,
  subscriptionIds: ReadonlySet<string>,
): PageTransitionKind {
  if (fromPathname === "/subscriptions" && involvesSubscription) {
    return "enter";
  }
  const fromSegment = fromPathname.startsWith("/") ? fromPathname.slice(1) : fromPathname;
  if (subscriptionIds.has(fromSegment) && involvesOverview) {
    return "back";
  }
  return "fade";
}
