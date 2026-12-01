import type { QuotaLimits, QuotaOverrides } from "@hoard/sdk";

/** Overrides over defaults, like the server's quota.Effective: the optimistic limits. */
export function effectiveLimits(o: QuotaOverrides, d: QuotaLimits): QuotaLimits {
  return {
    storageBytes: o.storageBytes ?? d.storageBytes,
    maxApps: o.maxApps ?? d.maxApps,
    fnRequestsPerDay: o.fnRequestsPerDay ?? d.fnRequestsPerDay,
    cpuMsPerRequest: o.cpuMsPerRequest ?? d.cpuMsPerRequest,
  };
}

/** Form state: one text field per limit; empty = use the platform default. */
export type QuotaForm = Record<keyof QuotaOverrides, string>;

export const QUOTA_FIELDS: { key: keyof QuotaOverrides; label: string; unit: string }[] = [
  { key: "storageBytes", label: "Storage", unit: "MiB" },
  { key: "maxApps", label: "Max apps", unit: "apps" },
  { key: "fnRequestsPerDay", label: "Function requests / day", unit: "requests" },
  { key: "cpuMsPerRequest", label: "CPU time / request", unit: "ms" },
];

const MIB = 1024 * 1024;

export function toForm(o: QuotaOverrides): QuotaForm {
  const s = (v: number | null, scale = 1) => (v === null ? "" : String(v / scale));
  return {
    storageBytes: s(o.storageBytes, MIB),
    maxApps: s(o.maxApps),
    fnRequestsPerDay: s(o.fnRequestsPerDay),
    cpuMsPerRequest: s(o.cpuMsPerRequest),
  };
}

/** Parses the form; returns field errors when any value is not a whole number ≥ 0. */
export function fromForm(f: QuotaForm): { overrides: QuotaOverrides } | { errors: Partial<QuotaForm> } {
  const errors: Partial<QuotaForm> = {};
  const parse = (key: keyof QuotaForm, scale = 1): number | null => {
    const raw = f[key].trim();
    if (raw === "") return null;
    const n = Number(raw);
    if (!Number.isFinite(n) || n < 0 || !Number.isInteger(n * scale)) {
      errors[key] = "Enter a whole number of 0 or more, or leave empty for the default.";
      return null;
    }
    return n * scale;
  };
  const overrides: QuotaOverrides = {
    storageBytes: parse("storageBytes", MIB),
    maxApps: parse("maxApps"),
    fnRequestsPerDay: parse("fnRequestsPerDay"),
    cpuMsPerRequest: parse("cpuMsPerRequest"),
  };
  return Object.keys(errors).length > 0 ? { errors } : { overrides };
}
