import { labelProblem, type AccessPolicy, type UsageDailyRow } from "@hoard/sdk";

/** First deploy from a terminal (the `hoard` CLI; see the hoard-app skill). */
export const CLI_DEPLOY = "hoard deploy ./my-app --app my-app --create";

const REPO_URL = "https://github.com/tnfssc/hoard.sharath.page/blob/develop";

/** The agent skill that teaches coding agents to build and deploy hoard apps. */
export const SKILL_URL = `${REPO_URL}/skills/hoard-app/SKILL.md`;
/** Reference docs, linked from the screens they explain. */
export const ACCESS_DOCS_URL = `${REPO_URL}/docs/access.md`;
export const CONNECTORS_DOCS_URL = `${REPO_URL}/docs/connectors.md`;

/** `todo.acme.hoard.localhost:3000` from an app URL; "" when hosting is off. */
export function hostOf(url: string): string {
  if (!url) return "";
  try {
    return new URL(url).host;
  } catch {
    return "";
  }
}

/**
 * The host an app would get, from `/config`'s `appUrlTemplate`
 * (`http://{label}.{org}.hoard.localhost:3000/` → `todo.acme.hoard.localhost:3000`); "" when hosting is off.
 */
export function appHost(template: string, label: string, org: string): string {
  return template
    .replace(/^[a-z]+:\/\//, "")
    .replace(/\/$/, "")
    .replace("{label}", label)
    .replace("{org}", org);
}

/** Client mirror of the server's app label rules; empty means a random label. */
export function newLabelProblem(label: string): string | null {
  return label === "" ? null : labelProblem(label);
}

export const POLICY_LABEL: Record<AccessPolicy["mode"], string> = {
  public: "Public",
  org: "Org members",
  allowlist: "Allowlist",
};

export function policySummary(p: AccessPolicy): string {
  if (p.mode !== "allowlist") return POLICY_LABEL[p.mode];
  const n = p.emails?.length ?? 0;
  const parts = [n === 1 ? "1 entry" : `${n} entries`];
  if (p.orgMembers) parts.push("org members");
  return `Allowlist: ${parts.join(" + ")}`;
}

/**
 * Splits free text (commas, spaces, new lines) into allowlist entries,
 * lowercased and de-duplicated, like the server normalizes them.
 */
export function parseAllowlist(text: string): string[] {
  const out = new Set<string>();
  for (const raw of text.split(/[\s,;]+/)) {
    const e = raw.trim().toLowerCase();
    if (e) out.add(e);
  }
  return [...out];
}

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
const DOMAIN_LABEL_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

/** First invalid allowlist entry with the reason, or null. The server re-checks. */
export function allowlistProblem(entries: string[]): string | null {
  if (entries.length > 500) return "An allowlist holds at most 500 entries.";
  for (const e of entries) {
    if (e.startsWith("@")) {
      const labels = e.slice(1).split(".");
      if (labels.length < 2 || !labels.every((l) => DOMAIN_LABEL_RE.test(l))) {
        return `"${e}" is not a valid @domain entry.`;
      }
    } else if (!EMAIL_RE.test(e)) {
      return `"${e}" is not a valid email address or @domain.`;
    }
  }
  return null;
}

/** UTC day key (`YYYY-MM-DD`) like usage_daily rows. */
export function utcDay(ms: number): string {
  return new Date(ms).toISOString().slice(0, 10);
}

/** The last n UTC days, oldest first, ending today. */
export function lastDays(n: number, now = Date.now()): string[] {
  const days: string[] = [];
  for (let i = n - 1; i >= 0; i--) days.push(utcDay(now - i * 86_400_000));
  return days;
}

export interface DayTotals {
  day: string;
  /** Function + static requests. */
  requests: number;
  functionRequests: number;
  staticRequests: number;
  cpuMs: number;
  egressBytes: number;
}

/** Sums usage rows per day over `days` (missing days are zero). */
export function totalsByDay(rows: UsageDailyRow[], days: string[]): DayTotals[] {
  const byDay = new Map<string, DayTotals>(
    days.map((day) => [day, { day, requests: 0, functionRequests: 0, staticRequests: 0, cpuMs: 0, egressBytes: 0 }]),
  );
  for (const r of rows) {
    const t = byDay.get(r.day);
    if (!t) continue;
    t.requests += r.requests + r.staticRequests;
    t.functionRequests += r.requests;
    t.staticRequests += r.staticRequests;
    t.cpuMs += r.cpuMs;
    t.egressBytes += r.egressBytes;
  }
  return [...byDay.values()];
}
