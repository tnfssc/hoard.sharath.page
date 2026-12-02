// hoard function runtime shim: builds env (KV and CONNECTORS bindings) and serves the app's
// default export, Workers-style: `export default fn` or `{ fetch }`, called as
// fn(request, env, ctx).
import { current, endRequest, logRequestError, originalFetch } from "./prelude.js";
import { scrub as scrubPaths } from "./scrub.js";

const APP = Deno.env.get("HOARD_APP") ?? "";
const TOKEN = Deno.env.get("HOARD_KV_TOKEN") ?? "";
const BASE = "http://hoard.internal/kv/" + encodeURIComponent(APP) + "/";
const enc = encodeURIComponent;

async function call(op, query, init = {}) {
  return originalFetch(BASE + op + "?" + query, {
    ...init,
    headers: { "x-hoard-kv-token": TOKEN, ...(init.headers ?? {}) },
  });
}

async function fail(r) {
  let msg = "KV error " + r.status;
  try {
    const j = await r.json();
    msg = j?.error?.message ?? msg;
  } catch {
    // keep status message
  }
  throw new Error(msg);
}

const KV = Object.freeze({
  async get(key) {
    if (typeof key !== "string") throw new TypeError("KV.get needs a string key");
    const r = await call("get", "key=" + enc(key));
    if (r.status === 404) {
      await r.body?.cancel();
      return null;
    }
    if (!r.ok) await fail(r);
    return r.text();
  },
  async put(key, value) {
    if (typeof key !== "string" || typeof value !== "string") throw new TypeError("KV.put needs a string key and value");
    const r = await call("put", "key=" + enc(key), { method: "PUT", body: value });
    if (!r.ok) await fail(r);
    await r.body?.cancel();
  },
  async delete(key) {
    if (typeof key !== "string") throw new TypeError("KV.delete needs a string key");
    const r = await call("delete", "key=" + enc(key), { method: "DELETE" });
    if (!r.ok) await fail(r);
    await r.body?.cancel();
  },
  async list(opts) {
    const prefix = (opts && opts.prefix) || "";
    const r = await call("list", "prefix=" + enc(prefix));
    if (!r.ok) await fail(r);
    return r.json();
  },
});

// env.CONNECTORS.<name>.fetch(path, init): calls the API behind a connection
// declared in hoard.json. hoard injects the credential on its side; this
// isolate only holds a per-deployment token for hoard's internal endpoint.
const CONNECTORS_TOKEN = Deno.env.get("HOARD_CONNECTORS_TOKEN") ?? "";
const CONNECTORS_BASE = "http://hoard.internal/connectors/";

export class ConnectorError extends Error {
  constructor(connector, code, status, message) {
    super(message);
    this.name = "ConnectorError";
    this.connector = connector;
    this.code = code;
    this.status = status;
  }
}

// Header values must be ASCII: percent-encode anything else, keep existing
// escapes as they are.
const asciiPath = (p) => p.replace(/[^\x21-\x7e]/g, (c) => encodeURIComponent(c));

function connector(name) {
  return Object.freeze({
    async fetch(path, init = {}) {
      if (typeof path !== "string" || !path.startsWith("/") || path.startsWith("//")) {
        throw new TypeError(
          `env.CONNECTORS.${name}.fetch needs a path starting with "/" (relative to the connection's base URL), got ${JSON.stringify(path)}`,
        );
      }
      const headers = new Headers(init.headers ?? {});
      for (const k of [...headers.keys()]) if (k.startsWith("x-hoard-")) headers.delete(k);
      headers.set("x-hoard-connectors-token", CONNECTORS_TOKEN);
      headers.set("x-hoard-connector-path", asciiPath(path));
      // The visitor of the request running now (one per worker at a time),
      // for "as": "viewer" bindings. hoard revokes it when the request ends.
      if (current.viewer) headers.set("x-hoard-viewer-token", current.viewer);
      const method = (init.method ?? "GET").toUpperCase();
      const res = await originalFetch(CONNECTORS_BASE + encodeURIComponent(name), {
        method,
        headers,
        body: method === "GET" || method === "HEAD" ? undefined : init.body,
        signal: init.signal,
        redirect: "manual",
      });
      const code = res.headers.get("x-hoard-connector-error");
      if (code) {
        let msg = `connector ${name} failed (${res.status} ${code})`;
        try {
          msg = (await res.json())?.error?.message ?? msg;
        } catch {
          // keep the generic message
        }
        throw new ConnectorError(name, code, res.status, msg);
      }
      return res;
    },
    // Typed seam for MCP-backed connections (not implemented yet).
    async listTools() {
      throw new ConnectorError(name, "not_supported", 501, "MCP connectors aren't supported yet.");
    },
    async callTool() {
      throw new ConnectorError(name, "not_supported", 501, "MCP connectors aren't supported yet.");
    },
  });
}

const connectorCache = new Map();
const CONNECTORS = new Proxy(Object.freeze({}), {
  get(_t, prop) {
    // Not thenable, not serializable: awaiting or logging env stays sane.
    if (typeof prop !== "string" || prop === "then" || prop === "toJSON") return undefined;
    let c = connectorCache.get(prop);
    if (!c) {
      c = connector(prop);
      connectorCache.set(prop, c);
    }
    return c;
  },
  set() {
    return false;
  },
  defineProperty() {
    return false;
  },
  deleteProperty() {
    return false;
  },
});

// This file sits in <app>/entries/<deploy>/; the app's files are in
// <app>/deploys/<deploy>/. Error text names them relative to the deployment
// and hides every other path (imports outside it are refused by the import
// map; see internal/edge).
const HERE = new URL(".", import.meta.url);
const DEPLOY_DIR = decodeURIComponent(
  new URL("../../deploys/" + HERE.pathname.split("/").filter(Boolean).pop(), HERE).pathname,
);
const scrub = (msg) => scrubPaths(msg, [DEPLOY_DIR], []);

export function start(mod) {
  const fn = typeof mod === "function"
    ? mod
    : mod && typeof mod.fetch === "function"
    ? mod.fetch.bind(mod)
    : null;
  const env = Object.freeze({ KV, CONNECTORS });
  const ctx = Object.freeze({
    waitUntil(p) {
      if (typeof EdgeRuntime !== "undefined" && EdgeRuntime.waitUntil) EdgeRuntime.waitUntil(p);
    },
    passThroughOnException() {},
  });
  // Failures the function caused get x-hoard-error* headers (outcome and
  // message for function logs; Go strips them before the visitor).
  const failed = (msg) =>
    new Response(msg + "\n", {
      status: 500,
      headers: {
        "content-type": "text/plain; charset=utf-8",
        "x-hoard-error": "exception",
        "x-hoard-error-message": encodeURIComponent(msg.slice(0, 1000)),
      },
    });
  const handle = async (req, rid) => {
    if (!fn) {
      return failed("Function has no default export: use `export default function (req, env) {...}` or `export default { fetch }`.");
    }
    try {
      const res = await fn(req, env, ctx);
      if (!(res instanceof Response)) return failed("Function did not return a Response.");
      return res;
    } catch (e) {
      logRequestError(rid, "Uncaught " + (e && e.stack ? e.stack : String(e)));
      return failed("Uncaught exception: " + scrub(e && e.message ? e.message : String(e)));
    }
  };
  Deno.serve(async (req) => {
    // The main service's warm-up of a fresh worker (visitors can't send
    // x-hoard-* headers): answering it means the module has finished booting.
    if (req.headers.has("x-hoard-warmup")) return new Response(null, { status: 204 });
    const rid = req.headers.get("hoard-request-id") ?? "";
    const viewer = req.headers.get("x-hoard-viewer-token") ?? "";
    if (viewer) {
      // User code never sees the token; connector calls attach it.
      const headers = new Headers(req.headers);
      headers.delete("x-hoard-viewer-token");
      req = new Request(req, { headers });
    }
    current.rid = rid;
    current.viewer = viewer;
    try {
      return await handle(req, rid);
    } finally {
      if (current.rid === rid) current.rid = "";
      if (current.viewer === viewer) current.viewer = "";
      if (rid) endRequest(rid);
    }
  });
}
