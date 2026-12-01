// hoard prelude: evaluated before the app's module (it is the entry's first
// import). It removes escape hatches around the egress proxy so all network
// access goes through fetch, which the runtime routes via the proxy. Raw
// sockets are also blocked below the runtime by Landlock; this layer gives
// clear errors and covers kernels without Landlock networking.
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
