---
name: fix-cold-start-cpu
description: Verified 2026-12-02 — first request to a fresh function worker got 503 limit_exceeded at random because edge-runtime meters worker boot in the same per-request CPU counter. Fix is a no-op warm-up request per new worker. v1.80.0 has no separate startup CPU limit.
---

# Cold-start CPU kills (fixed 2026-12-02)

**Symptom:** `scripts/e2e-dataplane.sh` failed often: the first `api/counter` call after a deploy returned 503
`limit_exceeded` about 48 ms in, with "CPU time limit reached" in the runtime log. Org default
`cpuMsPerRequest` is 10.

## Root cause (read in v1.80.0 source, then measured)

- `userWorkers.create()` resolves after `DenoRuntime::new` and `init_main_module`, which are not metered.
  Module evaluation (`mod_evaluate`), the load event and event-loop polls run afterwards and are metered
  (`crates/base/src/runtime/mod.rs`, `with_cpu_metrics_guard`).
- The `per_request` supervisor (`worker/supervisor/strategy_per_request.rs`) keeps one counter per worker. It resets
  only when a request starts. It kills on any `Leave` with counter ≥ hard limit, before or after the first
  request, and on the CPU alarm once a request has started. The limits are fixed when the worker is created.
  There is no startup limit, and `cpuTimeSoftLimitMs` is unused in this policy.
- Go's request arrives right after `create()`, so whatever is left of the boot lands in the visitor's budget.
  Whether that kills it depends on a race.
- The boot is mostly the runtime's own work, not hoard's shims or the import map from `9038cce`. Measured as
  metered CPU per worker with no request (`cpu_time_used` at shutdown, 6 workers each):

  | Entry module | CPU (ms) |
  |---|---|
  | empty `export default 1` | 8–10 |
  | bare `Deno.serve` | 10–11 |
  | prelude + `Deno.serve` | 9–12 |
  | hoard `hello` (prelude + runtime.js) | 10–12 |

- `counter`'s first request, which runs the KV fetch path, adds about 6–7 ms. Later requests add about 4 ms.
- In hoard, 8 of 60 cold `counter` calls failed (3/40 and 5/20 across two runs). `hello` never failed.

## Fix

- The main service (`js/main/index.ts`, `warmUp`) sends one no-op request to each new worker key before the real
  request. Concurrent callers share it.
- The request carries `x-hoard-warmup`, which visitors can't send because the main service strips `x-hoard-*`.
  `runtime.js` answers it with 204 before touching user code.
- The warm-up absorbs the boot. The visitor's request starts with a fresh counter.
- Startup bounds:
  - CPU: the same per-request hard limit. A top-level `while(true){}` dies in about 80 ms with 503
    `limit_exceeded` (new e2e check).
  - Wall: 2 s (`STARTUP_WALL_MS`), then 504 `startup_timeout`.
- Result: 0 of 90 cold `counter` calls failed, with no CPU kills in the log, and e2e passed 5 times in a row.
  The cost is one extra loopback round trip per new worker.

## Not done: separate startup CPU budget (Cloudflare-style)

- `FN_STARTUP_CPU_MS` can't be honoured with stock v1.80.0, because one hard limit covers the worker's whole life.
- The runtime's own boot is about 10 ms against a 10 ms default (default raised to 50 ms on 2026-12-02,
  decision-cpu-50ms.md). A slower or loaded host (arm64, CI) could
  still kill the warm-up, and so every request to that function. Top-level code heavier than the per-request
  limit always fails.
- Real fix options:
  - Patch `strategy_per_request.rs` to use a startup limit until the first `req_start` and stop counting pre-request
    `Leave`s. This means shipping our own edge-runtime build.
  - Or raise the default `cpuMsPerRequest` above the boot floor.
- Prototype for the measurements: `.tmp/coldstart/h/` (direct edge-runtime harness) and `.tmp/coldstart/repro.sh`
  (N fresh deploys against a hoard binary), in the fix worktree.
