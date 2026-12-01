// hoard main service for Supabase edge-runtime. Go proxies every function
// call here with X-Hoard-* headers naming the generated entry module, the
// app and the limits; this service creates (or reuses) a user worker for that
// app/deployment/function and forwards the request with its public URL.
// Only Go knows HOARD_EDGE_SECRET, so nothing else can drive this service.

const SECRET = Deno.env.get("HOARD_EDGE_SECRET") ?? "";

// Literal hosts user code may not name. Names resolving to private addresses
// are stopped by the egress proxy; raw sockets by the Landlock policy Go
// applies to this process.
const DENY_NET = [
  "127.0.0.1", "localhost", "0.0.0.0", "[::1]", "[::]",
  "169.254.169.254", "[fd00:ec2::254]", "metadata.google.internal",
];

// Host paths never reach visitors or app logs: errors name files relative to
// the deployment. DATA_DIR (as given and with symlinks resolved) comes from Go;
// VFS is where the runtime mounts a worker's modules while it runs.
let DATA_DIRS: string[] = [];
try {
  DATA_DIRS = JSON.parse(Deno.env.get("HOARD_DATA_DIRS") ?? "[]");
} catch {
  // keep the generic rules below
}
const VFS = "/var/tmp/sb-compile-edge-runtime/";
const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const PATH_TAIL = "[^\\s\"'`)]*";

// scrub rewrites a runtime error for the app: the deployment's own files
// become deployment-relative, imports refused by the import map (Go writes it
// next to the entry; see internal/edge) say so, and any other host path is
// hidden.
function scrub(msg: string, service: string, deployDir: string): string {
  msg = msg.replace(
    /Unsupported scheme "hoard-denied" for module "hoard-denied:[^"]*"\.?(?:\s*Supported schemes:(?:\s*- "[^"]*")*)?/g,
    "Import refused: a function can only import files inside its own deployment.",
  );
  msg = msg.replace(/hoard-denied:[^\s"'`)]*/g, "(outside this deployment)");
  const app = service.split("/").filter(Boolean).pop() ?? "";
  const deployVFS = VFS + app + deployDir.slice(service.length);
  for (const dir of [deployDir, deployVFS]) {
    if (!dir) continue;
    const enc = new URL("file://" + dir + "/").href;
    msg = msg.replaceAll(enc, "").replaceAll("file://" + dir + "/", "").replaceAll(dir + "/", "");
  }
  for (const dir of [...DATA_DIRS, VFS]) {
    if (!dir) continue;
    const enc = new URL("file://" + dir).href;
    for (const d of new Set([enc, "file://" + dir, dir])) {
      msg = msg.replace(new RegExp(escapeRe(d) + PATH_TAIL, "g"), "(server path)");
    }
  }
  return msg.replace(/file:\/\/\/[^\s"'`)]*/g, "(server path)");
}

// Idle workers hold ~12 MB each; retire them after a minute.
setInterval(() => {
  EdgeRuntime.userWorkers.tryCleanupIdleWorkers(60_000).catch(() => {});
}, 30_000);

function fail(status: number, code: string, message: string): Response {
  return new Response(JSON.stringify({ error: { code, message } }), {
    status,
    headers: { "content-type": "application/json; charset=utf-8", "x-hoard-error": code },
  });
}

// edge-runtime (per_request) has one CPU counter per worker, reset when a
// request starts. A fresh worker's boot (module evaluation plus ~10 ms of the
// runtime's own setup, even for an empty module) runs after create() returns,
// so it landed in the first visitor request's budget and killed it at random.
// A no-op warm-up request now takes the boot instead. There is no separate
// startup CPU limit in v1.80.0: boot is bounded by the per-request hard limit
// (top-level `while(true){}` dies there) and by STARTUP_WALL_MS.
// .agents/notes/platform/fix-cold-start-cpu.md
const STARTUP_WALL_MS = 2_000;
const warmed = new Map<string, Promise<void>>();

function warmUp(worker: { key: string; fetch: (r: Request, o?: { signal?: AbortSignal }) => Promise<Response> }, req: Request): Promise<void> {
  let p = warmed.get(worker.key);
  if (!p) {
    const probe = new Request("http://hoard.internal/_hoard/warmup", { headers: { "x-hoard-warmup": "1" } });
    EdgeRuntime.applySupabaseTag(req, probe);
    p = worker.fetch(probe, { signal: AbortSignal.timeout(STARTUP_WALL_MS) }).then(async (res) => {
      await res.body?.cancel();
    });
    // Dead workers' keys are never reused; re-warming a live one is harmless.
    if (warmed.size > 10_000) warmed.clear();
    warmed.set(worker.key, p);
    p.catch(() => warmed.delete(worker.key));
  }
  return p;
}

Deno.serve(async (req: Request) => {
  const url = new URL(req.url);
  if (url.pathname === "/_hoard/health") return Response.json({ ok: true });
  const h = req.headers;
  if (!SECRET || h.get("x-hoard-secret") !== SECRET) return fail(403, "forbidden", "forbidden");

  const entry = h.get("x-hoard-entry");
  const service = h.get("x-hoard-service");
  const app = h.get("x-hoard-app") ?? "";
  const org = h.get("x-hoard-org") ?? "";
  const deploy = h.get("x-hoard-deploy") ?? "";
  const deployDir = h.get("x-hoard-deploy-dir") ?? "";
  const publicURL = h.get("x-hoard-url");
  const pool = h.get("x-hoard-pool");
  const ref = h.get("x-hoard-ref") ?? "";
  const kvToken = h.get("x-hoard-kv-token") ?? "";
  const connectorsToken = h.get("x-hoard-connectors-token") ?? "";
  let limits: { cpuSoftMs: number; cpuHardMs: number; memoryMb: number; workerTimeoutMs: number };
  try {
    limits = JSON.parse(h.get("x-hoard-limits") ?? "");
  } catch {
    return fail(400, "bad_request", "missing limits");
  }
  if (!entry || !service || !deployDir || !publicURL || !pool) return fail(400, "bad_request", "missing X-Hoard-* headers");

  const headers = new Headers();
  for (const [k, v] of h) if (!k.startsWith("x-hoard-")) headers.append(k, v);
  const hasBody = req.method !== "GET" && req.method !== "HEAD";
  const inner = new Request(publicURL, { method: req.method, headers, body: hasBody ? req.body : null });
  EdgeRuntime.applySupabaseTag(req, inner);

  let worker;
  try {
    worker = await EdgeRuntime.userWorkers.create({
      servicePath: service,
      maybeEntrypoint: "file://" + entry,
      poolKey: pool,
      forceCreate: false,
      noModuleCache: false,
      noNpm: true,
      allowRemoteModules: false,
      memoryLimitMb: limits.memoryMb,
      cpuTimeSoftLimitMs: limits.cpuSoftMs,
      cpuTimeHardLimitMs: limits.cpuHardMs,
      workerTimeoutMs: limits.workerTimeoutMs,
      envVars: [["HOARD_APP", app], ["HOARD_KV_TOKEN", kvToken], ["HOARD_CONNECTORS_TOKEN", connectorsToken]],
      permissions: {
        allow_net: [],
        deny_net: DENY_NET,
        // Workers read files through the eszip VFS, not the host, but keep
        // the grant to the deployment anyway.
        allow_read: [deployDir],
        allow_env: ["HOARD_APP", "HOARD_KV_TOKEN", "HOARD_CONNECTORS_TOKEN"],
        allow_write: null,
        allow_run: null,
        allow_ffi: null,
        allow_sys: null,
      },
      context: { projectRef: ref, otel: { "hoard.app": app, "hoard.org": org, "hoard.deploy": deploy } },
    });
  } catch (e) {
    // Boot errors are the user's own syntax/import errors; hide server paths.
    const msg = scrub(String((e as Error)?.message ?? e), service, deployDir);
    return fail(500, "boot_error", "Function failed to start: " + msg);
  }
  try {
    await warmUp(worker, req);
    return await worker.fetch(inner);
  } catch (e) {
    const name = (e as Error)?.name ?? "";
    const msg = String((e as Error)?.message ?? e);
    if (name === "TimeoutError") {
      return fail(504, "startup_timeout", `Function did not finish starting within ${STARTUP_WALL_MS / 1000} s.`);
    }
    if (name === "WorkerResourceExhausted" || /resource limit/i.test(msg)) {
      return fail(503, "limit_exceeded", "Function exceeded its CPU or memory limit and was stopped.");
    }
    if (name === "WorkerRequestCancelled" || /cancel/i.test(msg)) {
      return fail(503, "cancelled", "Function was stopped before it answered.");
    }
    return fail(500, "worker_error", "Function failed: " + scrub(msg, service, deployDir));
  }
});
