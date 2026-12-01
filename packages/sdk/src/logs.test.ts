import { describe, expect, it, vi } from "vitest";

import { createHoardClient } from "./client";
import { logsQueryString } from "./logs";

describe("logsQueryString", () => {
  it("skips empty values and adds follow", () => {
    expect(logsQueryString()).toBe("");
    expect(logsQueryString({ level: "error", since: "10m", requestId: "", limit: 0 })).toBe(
      "?level=error&since=10m&limit=0",
    );
    expect(logsQueryString({}, true)).toBe("?follow=1");
  });
});

describe("logs client", () => {
  it("lists, toggles and builds the tail URL", async () => {
    const f = vi.fn<typeof fetch>(async () => new Response(JSON.stringify({ entries: [] }), { status: 200 }));
    const c = createHoardClient({ fetch: f });
    await c.apps.logs("app/1", { kind: "request" });
    await c.apps.setLogsEnabled("app_1", true);
    expect(f.mock.calls[0]?.[0]).toBe("/_hoard/api/v1/apps/app%2F1/logs?kind=request");
    expect(f.mock.calls[1]?.[1]?.method).toBe("PATCH");
    expect(f.mock.calls[1]?.[1]?.body).toBe('{"logsEnabled":true}');
    expect(c.apps.logsStreamUrl("app_1", { limit: 50 })).toBe("/_hoard/api/v1/apps/app_1/logs?limit=50&follow=1");
  });
});
