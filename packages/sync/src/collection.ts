import { DEFAULT_BASE_URL, HoardApiError, type TxResult } from "@hoard/sdk";
import {
  createCollection,
  type Collection,
  type DeleteMutationFnParams,
  type InsertMutationFnParams,
  type UpdateMutationFnParams,
} from "@tanstack/db";

import { TxidTracker } from "./txid";

/** The parts of `EventSource` the feed uses, so tests and Node can swap it. */
export interface EventSourceLike {
  readonly readyState: number;
  onerror: ((ev: Event) => void) | null;
  addEventListener(type: string, listener: (ev: MessageEvent<string>) => void): void;
  close(): void;
}

export type EventSourceFactory = (url: string) => EventSourceLike;

const CLOSED = 2;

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
  /** Server shape name, e.g. `members`. */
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

interface ChangeEvent<T> {
  op: "upsert" | "delete";
  key: string;
  value?: T;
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
 * Live TanStack DB collections over the hoard sync feed
 * (`GET /sync/{shape}` snapshot, then `?live=1` SSE). See docs/core-api.md.
 */
export function createSyncClient(options: SyncClientOptions = {}) {
  const base = (options.baseUrl ?? DEFAULT_BASE_URL).replace(/\/$/, "");
  const doFetch = options.fetch ?? ((...args: Parameters<typeof fetch>) => fetch(...args));
  const openStream: EventSourceFactory =
    options.eventSource ?? ((url) => new EventSource(url, { withCredentials: true }));
  const txTimeoutMs = options.txTimeoutMs ?? 20_000;
  const retryDelayMs = options.retryDelayMs ?? ((n: number) => Math.min(30_000, 500 * 2 ** (n - 1)));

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
      // Rows arrive whole; an update replaces the row.
      sync: {
        rowUpdateMode: "full",
        sync: ({ begin, write, commit, markReady, fail, reportError, reportHealthy }) => {
          let stopped = false;
          let ready = false;
          let attempt = 0;
          let offset = 0;
          let scope = "";
          let known = new Set<string>();
          let pending: ChangeEvent<T>[] = [];
          let source: EventSourceLike | null = null;
          let timer: ReturnType<typeof setTimeout> | undefined;
          const abort = new AbortController();

          const stop = () => {
            stopped = true;
            clearTimeout(timer);
            closeStream();
            abort.abort();
          };
          options.signal?.addEventListener("abort", stop, { once: true });
          if (options.signal?.aborted) stop();

          function closeStream() {
            source?.close();
            source = null;
            pending = [];
          }

          function later(fn: () => void) {
            attempt++;
            clearTimeout(timer);
            timer = setTimeout(fn, retryDelayMs(attempt));
          }

          function problem(err: unknown) {
            if (ready) reportError(err);
          }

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
                const key = getKey(c.value);
                write({ type: known.has(key) ? "update" : "insert", value: c.value });
                known.add(key);
              } else if (c.op === "delete" && known.delete(c.key)) {
                write({ type: "delete", key: c.key });
              }
            }
            commit();
          }

          async function load() {
            if (stopped) return;
            closeStream();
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
              if (isFatal(err)) {
                // Lost access (signed out, demoted, removed): show nothing.
                if (!ready) return fail(err);
                replaceAll([]);
              }
              problem(err);
              later(() => void load());
              return;
            }
            if (stopped) return;
            replaceAll(snap.rows);
            offset = snap.offset;
            scope = snap.scope;
            tracker.advance(offset);
            if (!ready) {
              ready = true;
              markReady();
            } else {
              reportHealthy();
            }
            listen();
          }

          function listen() {
            if (stopped) return;
            const url = `${base}/sync/${encodeURIComponent(shape)}?live=1&offset=${offset}&scope=${encodeURIComponent(scope)}`;
            const es = openStream(url);
            source = es;
            es.addEventListener("change", (ev) => {
              if (source === es) pending.push(JSON.parse(ev.data) as ChangeEvent<T>);
            });
            es.addEventListener("up-to-date", (ev) => {
              if (source !== es) return;
              applyPending();
              offset = (JSON.parse(ev.data) as { offset: number }).offset;
              tracker.advance(offset);
              attempt = 0;
              reportHealthy();
            });
            es.addEventListener("must-refetch", (ev) => {
              if (source !== es) return;
              const reason = (JSON.parse(ev.data) as { reason?: string }).reason ?? "";
              closeStream();
              options.onMustRefetch?.(shape, reason);
              void load();
            });
            es.onerror = () => {
              if (source !== es) return;
              // The server replays from the last up-to-date id: drop the partial batch.
              pending = [];
              if (es.readyState !== CLOSED) return; // the browser reconnects by itself
              closeStream();
              problem(new Error("The live feed disconnected. Reconnecting."));
              // A stream refused outright (e.g. 401) only shows as CLOSED;
              // after a few tries, a snapshot request surfaces the real status.
              later(() => (attempt >= 3 ? void load() : listen()));
            };
          }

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
