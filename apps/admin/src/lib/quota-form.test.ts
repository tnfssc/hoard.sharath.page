import { describe, expect, it } from "vitest";

import { effectiveLimits, fromForm, toForm } from "./quota-form";

describe("quota form", () => {
  it("round-trips overrides, null meaning default", () => {
    const o = { storageBytes: 512 * 1024 * 1024, maxApps: 3, fnRequestsPerDay: null, cpuMsPerRequest: 0 };
    const form = toForm(o);
    expect(form).toEqual({ storageBytes: "512", maxApps: "3", fnRequestsPerDay: "", cpuMsPerRequest: "0" });
    expect(fromForm(form)).toEqual({ overrides: o });
  });

  it("rejects negatives, fractions and junk per field", () => {
    const res = fromForm({ storageBytes: "1.5", maxApps: "-1", fnRequestsPerDay: "abc", cpuMsPerRequest: " 10 " });
    expect("errors" in res && Object.keys(res.errors).sort()).toEqual(["fnRequestsPerDay", "maxApps"]);
  });

  it("resolves limits like the server: override if set (0 included), else default", () => {
    const d = { storageBytes: 1, maxApps: 10, fnRequestsPerDay: 100, cpuMsPerRequest: 10 };
    expect(effectiveLimits({ storageBytes: null, maxApps: 0, fnRequestsPerDay: 5, cpuMsPerRequest: null }, d)).toEqual({
      storageBytes: 1,
      maxApps: 0,
      fnRequestsPerDay: 5,
      cpuMsPerRequest: 10,
    });
  });
});
