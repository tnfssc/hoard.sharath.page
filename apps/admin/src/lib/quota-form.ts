import type { QuotaLimits, QuotaOverrides } from "@hoard/sdk";

/** Overrides over defaults, like the server's quota.Effective: the optimistic limits. */
export function effectiveLimits(o: QuotaOverrides, d: QuotaLimits): QuotaLimits {
  return { storageBytes: o.storageBytes ?? d.storageBytes };
}

export type QuotaForm = { storageBytes: string };

const MIB = 1024 * 1024;

export function toForm(o: QuotaOverrides): QuotaForm {
  return { storageBytes: o.storageBytes === null ? "" : String(o.storageBytes / MIB) };
}

/** Parses the form; returns an error when storageBytes is not a non-negative whole MiB. */
export function fromForm(f: QuotaForm): { overrides: QuotaOverrides } | { errors: Partial<QuotaForm> } {
  const raw = f.storageBytes.trim();
  if (raw === "") return { overrides: { storageBytes: null } };
  const n = Number(raw);
  if (!Number.isFinite(n) || n < 0 || !Number.isInteger(n * MIB)) {
    return { errors: { storageBytes: "Enter a whole number of 0 or more, or leave empty for the default." } };
  }
  return { overrides: { storageBytes: n * MIB } };
}
