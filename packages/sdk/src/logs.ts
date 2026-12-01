/**
 * Function logs (docs/logs.md): console lines from an app's functions plus
 * one record per invocation. Opt-in per app (`App.logsEnabled`).
 */

export type LogLevel = "debug" | "info" | "warn" | "error";
export const LOG_LEVELS: readonly LogLevel[] = ["debug", "info", "warn", "error"];

/**
 * How an invocation ended. `exception` = uncaught throw (also at module top
 * level), `limit_exceeded` = CPU or memory limit, `timeout` = wall-clock
 * limit, `boot_error` = the module didn't load, `quota_exceeded` = the org's
 * daily request quota, `canceled` = the visitor left, `error` = runtime-side.
 */
export type LogOutcome =
  "ok" | "exception" | "limit_exceeded" | "timeout" | "boot_error" | "quota_exceeded" | "canceled" | "error";

export interface LogEntry {
  /** Increases with arrival; use as a cursor (`after`, `before`). */
  id: number;
  /** Unix ms: when the line was printed, or when the request started. */
  ts: number;
  appId: string;
  deploymentId?: string;
  /** Groups a request's lines with its record. Absent outside requests. */
  requestId?: string;
  kind: "log" | "request";
  level: LogLevel;
  /** Console text, or for requests what went wrong. Capped at 4 KB. */
  message?: string;
  // Request records only.
  method?: string;
  /** Without the query string. */
  path?: string;
  status?: number;
  wallMs?: number;
  outcome?: LogOutcome;
}

export interface LogRetention {
  maxEntries: number;
  maxAgeHours: number;
  maxMessageBytes: number;
  maxLinesPerRequest: number;
}

export interface LogsResponse {
  entries: LogEntry[];
  /** More entries match before the first (or, with `after`, past the last). */
  hasMore: boolean;
  logsEnabled: boolean;
  retention: LogRetention;
}

export interface LogQuery {
  /** Unix ms, RFC 3339, or a duration back from now ("10m", "2h", "3d"). */
  since?: string | number;
  after?: number;
  before?: number;
  /** 1..1000 (0..1000 with follow: backlog size). Default 100. */
  limit?: number;
  /** Minimum level. */
  level?: LogLevel;
  kind?: "log" | "request";
  requestId?: string;
}

/** Query string for GET /apps/{id}/logs (leading "?" included, or ""). */
export function logsQueryString(q: LogQuery = {}, follow = false): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(q)) {
    if (v !== undefined && v !== "") p.set(k, String(v));
  }
  if (follow) p.set("follow", "1");
  const s = p.toString();
  return s ? `?${s}` : "";
}
