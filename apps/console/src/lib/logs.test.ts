import type { LogEntry } from "@hoard/sdk";
import { describe, expect, it } from "vitest";

import { clockTime, mergeNewestFirst, outcomeLabel, requestSummary } from "./logs";

const e = (id: number, extra: Partial<LogEntry> = {}): LogEntry => ({
  id,
  ts: id,
  appId: "app_1",
  kind: "log",
  level: "info",
  ...extra,
});

describe("mergeNewestFirst", () => {
  it("dedupes by id, sorts newest first and caps", () => {
    const list = [e(3), e(2)];
    expect(mergeNewestFirst(list, [e(2), e(5), e(4)]).map((x) => x.id)).toEqual([5, 4, 3, 2]);
    expect(mergeNewestFirst(list, [e(1)], 2).map((x) => x.id)).toEqual([3, 2]);
    expect(mergeNewestFirst(list, [e(9)], 2).map((x) => x.id)).toEqual([9, 3]);
  });

  it("returns the same list when nothing is new", () => {
    const list = [e(1)];
    expect(mergeNewestFirst(list, [])).toBe(list);
    expect(mergeNewestFirst(list, [e(1)])).toBe(list);
  });
});

describe("formatting", () => {
  it("summarizes requests", () => {
    expect(requestSummary(e(1, { kind: "request", method: "GET", path: "/api/x", status: 500, wallMs: 12 }))).toBe(
      "GET /api/x 500 · 12 ms",
    );
    expect(requestSummary(e(1, { kind: "request", method: "POST", path: "/api/y", status: 429 }))).toBe(
      "POST /api/y 429",
    );
  });

  it("labels outcomes and times", () => {
    expect(outcomeLabel("limit_exceeded")).toBe("Limit exceeded");
    expect(outcomeLabel(undefined)).toBe("");
    expect(clockTime(new Date(2026, 0, 2, 3, 4, 5, 6).getTime())).toBe("03:04:05.006");
  });
});
