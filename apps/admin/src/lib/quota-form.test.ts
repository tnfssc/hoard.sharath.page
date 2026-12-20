import { describe, expect, it } from "vitest";

import { effectiveLimits, fromForm, toForm } from "./quota-form";

describe("quota form", () => {
  it("round-trips overrides, null meaning default", () => {
    expect(toForm({ storageBytes: 512 * 1024 * 1024 })).toEqual({ storageBytes: "512" });
    expect(toForm({ storageBytes: null })).toEqual({ storageBytes: "" });
    expect(fromForm({ storageBytes: "512" })).toEqual({ overrides: { storageBytes: 512 * 1024 * 1024 } });
    expect(fromForm({ storageBytes: "" })).toEqual({ overrides: { storageBytes: null } });
  });

  it("rejects negatives and junk", () => {
    expect("errors" in fromForm({ storageBytes: "-1" })).toBe(true);
    expect("errors" in fromForm({ storageBytes: "abc" })).toBe(true);
    expect(fromForm({ storageBytes: "1.5" })).toEqual({ overrides: { storageBytes: 1.5 * 1024 * 1024 } });
  });

  it("resolves limits like the server: override if set (0 included), else default", () => {
    const d = { storageBytes: 1024 };
    expect(effectiveLimits({ storageBytes: null }, d)).toEqual({ storageBytes: 1024 });
    expect(effectiveLimits({ storageBytes: 0 }, d)).toEqual({ storageBytes: 0 });
  });
});
