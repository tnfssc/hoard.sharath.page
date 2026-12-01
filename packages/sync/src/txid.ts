/**
 * Tracks how far a feed has been applied. Every mutation endpoint returns the
 * change-log position of its write (`txid`); once a feed has applied up to
 * that position, the write's rows are in the collection and the optimistic
 * state can drop.
 */
export class TxidTracker {
  #offset = 0;
  #waiters = new Set<{ txid: number; resolve: () => void }>();

  get offset() {
    return this.#offset;
  }

  /** Record that everything up to `offset` is applied. Never moves backwards. */
  advance(offset: number) {
    if (offset <= this.#offset) return;
    this.#offset = offset;
    for (const w of this.#waiters) {
      if (w.txid <= offset) {
        this.#waiters.delete(w);
        w.resolve();
      }
    }
  }

  /** Resolves once `txid` is applied; rejects after `timeoutMs`. */
  wait(txid: number, timeoutMs: number): Promise<void> {
    if (txid <= this.#offset) return Promise.resolve();
    return new Promise((resolve, reject) => {
      const waiter = {
        txid,
        resolve: () => {
          clearTimeout(timer);
          resolve();
        },
      };
      const timer = setTimeout(() => {
        this.#waiters.delete(waiter);
        reject(new Error(`Timed out waiting for change ${txid} on the live feed.`));
      }, timeoutMs);
      this.#waiters.add(waiter);
    });
  }
}
