import type { FileItem, PublicConfig } from "@hoard/sdk";
import { relativeTime } from "@hoard/ui/lib/format";

export type MediaFilter = "all" | "video" | "image" | "other";

export interface TtlOption {
  value: string;
  label: string;
  ms: number; // 0 for never
}

const ALL_TTL_PRESETS: TtlOption[] = [
  { value: "1h", label: "1 hour", ms: 60 * 60 * 1000 },
  { value: "24h", label: "24 hours", ms: 24 * 60 * 60 * 1000 },
  { value: "3d", label: "3 days", ms: 3 * 24 * 60 * 60 * 1000 },
  { value: "7d", label: "7 days", ms: 7 * 24 * 60 * 60 * 1000 },
  { value: "30d", label: "30 days", ms: 30 * 24 * 60 * 60 * 1000 },
  { value: "never", label: "Never expire", ms: 0 },
];

/** Parse compact server TTL specs ("1h", "24h", "3d", "7d", "never") to milliseconds (0 = never, -1 = invalid). */
export function parseTtlMs(spec: string): number {
  const s = spec.trim().toLowerCase();
  if (!s) return -1;
  if (s === "never" || s === "none" || s === "0") return 0;
  const dayMatch = /^(\d+)d$/.exec(s);
  if (dayMatch) return Number(dayMatch[1]) * 24 * 60 * 60 * 1000;
  const hourMatch = /^(\d+)h$/.exec(s);
  if (hourMatch) return Number(hourMatch[1]) * 60 * 60 * 1000;
  const minMatch = /^(\d+)m$/.exec(s);
  if (minMatch) return Number(minMatch[1]) * 60 * 1000;
  return -1;
}

export function formatTtlLabel(spec: string): string {
  const s = spec.trim().toLowerCase();
  if (!s || s === "never" || s === "0") return "Never expire";
  const match = ALL_TTL_PRESETS.find((p) => p.value === s);
  if (match) return match.label;
  return s;
}

/** Allowed TTL choices respecting server maxFileTtl and allowNeverExpire. */
export function allowedTtlOptions(config: PublicConfig | undefined): TtlOption[] {
  const allowNever = config?.allowNeverExpire ?? true;
  const maxMs = config?.maxFileTtl ? parseTtlMs(config.maxFileTtl) : 0;
  return ALL_TTL_PRESETS.filter((opt) => {
    if (opt.value === "never") return allowNever;
    if (maxMs > 0 && opt.ms > maxMs) return false;
    return true;
  });
}

export function mediaKind(contentType: string): "image" | "video" | "audio" | "other" {
  const ct = contentType.toLowerCase();
  if (ct.startsWith("video/")) return "video";
  if (ct.startsWith("image/")) return "image";
  if (ct.startsWith("audio/")) return "audio";
  return "other";
}

export function fileExtension(filename: string): string {
  const idx = filename.lastIndexOf(".");
  if (idx <= 0 || idx === filename.length - 1) return "FILE";
  return filename.slice(idx + 1, idx + 7).toUpperCase();
}

export function expiryLabel(expiresAt: number | null, now = Date.now()): string {
  if (expiresAt === null) return "Never expires";
  if (expiresAt <= now) return "Expired";
  return `Expires ${relativeTime(expiresAt, now)}`;
}

export function matchesFilter(file: FileItem, filter: MediaFilter, query: string): boolean {
  if (filter !== "all") {
    const kind = mediaKind(file.contentType);
    if (filter === "video" && kind !== "video") return false;
    if (filter === "image" && kind !== "image") return false;
    if (filter === "other" && (kind === "video" || kind === "image")) return false;
  }
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return (
    file.filename.toLowerCase().includes(q) ||
    file.id.toLowerCase().includes(q) ||
    file.contentType.toLowerCase().includes(q)
  );
}
