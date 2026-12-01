const UNITS = ["B", "KB", "MB", "GB", "TB", "PB"] as const;

/** Binary byte sizes with one decimal under 10: 0 B, 512 B, 1.5 KB, 12 MB, 1 GB. */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return "—";
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit++;
  }
  const digits = unit === 0 || value >= 10 ? 0 : 1;
  return `${value.toFixed(digits).replace(/\.0$/, "")} ${UNITS[unit]}`;
}

export function formatNumber(n: number): string {
  return new Intl.NumberFormat("en-US").format(n);
}

/** Share of a limit used, clamped to 0–100; 100 when the limit is zero. */
export function percentUsed(used: number, limit: number): number {
  if (limit <= 0) return used > 0 ? 100 : 0;
  return Math.min(100, Math.max(0, Math.round((used / limit) * 100)));
}

const rtf = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
const STEPS: [Intl.RelativeTimeFormatUnit, number][] = [
  ["second", 60],
  ["minute", 60],
  ["hour", 24],
  ["day", 30],
  ["month", 12],
  ["year", Infinity],
];

/** "5 minutes ago", "in 3 days". */
export function relativeTime(ms: number, now = Date.now()): string {
  let delta = Math.round((ms - now) / 1000);
  for (const [unit, size] of STEPS) {
    if (Math.abs(delta) < size) return rtf.format(delta, unit);
    delta = Math.round(delta / size);
  }
  return rtf.format(delta, "year");
}
