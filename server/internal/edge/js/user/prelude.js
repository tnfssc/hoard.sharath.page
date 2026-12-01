// hoard prelude: evaluated before the app's module (it is the entry's first
// import). It removes escape hatches around the egress proxy so all network
// access goes through fetch, which the runtime routes via the proxy. Raw
// sockets are also blocked below the runtime by Landlock; this layer gives
// clear errors and covers kernels without Landlock networking.
import { AsyncLocalStorage } from "node:async_hooks";

const D = globalThis.Deno;
const unavailable = (name) =>
  function () {
    throw new Error(name + " is not available in hoard functions; use fetch()");
  };
for (const name of [
  // listen/listenTls stay: Deno.serve uses them, and the runtime virtualizes
  // them inside user workers (no real socket is bound).
  "connect", "connectTls", "startTls", "listenDatagram",
  "createHttpClient", "Command", "run", "dlopen", "resolveDns", "openKv",
]) {
  try {
    Object.defineProperty(D, name, { value: unavailable("Deno." + name), configurable: false, writable: false });
  } catch {
    // Non-configurable in this runtime build: leave it to Landlock.
  }
}
for (const name of ["WebSocket", "WebSocketStream"]) {
  try {
    Object.defineProperty(globalThis, name, { value: unavailable(name), configurable: false, writable: false });
  } catch {
    // ignore
  }
}
export const originalFetch = globalThis.fetch;

// Function logs. Console output reaches hoard as edge-runtime Log events,
// attributed to the app by worker metadata. Lines printed while a request
// runs carry its id in a tag the event worker strips, so hoard can group
// them; AsyncLocalStorage follows awaits and timers. Lines past MAX_LINES per
// request are dropped here (one notice at the end) so a chatty loop doesn't
// flood the event channel; hoard re-checks the caps on its side.
export const requestContext = new AsyncLocalStorage();
const MAX_LINES = 100;
const tag = (rid) => "\x1ehoard:" + rid + "\x1e";
const counts = new Map();
const C = globalThis.console;
const raw = {};
for (const name of ["log", "info", "debug", "warn", "error", "trace", "dir"]) {
  const orig = C[name];
  if (typeof orig !== "function") continue;
  raw[name] = orig.bind(C);
  C[name] = function (...args) {
    const rid = requestContext.getStore();
    if (!rid) return raw[name](...args);
    let c = counts.get(rid);
    if (!c) {
      if (counts.size > 1000) counts.clear();
      c = { n: 0, dropped: 0 };
      counts.set(rid, c);
    }
    if (c.n >= MAX_LINES) {
      c.dropped++;
      return;
    }
    c.n++;
    if (name === "dir") return raw.log(tag(rid) + D.inspect(args[0], args[1]));
    // Prefixing the first string keeps format specifiers (%s, %o) working.
    if (typeof args[0] === "string") args[0] = tag(rid) + args[0];
    else args.unshift(tag(rid));
    return raw[name](...args);
  };
}

// logRequestError prints an error line for rid even past the line cap.
export function logRequestError(rid, text) {
  if (rid) raw.error(tag(rid) + text);
  else raw.error(text);
}

// endRequest reports dropped lines and forgets the request's counter.
export function endRequest(rid) {
  const c = counts.get(rid);
  counts.delete(rid);
  if (c && c.dropped > 0) {
    raw.warn(tag(rid) + `[hoard] ${c.dropped} more log lines from this request were dropped (limit ${MAX_LINES} per request).`);
  }
}
