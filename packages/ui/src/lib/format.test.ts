import { describe, expect, it } from "vitest";

import { formatBytes, percentUsed, relativeTime } from "./format";
import { hasErrorCode, humanError } from "./human-error";

describe("formatBytes", () => {
  it.each([
    [0, "0 B"],
    [512, "512 B"],
    [1536, "1.5 KB"],
    [1024 * 1024 * 12, "12 MB"],
    [2 ** 30, "1 GB"],
    [-1, "—"],
  ])("%d → %s", (n, s) => {
    expect(formatBytes(n)).toBe(s);
  });
});

describe("percentUsed", () => {
  it("clamps and handles zero limits", () => {
    expect(percentUsed(5, 10)).toBe(50);
    expect(percentUsed(20, 10)).toBe(100);
    expect(percentUsed(0, 0)).toBe(0);
    expect(percentUsed(1, 0)).toBe(100);
  });
});

describe("relativeTime", () => {
  it("formats past and future", () => {
    const now = 1_000_000_000_000;
    expect(relativeTime(now - 5 * 60_000, now)).toBe("5 minutes ago");
    expect(relativeTime(now + 3 * 86_400_000, now)).toBe("in 3 days");
  });
});

class HoardApiError extends Error {
  override name = "HoardApiError";
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

describe("humanError", () => {
  it("passes server-written messages through", () => {
    expect(humanError(new HoardApiError(409, "slug_taken", "That slug is taken."))).toBe("That slug is taken.");
  });
  it("hides internals and non-API errors", () => {
    expect(humanError(new HoardApiError(500, "internal", "db exploded"))).toBe("Something went wrong. Try again.");
    expect(humanError(new TypeError("x is undefined"), "Nope.")).toBe("Nope.");
    expect(humanError("string")).toBe("Something went wrong. Try again.");
  });
  it("matches codes", () => {
    expect(hasErrorCode(new HoardApiError(409, "no_active_org", ""), "no_active_org")).toBe(true);
    expect(hasErrorCode(new Error("no_active_org"), "no_active_org")).toBe(false);
  });
});
