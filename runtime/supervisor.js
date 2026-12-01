// Supervisor worker for the hoard workerd runtime. Go proxies every function
// call here with X-Hoard-* headers describing the target. The supervisor loads
// the route file into a dynamic isolate (cached per script@version) and runs it
// with a restricted env: { KV } only, and a public-only outbound network.

// SHIM is the module that wraps the user's route file. It builds the user env
// (KV wrapper only) so the raw KV service binding and token never reach user code.
const SHIM = `
import h from "./route.js";

const enc = encodeURIComponent;

function makeKV(svc, token, app) {
  const call = (op, query, init) => {
    const headers = { "x-hoard-kv-token": token };
    return svc.fetch("http://kv/kv/" + app + "/" + op + "?" + query, { ...init, headers });
  };
  const fail = async (r) => {
    let msg = "kv " + r.status;
    try { msg = (await r.json()).error || msg; } catch (e) {}
    throw new Error(msg);
  };
  return {
    async get(key) {
      const r = await call("get", "key=" + enc(key));
      if (r.status === 404) return null;
      if (!r.ok) await fail(r);
      return r.text();
    },
    async put(key, value) {
      if (typeof key !== "string" || typeof value !== "string") throw new TypeError("KV.put needs string key and value");
      const r = await call("put", "key=" + enc(key), { method: "PUT", body: value });
      if (!r.ok) await fail(r);
    },
    async delete(key) {
      const r = await call("delete", "key=" + enc(key), { method: "DELETE" });
      if (!r.ok) await fail(r);
    },
    async list(opts) {
      const prefix = (opts && opts.prefix) || "";
      const r = await call("list", "prefix=" + enc(prefix));
      if (!r.ok) await fail(r);
      return r.json();
    },
  };
}

export default {
  fetch(req, env, ctx) {
    const userEnv = { KV: makeKV(env.KVSVC, env.KVTOKEN, env.KVAPP) };
    const fn = typeof h === "function" ? h : h.fetch.bind(h);
    return fn(req, userEnv, ctx);
  },
};
`;

// missingWorker answers 404 for a route file that does not exist.
const missingWorker = {
  compatibilityDate: "2026-11-01",
  mainModule: "shim.js",
  modules: {
    "shim.js": `export default { fetch() { return new Response(JSON.stringify({ error: "script not found" }), { status: 404, headers: { "content-type": "application/json" } }); } };`,
  },
};

function jsonErr(status, msg) {
  return new Response(JSON.stringify({ error: msg }), {
    status,
    headers: { "content-type": "application/json" },
  });
}

export default {
  async fetch(req, env) {
    if (new URL(req.url).pathname === "/__hoard/health") {
      return new Response("ok\n");
    }

    // workerd listens on loopback; only hoard knows the per-process secret.
    if (req.headers.get("x-hoard-secret") !== env.SECRET) return jsonErr(403, "forbidden");

    const script = req.headers.get("x-hoard-script");
    const version = req.headers.get("x-hoard-version") ?? "";
    const app = req.headers.get("x-hoard-app");
    const publicURL = req.headers.get("x-hoard-url");
    const kvToken = req.headers.get("x-hoard-kv-token") ?? "";
    if (!script || !app || !publicURL) return jsonErr(400, "missing X-Hoard-* headers");

    try {
      const worker = env.LOADER.get(script + "@" + version, async () => {
        const src = await env.APPS.fetch("http://apps/" + script);
        // A missing file caches a 404 worker under this version. Version is
        // mtime+size, so creating the file later produces a new key.
        if (!src.ok) return missingWorker;
        return {
          compatibilityDate: "2026-11-01",
          mainModule: "shim.js",
          modules: {
            "shim.js": SHIM,
            "route.js": await src.text(),
          },
          globalOutbound: env.NET,
          env: { KVSVC: env.KV, KVTOKEN: kvToken, KVAPP: app },
        };
      });

      const headers = new Headers(req.headers);
      for (const k of [...headers.keys()]) {
        if (k.startsWith("x-hoard-")) headers.delete(k);
      }
      const inner = new Request(publicURL, {
        method: req.method,
        headers,
        body: req.body,
      });
      return await worker.getEntrypoint().fetch(inner);
    } catch (e) {
      return jsonErr(500, e && e.message ? e.message : String(e));
    }
  },
};
