// hoard function runtime shim: builds env (KV binding) and serves the app's
// default export, Workers-style: `export default fn` or `{ fetch }`, called as
// fn(request, env, ctx).
import { originalFetch } from "./prelude.js";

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

export function start(mod) {
  const fn = typeof mod === "function"
    ? mod
    : mod && typeof mod.fetch === "function"
    ? mod.fetch.bind(mod)
    : null;
  const env = Object.freeze({ KV });
  const ctx = Object.freeze({
    waitUntil(p) {
      if (typeof EdgeRuntime !== "undefined" && EdgeRuntime.waitUntil) EdgeRuntime.waitUntil(p);
    },
    passThroughOnException() {},
  });
  Deno.serve(async (req) => {
    if (!fn) {
      return new Response("Function has no default export: use `export default function (req, env) {...}` or `export default { fetch }`.\n", { status: 500 });
    }
    try {
      const res = await fn(req, env, ctx);
      if (!(res instanceof Response)) {
        return new Response("Function did not return a Response.\n", { status: 500 });
      }
      return res;
    } catch (e) {
      return new Response("Uncaught exception: " + (e && e.message ? e.message : String(e)) + "\n", { status: 500 });
    }
  });
}
