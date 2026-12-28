import type { Account, APISource } from "./desktop.ts";

export function subscriptionSummary(rows: (Account | APISource)[], running: boolean) {
  const warnings = running
    ? rows.filter((row) => "needsReauthorization" in row && row.needsReauthorization).length
    : 0;
  return { count: rows.length, warnings };
}

export function matchesSource(source: APISource, query: string) {
  const term = query.trim().toLowerCase();
  if (!term) return true;
  let host = "";
  try { host = new URL(source.baseUrl).host; } catch { /* Older sources may lack a base URL. */ }
  return [source.label, source.templateId, host, source.keyMask]
    .some((value) => value?.toLowerCase().includes(term));
}
