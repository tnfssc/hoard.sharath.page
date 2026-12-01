---
name: dataplane-function-runtime
description: Verified 2026-12-02 — how hoard runs functions in embedded edge-runtime v1.80.0: lazy extraction, entry shim modules, pool keys, limit mapping, Landlock sandbox, supervision, cold-start numbers.
---

# Function runtime (edge-runtime) as built

**Status:** built and verified 2026-12-02 (`server/internal/edge`, `scripts/e2e-dataplane.sh`).

## Binary

- `go build -tags edgeruntime` embeds `internal/edge/blob/edge-runtime-linux-<arch>.zst`.
  - `scripts/fetch-edge-runtime.sh [arm64]` writes it (gitignored): 33 MB for amd64, 36 MB for arm64.
  - The arm64 build cross-compiles but has not been run.
- Untagged builds have no runtime.
- Lookup order: `EDGE_RUNTIME_BIN`, then the embedded copy, then a 503 `functions_unavailable` that names
  `EDGE_RUNTIME_BIN`.
- Extraction is lazy (first function call) to `DATA_DIR/runtime/<sha16>/edge-runtime`. Old sha dirs are pruned.

## Process

- `edge-runtime start -i 127.0.0.1 -p <free port> --policy per_request`. The embedded main service and event
  worker are written to `DATA_DIR/runtime/js-<hash>/`.
- Env is minimal: `HTTP(S)_PROXY` (hoard's egress proxy), `HOARD_EDGE_SECRET` and `NO_COLOR=1` (plain console
  text for function logs).
- It is started from a locked OS thread that first applies **Landlock (ABI ≥ 4): TCP connect only to the egress
  proxy port**. Pdeathsig SIGKILL. If Landlock can't be applied the runtime isn't started unless
  `FN_SANDBOX=optional` (`decision-fn-sandbox-fail-closed.md`).
- Supervision:
  - health probe every 10 s; killed after 3 misses
  - restarted 1 s after any exit
  - backoff after repeated start failures

## Per call

- Go writes (once) `entries/<dep>/fn-<hash>.js`:
  `import "./prelude.js"; import mod from "../../deploys/<dep>/api/x.js"; import { start } from "./runtime.js"; start(mod);`
  - prelude.js removes `Deno.connect/connectTls/startTls/createHttpClient/Command/...` and WebSocket before
    user code evaluates. `listen`/`listenTls` must stay: `Deno.serve` uses them.
  - runtime.js builds `env.KV` and calls `fn(req, env, ctx)`; the module may `export default fn` or `{fetch}`.
- Go proxies to the main service with `X-Hoard-*` headers: secret, entry, app/org/deploy, public URL, KV token,
  projectRef, limits.
- `poolKey = app:deploy:entry:limits`, so a redeploy or a quota change gets fresh isolates.

## Limits

| Limit | Value | Outcome |
|---|---|---|
| Hard CPU | org `cpu_ms_per_request` (default 10) | 503 `limit_exceeded` |
| Soft CPU | ¾ of hard (unused by `per_request`) | |
| Startup CPU | same hard limit (no separate one in v1.80.0) | 503 `limit_exceeded` |
| Startup wall | 2 s (`STARTUP_WALL_MS` in main service) | 504 `startup_timeout` |
| Memory | `FN_MEMORY_MB` (128) | 503 `limit_exceeded` |
| Isolate lifetime | 5 min, so CPU totals land | |
| Per-request wall | `FN_WALL_TIMEOUT` (30 s), enforced by Go | 504 |

Each new worker gets a no-op warm-up request (`x-hoard-warmup`, answered by runtime.js) before the visitor's.
Without it, boot CPU (~10 ms even for an empty module) landed in the first request's budget and killed it at
random (`fix-cold-start-cpu.md`).

Boot errors (parse/link) return 500 `boot_error`; a throw while the module evaluates surfaces as an event loop
error on the first request and returns 500 `exception`. Server paths are scrubbed from both, and from console
lines, by one scrubber (`js/scrub.js`, used by the main service, the event worker and the shim). Each entries dir
has a `deno.json` import map that confines the worker's modules to its own deployment
(`fix-function-import-sandbox.md`). Console output and per-request outcomes feed function logs
(`function-logs.md`).

## Numbers (this box)

| Case | Time |
|---|---|
| First call on a fresh data dir | 0.6 s (0.44 s is extraction) |
| Cold process | 0.16–0.23 s |
| Warm call | 2–4 ms |
| `while(true)`, 3 in parallel | killed in ~40–60 ms; another app answered in ~10 ms meanwhile |
| Top-level `while(true)` | killed at startup in ~80 ms |
| Worker boot (metered CPU) | 8–12 ms, mostly the runtime's own |

Binary size (`-s -w`): 65 MB. tursogo's embedded native lib is about 20 MB of that.
