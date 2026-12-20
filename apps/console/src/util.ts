import { flushSync } from "react-dom";

export function cn(...parts: (string | false | null | undefined)[]): string {
  return parts.filter(Boolean).join(" ");
}

export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let u = 0;
  let v = n;
  while (v >= 1024 && u < units.length - 1) {
    v /= 1024;
    u++;
  }
  return `${v >= 10 || u === 0 ? Math.round(v) : v.toFixed(1)} ${units[u]}`;
}

export function percentUsed(used: number, limit: number): number {
  if (!Number.isFinite(limit) || limit <= 0) return 0;
  return Math.min(100, Math.max(0, Math.round((Math.max(0, used) / limit) * 100)));
}

export function relativeTime(ms: number | null | undefined, now = Date.now()): string {
  if (ms === null || ms === undefined) return "Never";
  const sec = Math.round((now - ms) / 1000);
  if (sec < 45) return "just now";
  const min = Math.round(sec / 60);
  if (min < 45) return `${min}m ago`;
  const hr = Math.round(min / 60);
  if (hr < 36) return `${hr}h ago`;
  const days = Math.round(hr / 24);
  if (days < 30) return `${days}d ago`;
  return new Date(ms).toLocaleDateString();
}

export interface TtlOption {
  value: string;
  label: string;
  ms: number | null;
}

const TTL_PRESETS: readonly TtlOption[] = [
  { value: "1h", label: "1 hour", ms: 3_600_000 },
  { value: "24h", label: "24 hours", ms: 86_400_000 },
  { value: "3d", label: "3 days", ms: 3 * 86_400_000 },
  { value: "7d", label: "7 days", ms: 7 * 86_400_000 },
  { value: "30d", label: "30 days", ms: 30 * 86_400_000 },
  { value: "never", label: "Never expire", ms: null },
];

export function parseTtlMs(spec: string | undefined): number | null {
  if (!spec) return null;
  const s = spec.trim().toLowerCase();
  if (!s || s === "never") return null;
  const m = /^(\d+)([smhd])$/.exec(s);
  if (!m) return null;
  const n = Number(m[1]);
  const unit: Record<string, number> = { s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000 };
  const mult = unit[m[2] ?? ""];
  return mult ? n * mult : null;
}

export function allowedTtlOptions(config?: { maxFileTtl?: string; allowNeverExpire?: boolean }): TtlOption[] {
  const maxMs = parseTtlMs(config?.maxFileTtl);
  const allowNever = config?.allowNeverExpire ?? true;
  return TTL_PRESETS.filter((opt) => {
    if (opt.value === "never") return allowNever;
    if (maxMs !== null && opt.ms !== null && opt.ms > maxMs) return false;
    return true;
  });
}

export function formatTtlLabel(spec: string | undefined): string {
  const s = (spec ?? "").trim().toLowerCase();
  return TTL_PRESETS.find((p) => p.value === s)?.label ?? (s || "3 days");
}

export type MediaKind = "image" | "video" | "audio" | "other";
export type MediaFilter = "all" | "video" | "image" | "other";

export function mediaKind(contentType: string): MediaKind {
  const ct = contentType.toLowerCase();
  if (ct.startsWith("image/") && !ct.includes("svg")) return "image";
  if (ct.startsWith("video/")) return "video";
  if (ct.startsWith("audio/")) return "audio";
  return "other";
}

export function fileExtension(filename: string): string {
  const dot = filename.lastIndexOf(".");
  if (dot <= 0 || dot === filename.length - 1) return "FILE";
  return filename.slice(dot + 1, dot + 7).toUpperCase();
}

export function expiryLabel(expiresAt: number | null, now = Date.now()): string {
  if (expiresAt === null) return "Never expires";
  const diff = expiresAt - now;
  if (diff <= 0) return "Expired";
  const min = Math.ceil(diff / 60_000);
  if (min < 60) return `Expires in ${min}m`;
  const hr = Math.round(diff / 3_600_000);
  if (hr < 48) return `Expires in ${hr}h`;
  return `Expires in ${Math.round(diff / 86_400_000)}d`;
}

export function matchesFilter(
  file: { filename: string; contentType: string },
  filter: MediaFilter,
  query: string,
): boolean {
  const kind = mediaKind(file.contentType);
  if (filter === "video" && kind !== "video") return false;
  if (filter === "image" && kind !== "image") return false;
  if (filter === "other" && (kind === "video" || kind === "image")) return false;
  const q = query.trim().toLowerCase();
  return !q || file.filename.toLowerCase().includes(q) || file.contentType.toLowerCase().includes(q);
}

type ViewTransitionLike = {
  finished: Promise<void>;
  ready: Promise<void>;
  updateCallbackDone: Promise<void>;
  skipTransition?: () => void;
};
type DocumentWithVT = { startViewTransition?: (update: () => void) => ViewTransitionLike };

const VT_WATCHDOG_MS = 450;
let activeVT = 0;

/**
 * Run a React state update inside a native View Transition when supported.
 * Guards against background tabs, reduced motion, rapid overlaps, and stalled frames.
 */
export function withViewTransition(update: () => void, dir: "forward" | "back" | "none" = "none"): void {
  if (typeof document === "undefined") {
    update();
    return;
  }
  const doc = document as unknown as DocumentWithVT;
  const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
  if (!doc.startViewTransition || reduced || document.visibilityState !== "visible") {
    update();
    return;
  }

  let done = false;
  const run = () => {
    if (done) return;
    done = true;
    flushSync(update);
  };

  const root = document.documentElement;
  if (dir !== "none") root.dataset.vtDir = dir;
  activeVT += 1;
  const settle = () => {
    activeVT -= 1;
    if (activeVT === 0) delete root.dataset.vtDir;
  };

  let vt: ViewTransitionLike;
  try {
    vt = doc.startViewTransition(run);
  } catch {
    settle();
    run();
    return;
  }
  vt.ready.catch(() => {});
  vt.updateCallbackDone.catch(() => {});
  vt.finished.catch(() => {}).finally(settle);

  window.setTimeout(() => {
    if (done) return;
    vt.skipTransition?.();
    run();
  }, VT_WATCHDOG_MS);
}
