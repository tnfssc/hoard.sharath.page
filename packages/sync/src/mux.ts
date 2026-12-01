/** The parts of `EventSource` the feed uses, so tests and Node can swap it. */
export interface EventSourceLike {
  readonly readyState: number;
  onerror: ((ev: Event) => void) | null;
  addEventListener(type: string, listener: (ev: MessageEvent<string>) => void): void;
  close(): void;
}

export type EventSourceFactory = (url: string) => EventSourceLike;

const CLOSED = 2;

export interface ChangeEvent {
  shape: string;
  op: "upsert" | "delete";
  key: string;
  value?: unknown;
}

/** One shape followed over the shared stream (one per collection). */
export interface Feed {
  readonly shape: string;
  /** Position the shape has applied up to; sent when (re)connecting. */
  readonly offset: number;
  /** Scope token of the snapshot the feed continues. */
  readonly scope: string;
  change(ev: ChangeEvent): void;
  /** Everything up to offset is delivered: apply the batch. */
  upToDate(offset: number): void;
  /** The server dropped this shape from the stream; reload a snapshot. */
  mustRefetch(reason: string): void;
  /** The connection broke mid-batch; the server replays from the last up-to-date. */
  dropPartial(): void;
  /** The stream keeps failing; reload a snapshot to learn why (e.g. 401). */
  lost(err: unknown): void;
}

/**
 * One SSE connection (`GET /sync?live=1&s=shape:offset:scope...`) for every
 * feed of a client. Browsers allow about six HTTP/1.1 connections per host,
 * so a stream per collection would starve ordinary requests.
 */
export class StreamMux {
  readonly #open: EventSourceFactory;
  readonly #base: string;
  readonly #retryDelayMs: (attempt: number) => number;
  readonly #connectDelayMs: number;
  #feeds = new Map<string, Feed>();
  // Feeds the open connection was asked for. Only they may treat its
  // up-to-date as theirs: a feed added since has a different start offset.
  #connected = new Set<Feed>();
  #es: EventSourceLike | null = null;
  #timer: ReturnType<typeof setTimeout> | undefined;
  #attempt = 0;

  constructor(open: EventSourceFactory, base: string, retryDelayMs: (n: number) => number, connectDelayMs: number) {
    this.#open = open;
    this.#base = base;
    this.#retryDelayMs = retryDelayMs;
    this.#connectDelayMs = connectDelayMs;
  }

  add(feed: Feed) {
    const other = this.#feeds.get(feed.shape);
    if (other && other !== feed) throw new Error(`Shape ${feed.shape} is already followed by this sync client.`);
    this.#feeds.set(feed.shape, feed);
    // Collections starting together share one reconnect.
    this.#schedule(this.#connectDelayMs);
  }

  remove(feed: Feed) {
    if (this.#feeds.get(feed.shape) !== feed) return;
    this.#feeds.delete(feed.shape);
    this.#connected.delete(feed);
    this.#schedule(this.#connectDelayMs);
  }

  stop() {
    clearTimeout(this.#timer);
    this.#close();
    this.#feeds.clear();
  }

  #schedule(delay: number) {
    clearTimeout(this.#timer);
    this.#timer = setTimeout(() => this.#connect(), delay);
  }

  #close() {
    this.#es?.close();
    this.#es = null;
    this.#connected = new Set();
  }

  #connect() {
    this.#close();
    if (this.#feeds.size === 0) return;
    const feeds = [...this.#feeds.values()];
    const subs = feeds.map((f) => `s=${encodeURIComponent(`${f.shape}:${f.offset}:${f.scope}`)}`).join("&");
    const es = this.#open(`${this.#base}/sync?live=1&${subs}`);
    const connected = new Set(feeds);
    this.#es = es;
    this.#connected = connected;
    const mine = () => this.#es === es;

    es.addEventListener("change", (ev) => {
      if (!mine()) return;
      const c = JSON.parse(ev.data) as ChangeEvent;
      const feed = this.#feeds.get(c.shape);
      if (feed && connected.has(feed)) feed.change(c);
    });
    es.addEventListener("up-to-date", (ev) => {
      if (!mine()) return;
      const { offset } = JSON.parse(ev.data) as { offset: number };
      this.#attempt = 0;
      for (const feed of connected) feed.upToDate(offset);
    });
    es.addEventListener("must-refetch", (ev) => {
      if (!mine()) return;
      const { shape, reason } = JSON.parse(ev.data) as { shape: string; reason?: string };
      const feed = this.#feeds.get(shape);
      if (!feed || !connected.has(feed)) return;
      // The server already dropped it: no reconnect until the feed re-adds itself.
      this.#feeds.delete(shape);
      connected.delete(feed);
      feed.mustRefetch(reason ?? "");
    });
    es.onerror = () => {
      if (!mine()) return;
      for (const feed of connected) feed.dropPartial();
      if (es.readyState !== CLOSED) return; // the browser reconnects by itself
      this.#close();
      this.#attempt++;
      // A stream refused outright (e.g. 401) only shows as CLOSED; after a
      // few tries, snapshot requests surface the real status.
      if (this.#attempt >= 3) {
        this.#attempt = 0;
        const lost = [...this.#feeds.values()];
        this.#feeds.clear();
        for (const feed of lost) feed.lost(new Error("The live feed disconnected. Reloading."));
        return;
      }
      this.#schedule(this.#retryDelayMs(this.#attempt));
    };
  }
}
