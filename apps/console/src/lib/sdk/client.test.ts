import { describe, expect, it, vi } from "vitest";

import { CSRF_HEADER, HoardApiError, createHoardClient } from "./client";

function fakeFetch(status: number, body: unknown) {
  return vi.fn<typeof fetch>(async () => new Response(body === undefined ? "" : JSON.stringify(body), { status }));
}

function headersOf(f: ReturnType<typeof fakeFetch>, call = 0): Record<string, string> {
  return (f.mock.calls[call]?.[1]?.headers ?? {}) as Record<string, string>;
}

describe("createHoardClient", () => {
  it("sends the CSRF header on cookie mutations only", async () => {
    const f = fakeFetch(200, { orgs: [] });
    const c = createHoardClient({ fetch: f });
    await c.orgs.list();
    await c.auth.signOut();
    expect(headersOf(f, 0)[CSRF_HEADER]).toBeUndefined();
    expect(headersOf(f, 1)[CSRF_HEADER]).toBe("1");
    expect(f.mock.calls[0]?.[0]).toBe("/_hoard/api/v1/orgs");
  });

  it("uses bearer auth instead of CSRF for API keys", async () => {
    const f = fakeFetch(200, {});
    const c = createHoardClient({ fetch: f, apiKey: "hrd_x", baseUrl: "https://h.example/_hoard/api/v1/" });
    await c.org.revokeApiKey("key/1");
    expect(headersOf(f).Authorization).toBe("Bearer hrd_x");
    expect(headersOf(f)[CSRF_HEADER]).toBeUndefined();
    expect(f.mock.calls[0]?.[0]).toBe("https://h.example/_hoard/api/v1/org/api-keys/key%2F1");
  });

  it("turns error envelopes into HoardApiError", async () => {
    const c = createHoardClient({
      fetch: fakeFetch(409, { error: { code: "slug_taken", message: "That slug is taken." } }),
    });
    const err = await c.orgs.create({ name: "x" }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(HoardApiError);
    expect(err).toMatchObject({ status: 409, code: "slug_taken", message: "That slug is taken." });
  });

  it("survives non-JSON errors and network failures", async () => {
    const c = createHoardClient({
      fetch: vi.fn<typeof fetch>(async () => new Response("<html>bad gateway", { status: 502 })),
    });
    await expect(c.me()).rejects.toMatchObject({ code: "http_502" });
    const down = createHoardClient({
      fetch: vi.fn<typeof fetch>(async () => {
        throw new TypeError("fetch failed");
      }),
    });
    await expect(down.me()).rejects.toMatchObject({ code: "network", status: 0 });
  });
});
