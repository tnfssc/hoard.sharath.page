import { describe, expect, it, vi } from "vitest";

import { createSyncClient, type EventSourceLike } from "./collection";
import { PrincipalScope } from "./principal";

interface Row {
  id: string;
  name: string;
}

class FakeEventSource implements EventSourceLike {
  readyState = 1;
  onerror: ((ev: Event) => void) | null = null;
  readonly url: string;
  readonly #listeners = new Map<string, ((ev: MessageEvent<string>) => void)[]>();

  constructor(url: string) {
    this.url = url;
  }

  addEventListener(type: string, listener: (ev: MessageEvent<string>) => void) {
    this.#listeners.set(type, [...(this.#listeners.get(type) ?? []), listener]);
  }

  close() {
    this.readyState = 2;
  }

  emit(type: string, data: unknown) {
    for (const l of this.#listeners.get(type) ?? []) l({ data: JSON.stringify(data) } as MessageEvent<string>);
  }

  error(closed: boolean) {
    this.readyState = closed ? 2 : 0;
    this.onerror?.(new Event("error"));
  }
}

function setup(snapshots: { offset: number; scope?: string; rows: Row[] }[] | (() => Response)) {
  const streams: FakeEventSource[] = [];
  const queue = Array.isArray(snapshots) ? [...snapshots] : [];
  const fetch = vi.fn(async (_url: string | URL | Request) => {
    if (typeof snapshots === "function") return snapshots();
    const snap = queue.length > 1 ? queue.shift() : queue[0];
    return new Response(JSON.stringify({ scope: "s1", ...snap }), { status: 200 });
  });
  const onMustRefetch = vi.fn();
  const client = createSyncClient({
    baseUrl: "/api",
    fetch: fetch as unknown as typeof globalThis.fetch,
    eventSource: (url) => {
      const es = new FakeEventSource(url);
      streams.push(es);
      return es;
    },
    onMustRefetch,
    retryDelayMs: () => 1,
    connectDelayMs: 0,
    txTimeoutMs: 1000,
  });
  const last = () => {
    const es = streams.at(-1);
    if (!es) throw new Error("no stream open");
    return es;
  };
  return { client, streams, last, fetch, onMustRefetch };
}

/** The s=shape:offset:scope subscriptions of a stream URL. */
const subs = (es: FakeEventSource) => {
  const url = new URL(es.url, "http://x");
  expect(url.pathname).toBe("/api/sync");
  expect(url.searchParams.get("live")).toBe("1");
  return url.searchParams.getAll("s");
};

const rows = (c: { values(): Iterable<Row> }) =>
  [...c.values()].map((r) => `${r.id}=${r.name}`).sort((a, b) => a.localeCompare(b));

describe("shape collection", () => {
  it("loads the snapshot, then streams from its offset and scope", async () => {
    const t = setup([{ offset: 7, scope: "abc", rows: [{ id: "a", name: "A" }] }]);
    const c = t.client.collection<Row>({ shape: "members", getKey: (r) => r.id });
    await c.preload();
    expect(rows(c)).toEqual(["a=A"]);
    expect(t.fetch.mock.calls[0]?.[0]).toBe("/api/sync/members");
    await vi.waitFor(() => expect(t.streams).toHaveLength(1));
    expect(subs(t.last())).toEqual(["members:7:abc"]);
  });

  it("shares one stream between collections; a late one gets its own start", async () => {
    const t = setup([{ offset: 3, rows: [] }]);
    const a = t.client.collection<Row>({ shape: "members", getKey: (r) => r.id });
    const b = t.client.collection<Row>({ shape: "api_keys", getKey: (r) => r.id });
    await Promise.all([a.preload(), b.preload()]);
    await vi.waitFor(() => expect(subs(t.last())).toEqual(["members:3:s1", "api_keys:3:s1"]));
    const open = t.streams.filter((es) => es.readyState !== 2);
    expect(open).toHaveLength(1);
    open[0]?.emit("change", { shape: "api_keys", op: "upsert", key: "k", value: { id: "k", name: "K" } });
    open[0]?.emit("up-to-date", { offset: 4 });
    expect(rows(b)).toEqual(["k=K"]);
    expect(rows(a)).toEqual([]);

    // A third collection snapshots at 3; the open stream's up-to-date 6
    // must not count for it until the stream is reopened with it.
    const c = t.client.collection<Row>({ shape: "invitations", getKey: (r) => r.id });
    await c.preload();
    const before = t.streams.length;
    open[0]?.emit("up-to-date", { offset: 6 });
    await expect(c.utils.awaitTxId(6, 20)).rejects.toThrow(/Timed out/);
    await vi.waitFor(() => expect(t.streams.length).toBe(before + 1));
    expect(subs(t.last())).toEqual(["members:6:s1", "api_keys:6:s1", "invitations:3:s1"]);
  });

  it("applies changes per up-to-date batch, upserts idempotently, ignores unknown deletes", async () => {
    const t = setup([{ offset: 1, rows: [{ id: "a", name: "A" }] }]);
    const c = t.client.collection<Row>({ shape: "members", getKey: (r) => r.id });
    await c.preload();
    await vi.waitFor(() => expect(t.streams).toHaveLength(1));
    const es = t.last();

    es.emit("change", { shape: "members", op: "upsert", key: "b", value: { id: "b", name: "B" } });
    es.emit("change", { shape: "members", op: "upsert", key: "a", value: { id: "a", name: "A2" } });
    expect(rows(c)).toEqual(["a=A"]); // nothing until the batch is complete
    es.emit("up-to-date", { offset: 3 });
    expect(rows(c)).toEqual(["a=A2", "b=B"]);

    // A replay after reconnect: same upsert again, a delete for a key never seen.
    es.emit("change", { shape: "members", op: "upsert", key: "b", value: { id: "b", name: "B" } });
    es.emit("change", { shape: "members", op: "delete", key: "zzz" });
    es.emit("change", { shape: "members", op: "delete", key: "a" });
    es.emit("up-to-date", { offset: 4 });
    expect(rows(c)).toEqual(["b=B"]);
    await expect(c.utils.awaitTxId(4)).resolves.toBeUndefined();
  });

  it("drops a partial batch on error; the server replays it", async () => {
    const t = setup([{ offset: 1, rows: [] }]);
    const c = t.client.collection<Row>({ shape: "members", getKey: (r) => r.id });
    await c.preload();
    await vi.waitFor(() => expect(t.streams).toHaveLength(1));
    const es = t.last();
    es.emit("change", { shape: "members", op: "upsert", key: "x", value: { id: "x", name: "half" } });
    es.error(false); // browser reconnects the same EventSource
    es.emit("up-to-date", { offset: 1 });
    expect(rows(c)).toEqual([]);
  });

  it("must-refetch replaces every row with a fresh snapshot", async () => {
    const t = setup([
      { offset: 1, rows: [{ id: "a", name: "A" }] },
      { offset: 9, scope: "s2", rows: [{ id: "c", name: "C" }] },
    ]);
    const c = t.client.collection<Row>({ shape: "members", getKey: (r) => r.id });
    await c.preload();
    await vi.waitFor(() => expect(t.streams).toHaveLength(1));
    const first = t.last();
    first.emit("must-refetch", { shape: "members", reason: "scope" });
    expect(t.onMustRefetch).toHaveBeenCalledWith("members", "scope");
    await vi.waitFor(() => expect(t.streams).toHaveLength(2));
    expect(first.readyState).toBe(2);
    expect(rows(c)).toEqual(["c=C"]);
    expect(subs(t.last())).toEqual(["members:9:s2"]);
  });

  it("reconnects a closed stream from the last offset", async () => {
    const t = setup([{ offset: 1, rows: [] }]);
    const c = t.client.collection<Row>({ shape: "members", getKey: (r) => r.id });
    await c.preload();
    await vi.waitFor(() => expect(t.streams).toHaveLength(1));
    t.last().emit("up-to-date", { offset: 5 });
    t.last().error(true);
    await vi.waitFor(() => expect(t.streams).toHaveLength(2));
    expect(subs(t.last())).toEqual(["members:5:s1"]);
  });

  it("keeps an optimistic update until the feed reaches its txid", async () => {
    const t = setup([{ offset: 1, rows: [{ id: "a", name: "A" }] }]);
    let sent: unknown;
    const c = t.client.collection<Row>({
      shape: "members",
      getKey: (r) => r.id,
      onUpdate: async ({ transaction }) => {
        sent = transaction.mutations[0]?.changes;
        return { txid: 12 };
      },
    });
    await c.preload();
    await vi.waitFor(() => expect(t.streams).toHaveLength(1));
    const tx = c.update("a", (d) => {
      d.name = "mine";
    });
    expect(c.get("a")?.name).toBe("mine");
    let settled = false;
    void tx.when("settled").then(() => (settled = true));
    await new Promise((r) => setTimeout(r, 10));
    expect(sent).toEqual({ name: "mine" });
    expect(settled).toBe(false);

    t.last().emit("up-to-date", { offset: 11 }); // someone else's write
    await new Promise((r) => setTimeout(r, 10));
    expect(settled).toBe(false);

    t.last().emit("change", { shape: "members", op: "upsert", key: "a", value: { id: "a", name: "server" } });
    t.last().emit("up-to-date", { offset: 12 });
    await tx.when("settled");
    expect(tx.state).toBe("completed");
    expect(c.get("a")?.name).toBe("server");
  });

  it("rolls back when the API call fails", async () => {
    const t = setup([{ offset: 1, rows: [{ id: "a", name: "A" }] }]);
    const c = t.client.collection<Row>({
      shape: "members",
      getKey: (r) => r.id,
      onDelete: async () => {
        throw new Error("last_admin");
      },
    });
    await c.preload();
    const tx = c.delete("a");
    expect(c.has("a")).toBe(false);
    await tx.when("settled").catch(() => undefined);
    expect(tx.state).toBe("failed");
    expect(c.get("a")?.name).toBe("A");
  });

  it("fails the first load on an auth error instead of retrying forever", async () => {
    const t = setup(
      () => new Response(JSON.stringify({ error: { code: "forbidden", message: "nope" } }), { status: 403 }),
    );
    const c = t.client.collection<Row>({ shape: "admin_users", getKey: (r) => r.id });
    await expect(c.preload()).rejects.toMatchObject({ status: 403, code: "forbidden" });
    expect(c.status).toBe("error");
    expect(t.streams).toHaveLength(0);
  });
});

it("shows an org shape as empty, not failed, while the user has no org", async () => {
  const t = setup(
    () => new Response(JSON.stringify({ error: { code: "no_active_org", message: "Pick an org" } }), { status: 409 }),
  );
  const c = t.client.collection<Row>({ shape: "members", getKey: (r) => r.id });
  await c.preload();
  expect(c.status).toBe("ready");
  expect(c.size).toBe(0);
  expect(t.fetch).toHaveBeenCalledTimes(1);
});

describe("PrincipalScope", () => {
  it("replaces collections and stops their feeds when the principal changes", async () => {
    const t = setup([{ offset: 1, rows: [{ id: "a", name: "A" }] }]);
    let made = 0;
    const scope = new PrincipalScope((signal) => {
      made++;
      const client = createSyncClient({
        baseUrl: "/api",
        fetch: t.fetch as unknown as typeof fetch,
        eventSource: (url) => {
          const es = new FakeEventSource(url);
          t.streams.push(es);
          return es;
        },
        signal,
      });
      return { members: client.collection<Row>({ shape: "members", getKey: (r) => r.id }) };
    });
    const notified = vi.fn();
    scope.subscribe(notified);

    expect(scope.transition("u1", "o1")).toBe(false); // first call only records
    const first = scope.get();
    await first.members.preload();
    await vi.waitFor(() => expect(t.streams).toHaveLength(1));
    expect(scope.get()).toBe(first);
    expect(scope.transition("u1", "o1")).toBe(false);

    expect(scope.transition("u1", "o2")).toBe(true); // org switch
    expect(notified).toHaveBeenCalledTimes(1);
    expect(t.streams[0]?.readyState).toBe(2);
    const second = scope.get();
    expect(second).not.toBe(first);
    expect(second.members.id).not.toBe(first.members.id);
    expect(made).toBe(2);
    await vi.waitFor(() => expect(first.members.status).toBe("cleaned-up"));
  });
});
