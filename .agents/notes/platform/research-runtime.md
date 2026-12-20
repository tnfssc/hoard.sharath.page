---
name: research-runtime
description: Verified 2026-12-01 — runtime pick for tenant JS functions. Supabase edge-runtime (per_request policy) enforces CPU/memory per isolate without hurting other tenants; workerd is runner-up. Includes metering plan and egress gaps.
---

# Function runtime research

Verified on 2026-12-01. "Tested" means run on this machine; "read" means primary-source docs/code only.
Prototype + probes: `.tmp/research-runtime/` (`run.sh`, `er/main`, `er/events`, `er/functions/*`, `ivm/test.mjs`).

## Pick: Supabase edge-runtime v1.80.0 (2026-11-26), `--policy per_request`

Tested with `ghcr.io/supabase/edge-runtime:v1.80.0` (1.14 GB, amd64; native arm64 tarballs also released).
`./run.sh` starts it with `start --main-service /srv/main --event-worker /srv/events --policy per_request`.
Main service calls `EdgeRuntime.userWorkers.create({ servicePath, memoryLimitMb: 64, cpuTimeSoftLimitMs: 50,
cpuTimeHardLimitMs: 100, workerTimeoutMs, permissions, envVars, context: { otel: { app } } })` then `worker.fetch(req)`.

Results (tested):
- `export default { fetch }` user files work as-is. Workers-style API (Request/Response/streams/fetch) is Deno's.
- `while(true){}`: killed after ~105-150 ms CPU, 500 `WorkerResourceExhausted`. Other tenants answered in 2-3 ms
  during the loop. Process stays healthy, next request boots a fresh worker.
- Memory hog (JS heap and ArrayBuffer): killed at ~70 MB (limit 64), others unaffected.
- `per_request`: CPU counter resets each request (8 x 20 ms on one warm worker all fine; 150 ms request killed).
  Default `per_worker` counts CPU over the worker's *lifetime*: soft limit retires it (new cold boot), hard kills it.
- Latency: cold boot 20-50 ms, warm 2-3 ms. Concurrency: per_request spawns extra workers per function (20
  parallel -> 21 workers).
- Density: ~12 MiB RSS per warm worker (200 workers = 2.4 GiB). Idle eviction needed:
  `EdgeRuntime.userWorkers.tryCleanupIdleWorkers(ms)` (in prototype, not measured).
- Permissions: fs read/write, env, subprocess, `127.0.0.1`, `169.254.169.254`, docker host IP all denied.
- **Gaps:** `deny_net` rejects CIDRs (worker boot error). Hostnames resolving to private IPs bypass it:
  `fetch("http://localtest.me:9000/...")` reached the main service on loopback. User `fetch` honours
  `HTTP_PROXY`/`HTTPS_PROXY` (verified via a logging proxy). A black-holed proxy hung the request 40 s, so set
  `--user-worker-request-idle-timeout` (in run.sh, not verified).
- All tenants share one process (V8 isolates, thread per worker). A V8 escape or native crash hits everyone.

Read only: `PermissionsOptions`, `traceRateLimitOptions` (per-URL outbound request budgets),
`context.projectRef` ("stamped into the User-Agent of every request the worker makes") in
[types/global.d.ts](https://github.com/supabase/edge-runtime/blob/main/types/global.d.ts); CPU timer is a per-thread
CPU-clock alarm that interrupts the isolate
([supervisor](https://github.com/supabase/edge-runtime/tree/main/crates/base/src/worker/supervisor)).
README still says "Beta Software. There will be breaking changes".

### Metering with edge-runtime
- Requests, wall time, response bytes: count in the main service (wrap response body in a counting stream),
  keyed by org/app/route.
- CPU ms: the event worker (`--event-worker`, `new EventManager()`) gets `Shutdown {reason, cpu_time_used,
  memory_used}` and `UncaughtException {cpu_time_used}` with `metadata.otel_attributes` set by the main service.
  It is a per-worker-lifetime total, not per request. Sum per app for billing. Cap `workerTimeoutMs` (e.g. 5 min)
  so totals land often. Per-request CPU would need a patch.
- Outbound egress + subrequests + SSRF: force `HTTPS_PROXY` to an egress proxy (smokescreen-style) that blocks
  private IPs after DNS resolution and counts bytes per app (attribute via `projectRef` UA, unverified).
  Or enforce at network layer (netns/iptables). Don't rely on `deny_net` alone.

## Runner-up: workerd (already prototyped, `.agents/notes/apps/workerd-sandbox.md`)
Best Workers API fidelity, but OSS uses `NullIsolateLimitEnforcer`: "single-tenant runtime: no limits"
([single-tenant-policy.h](https://github.com/cloudflare/workerd/blob/main/src/workerd/server/factory/single-tenant-policy.h),
[#8350](https://github.com/cloudflare/workerd/issues/8350)). Loader `limits: {cpuMs}` is accepted and ignored. No
2025-26 change brings enforcement to OSS (read). Viable only with process-per-tenant-shard + watchdog SIGKILL +
cgroup memory; one runaway kills its whole shard and CPU can only be metered per process (cgroup `cpu.stat`).

## Others
- **isolated-vm 7.0.2** (tested, Node 24): 100 ms timeout stops `while(true)`, host event loop kept running;
  heap hog disposes the isolate; `isolate.cpuTime`/`wallTime` (ns) give exact per-call CPU, ideal for billing;
  ~3 ms create, ~1.2 MiB/isolate. But bare V8: no `fetch`, `Request`, `Response`, `URL`, `TextEncoder`, `setTimeout`
  — whole Workers API to build. README says "maintenance mode"; `timeout` is wall-clock; memory limit "a guideline";
  critical host-memory-corruption advisory GHSA-864f-rcv7-6rh4 (2026-08, fixed 7.0.1). Read.
- **Deno** v2.9.8 (read): permissions only, no CPU/memory limits; `--deny-net` has no CIDR. denoland/celld enforces
  Loader `cpuMs` but its docs say "not safe for hostile multi-tenant use".
- **OpenWorkers** (read): Rust+V8, Workers-style, per-request CPU (thread CPU clock, default 50 ms) and heap
  limits. Postgres-coupled platform, one maintainer. Worth a hands-on look if edge-runtime disappoints.
- **WASM** (read): wasmtime fuel = deterministic instruction metering (2-3x slower than epochs). StarlingMonkey
  (Spin JS, Fastly) has fetch/streams but Spin's JS uses `fire(app)` not `export default {fetch}`; Spin's hard
  deadline is wall-time and embedder-only. Javy has no fetch. Fast cold start, slow JS, more build tooling.
- **Bun**: no sandbox at all.
