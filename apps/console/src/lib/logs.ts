import type { LogEntry, LogLevel, LogOutcome } from "@hoard/sdk";

/** Most entries the Logs tab holds in memory; older ones scroll away. */
export const VIEW_CAP = 1000;
/** Backlog the live tail asks for when it (re)connects. */
export const BACKLOG = 200;

/**
 * Merges entries into a newest-first list: drops ids already present, sorts
 * by time (ties by id) and trims to cap. Time, not arrival: a request's record
 * is written when it ends but stamped with its start, and its console lines
 * arrive a moment later, so by time each request reads as its lines above
 * its record.
 */
export function mergeNewestFirst(list: LogEntry[], incoming: LogEntry[], cap = VIEW_CAP): LogEntry[] {
  if (incoming.length === 0) return list;
  const seen = new Set(list.map((e) => e.id));
  const fresh = incoming.filter((e) => !seen.has(e.id));
  if (fresh.length === 0) return list;
  const merged = [...fresh, ...list].sort((a, b) => b.ts - a.ts || b.id - a.id);
  return merged.length > cap ? merged.slice(0, cap) : merged;
}

export const LEVEL_FILTERS: { value: LogLevel; label: string }[] = [
  { value: "debug", label: "All levels" },
  { value: "info", label: "Info and up" },
  { value: "warn", label: "Warnings and errors" },
  { value: "error", label: "Errors only" },
];

const OUTCOME_LABEL: Record<LogOutcome, string> = {
  ok: "OK",
  exception: "Exception",
  limit_exceeded: "Limit exceeded",
  timeout: "Timed out",
  boot_error: "Boot error",
  quota_exceeded: "Quota exceeded",
  canceled: "Canceled",
  error: "Runtime error",
};

export function outcomeLabel(o: LogOutcome | undefined): string {
  return o ? (OUTCOME_LABEL[o] ?? o) : "";
}

/** Clock time with milliseconds, in the viewer's zone: "14:03:07.412". */
export function clockTime(ms: number): string {
  const d = new Date(ms);
  const pad = (n: number, w = 2) => String(n).padStart(w, "0");
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
}

/** One-line summary of a request record: "GET /api/x 500 · 12 ms". */
export function requestSummary(e: LogEntry): string {
  const parts = [e.method, e.path, e.status ? String(e.status) : ""].filter(Boolean).join(" ");
  return e.wallMs !== undefined ? `${parts} · ${e.wallMs} ms` : parts;
}
