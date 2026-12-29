export type PageTransitionKind = "fade" | "enter" | "back";

function splitTarget(target: string): { pathname: string; search: string } {
  const hashIndex = target.indexOf("#");
  const withoutHash = hashIndex === -1 ? target : target.slice(0, hashIndex);
  const queryIndex = withoutHash.indexOf("?");
  if (queryIndex === -1) {
    return { pathname: withoutHash, search: "" };
  }
  return {
    pathname: withoutHash.slice(0, queryIndex),
    search: withoutHash.slice(queryIndex),
  };
}

function opensDialogOnArrival(pathname: string, search: string): boolean {
  if (pathname === "/subscriptions/add") {
    return true;
  }
  if (pathname === "/subscriptions" && search) {
    return new URLSearchParams(search).get("add") === "1";
  }
  return false;
}

export function pageTransitionKey(pathname: string, search: string): string {
  return pathname === "/custom" ? pathname + search : pathname;
}

export function shouldStartPageTransition(
  current: { pathname: string; search: string },
  target: string,
): boolean {
  const next = splitTarget(target);
  if (opensDialogOnArrival(next.pathname, next.search)) {
    return false;
  }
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
