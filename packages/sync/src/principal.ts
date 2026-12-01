/**
 * Every synced row belongs to a principal: the signed-in user and their
 * active org. When either changes (sign-in/out, org switch, removal), rows
 * of the old principal must not linger or keep streaming. A PrincipalScope
 * owns one set of collections per principal and replaces them wholesale.
 * Ported from zevium's principal-cache (there: TanStack Query; here: DB
 * collections).
 */
export class PrincipalScope<C extends object> {
  #key: string | null = null;
  #current: C | null = null;
  #abort = new AbortController();
  #listeners = new Set<() => void>();
  readonly #create: (signal: AbortSignal) => C;

  /** `create` builds the collections; their feeds must stop when `signal` aborts. */
  constructor(create: (signal: AbortSignal) => C) {
    this.#create = create;
  }

  static keyFor(userId: string | null | undefined, orgId: string | null | undefined): string {
    return `${userId ?? "anonymous"}:${orgId ?? "-"}`;
  }

  get key(): string | null {
    return this.#key;
  }

  /** The current principal's collections, created on first use. */
  get = (): C => {
    this.#current ??= this.#create(this.#abort.signal);
    return this.#current;
  };

  subscribe = (listener: () => void): (() => void) => {
    this.#listeners.add(listener);
    return () => this.#listeners.delete(listener);
  };

  /**
   * Record the principal the server reports. A different one than before
   * drops every collection; the first call only records it, since anything
   * created so far was created for this same session.
   */
  transition(userId: string | null | undefined, orgId: string | null | undefined): boolean {
    const key = PrincipalScope.keyFor(userId, orgId);
    if (key === this.#key) return false;
    const first = this.#key === null;
    this.#key = key;
    if (!first) this.reset();
    return !first;
  }

  /** Drop every collection now (e.g. before an org switch request returns). */
  reset(): void {
    const old = this.#current;
    this.#abort.abort();
    this.#abort = new AbortController();
    this.#current = null;
    for (const l of this.#listeners) l();
    if (old) disposeLater(old);
  }
}

interface Cleanable {
  cleanup: (options?: { dependents?: boolean }) => Promise<void> | void;
}

function isCleanable(v: unknown): v is Cleanable {
  return typeof v === "object" && v !== null && typeof (v as Cleanable).cleanup === "function";
}

// Feeds already stopped on abort. Free the rows once views have moved to the
// new collections; live queries still reading the old ones go with them.
function disposeLater(collections: object) {
  setTimeout(() => {
    for (const c of Object.values(collections)) {
      if (isCleanable(c)) void Promise.resolve(c.cleanup({ dependents: true })).catch(() => undefined);
    }
  }, 0);
}
