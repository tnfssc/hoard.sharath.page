import { DEFAULT_BASE_URL, HoardApiError, type TxResult } from "@hoard/sdk";
import {
  createCollection,
  type Collection,
  type DeleteMutationFnParams,
  type InsertMutationFnParams,
  type UpdateMutationFnParams,
} from "@tanstack/db";

import { StreamMux, type ChangeEvent, type EventSourceFactory, type Feed } from "./mux";
import { TxidTracker } from "./txid";

export type { EventSourceFactory, EventSourceLike } from "./mux";

export interface SyncClientOptions {
  /** Core API root. Defaults to the same-origin `/_hoard/api/v1`. */
  baseUrl?: string;
  fetch?: typeof fetch;
  /** Defaults to the browser `EventSource` (cookie auth, same origin). */
  eventSource?: EventSourceFactory;
  /**
   * The server restarted a feed. `reason` is `"scope"` when the caller's
   * session, org or role changed (refresh whatever shows who they are) and
   * `"offset"` when the client fell behind the retained log.
   */
  onMustRefetch?: (shape: string, reason: string) => void;
  /** How long a mutation waits for its txid on the feed. Default 20 s. */
  txTimeoutMs?: number;
  /** Delay before reconnect attempt n (1-based). */
  retryDelayMs?: (attempt: number) => number;
  /** Collections starting within this window share one stream reconnect. Default 20 ms. */
  connectDelayMs?: number;
  /** Aborting stops every feed of this client at once (principal change). */
  signal?: AbortSignal;
}

export interface ShapeUtils {
  /** Resolves once the feed has applied change-log position `txid`. */
  awaitTxId: (txid: number, timeoutMs?: number) => Promise<void>;
  [key: string]: unknown;
}

export type ShapeCollection<T extends object> = Collection<T, string, ShapeUtils>;

/** What a mutation handler returns: the txid(s) its API calls produced. */
export type Confirm = TxResult | TxResult[] | undefined | void;

export interface ShapeOptions<T extends object> {
  /** Server shape name, e.g. `members`. One collection per shape per client. */
  shape: string;
  /** Must return the same key the server uses for the shape. */
  getKey: (row: T) => string;
  /**
   * Mutation handlers call the core API and return its `{txid}`. The
   * optimistic change stays until the feed has applied that txid; a thrown
   * error rolls it back.
   */
  onInsert?: (params: InsertMutationFnParams<T, string, ShapeUtils>) => Promise<Confirm>;
  onUpdate?: (params: UpdateMutationFnParams<T, string, ShapeUtils>) => Promise<Confirm>;
  onDelete?: (params: DeleteMutationFnParams<T, string, ShapeUtils>) => Promise<Confirm>;
}

interface Snapshot<T> {
  offset: number;
  scope: string;
  rows: T[];
}

/** Statuses that won't change by retrying with the same principal. */
function isFatal(err: unknown): boolean {
  return err instanceof HoardApiError && [401, 403, 404, 409].includes(err.status);
}

async function readError(res: Response): Promise<HoardApiError> {
  let body: { error?: { code?: unknown; message?: unknown } } | undefined;
  try {
    body = (await res.json()) as typeof body;
  } catch {
    body = undefined;
  }
  const e = body?.error;
  return new HoardApiError(
    res.status,
    typeof e?.code === "string" ? e.code : `http_${res.status}`,
    typeof e?.message === "string" ? e.message : "The live feed failed. Retrying.",
  );
}

let collectionSeq = 0;

/**
 * Live TanStack DB collections over the hoard sync feed: a snapshot per
 * shape (`GET /sync/{shape}`), then one shared SSE stream for all shapes
 * (`GET /sync?live=1&s=...`). See docs/core-api.md.
 */
export function createSyncClient(options: SyncClientOptions = {}) {
  const base = (options.baseUrl ?? DEFAULT_BASE_URL).replace(/\/$/, "");
  const doFetch = options.fetch ?? ((...args: Parameters<typeof fetch>) => fetch(...args));
  const txTimeoutMs = options.txTimeoutMs ?? 20_000;
  const retryDelayMs = options.retryDelayMs ?? ((n: number) => Math.min(30_000, 500 * 2 ** (n - 1)));
  const mux = new StreamMux(
    options.eventSource ?? ((url) => new EventSource(url, { withCredentials: true })),
    base,
    retryDelayMs,
    options.connectDelayMs ?? 20,
  );
  options.signal?.addEventListener("abort", () => mux.stop(), { once: true });

  function collection<T extends object>(opts: ShapeOptions<T>): ShapeCollection<T> {
    const { shape, getKey } = opts;
    const tracker = new TxidTracker();
    const awaitTxId = (txid: number, timeoutMs = txTimeoutMs) => tracker.wait(txid, timeoutMs);
    const confirm = async (result: Confirm) => {
      const list = result === undefined ? [] : "txid" in result ? [result] : result;
      const txid = Math.max(0, ...list.map((r) => r.txid));
      if (txid > 0) await awaitTxId(txid);
    };
    const { onInsert, onUpdate, onDelete } = opts;

    return createCollection<T, string, ShapeUtils>({
      id: `hoard:${shape}:${++collectionSeq}`,
      getKey,
      sync: {
        // Rows arrive whole; an update replaces the row.
        rowUpdateMode: "full",
        sync: ({ begin, write, commit, markReady, fail, reportError, reportHealthy }) => {
          let stopped = false;
          let ready = false;
          let attempt = 0;
          let known = new Set<string>();
          let pending: ChangeEvent[] = [];
          let timer: ReturnType<typeof setTimeout> | undefined;
          const abort = new AbortController();

          // A snapshot transaction replaces every synced row.
          function replaceAll(rows: T[]) {
            begin({ snapshot: true });
            known = new Set();
            for (const row of rows) {
              write({ type: "insert", value: row });
              known.add(getKey(row));
            }
            commit();
          }

          // One sync transaction per up-to-date batch, so a batch never shows half-applied.
          function applyPending() {
            if (pending.length === 0) return;
            const batch = pending;
            pending = [];
            begin();
            for (const c of batch) {
              if (c.op === "upsert" && c.value) {
                const value = c.value as T;
                const key = getKey(value);
                write({ type: known.has(key) ? "update" : "insert", value });
                known.add(key);
              } else if (c.op === "delete" && known.delete(c.key)) {
                write({ type: "delete", key: c.key });
              }
            }
            commit();
          }

          const feed: Feed & { offset: number; scope: string } = {
            shape,
            offset: 0,
            scope: "",
            change: (c) => pending.push(c),
            upToDate: (offset) => {
              applyPending();
              feed.offset = Math.max(feed.offset, offset);
              tracker.advance(feed.offset);
              reportHealthy();
            },
            mustRefetch: (reason) => {
              pending = [];
              options.onMustRefetch?.(shape, reason);
              void load();
            },
            dropPartial: () => {
              pending = [];
            },
            lost: (err) => {
              pending = [];
              reportError(err);
              void load();
            },
          };

          async function load() {
            if (stopped) return;
            let snap: Snapshot<T>;
            try {
              const res = await doFetch(`${base}/sync/${encodeURIComponent(shape)}`, {
                headers: { Accept: "application/json" },
                credentials: "same-origin",
                signal: abort.signal,
              });
              if (!res.ok) throw await readError(res);
              snap = (await res.json()) as Snapshot<T>;
            } catch (err) {
              if (stopped) return;
              if (err instanceof HoardApiError && err.code === "no_active_org") {
                // Org shapes of an org-less user are truthfully empty. Picking
                // an org changes the principal, which brings new collections.
                replaceAll([]);
                if (!ready) {
                  ready = true;
                  markReady();
                }
                return;
              }
              if (isFatal(err)) {
                // Lost access (signed out, demoted, removed): show nothing.
                if (!ready) return fail(err);
                replaceAll([]);
              }
              if (ready) reportError(err);
              attempt++;
              timer = setTimeout(() => void load(), retryDelayMs(attempt));
              return;
            }
            if (stopped) return;
            attempt = 0;
            replaceAll(snap.rows);
            feed.offset = snap.offset;
            feed.scope = snap.scope;
            tracker.advance(snap.offset);
            if (!ready) {
              ready = true;
              markReady();
            } else {
              reportHealthy();
            }
            mux.add(feed);
          }

          const stop = () => {
            stopped = true;
            clearTimeout(timer);
            abort.abort();
            mux.remove(feed);
          };
          options.signal?.addEventListener("abort", stop, { once: true });
          if (options.signal?.aborted) stop();
          void load();
          return stop;
        },
      },
      onInsert: onInsert && (async (p) => confirm(await onInsert(p))),
      onUpdate: onUpdate && (async (p) => confirm(await onUpdate(p))),
      onDelete: onDelete && (async (p) => confirm(await onDelete(p))),
      utils: { awaitTxId },
    });
  }

  return { collection };
}

export type SyncClient = ReturnType<typeof createSyncClient>;
