import type { Account, APISource } from "./desktop.ts";

export function subscriptionSummary(rows: (Account | APISource)[], running: boolean) {
  const warnings = running
    ? rows.filter((row) => "needsReauthorization" in row && row.needsReauthorization).length
    : 0;
  return { count: rows.length, warnings };
}

// Absence only means removal once the corresponding list was read successfully.
export function reconcilePins(
  saved: string[],
  counts: ReadonlyMap<string, number | undefined>,
  sources: APISource[] | undefined,
) {
  return saved.filter((id) => {
    if (!id) return false;
    if (counts.has(id)) return counts.get(id) !== 0;
    return !sources || sources.some((source) => source.id === id);
  });
}

export function togglePin(pins: string[], id: string) {
  if (pins.includes(id)) return pins.filter((pin) => pin !== id);
  return pins.length < 4 ? [...pins, id] : null;
}

export function matchesSource(source: APISource, query: string) {
  const term = query.trim().toLowerCase();
  if (!term) return true;
  let host = "";
  try { host = new URL(source.baseUrl).host; } catch { /* Older sources may lack a base URL. */ }
  return [source.label, source.templateId, host, source.keyMask]
    .some((value) => value?.toLowerCase().includes(term));
}

export function sourceGroup(sources: APISource[], selected?: APISource) {
  if (!selected) return sources;
  return selected.templateId
    ? sources.filter((source) => source.templateId === selected.templateId)
    : [selected];
}
