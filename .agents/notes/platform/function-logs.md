---
name: function-logs
description: Built and verified 2026-12-02 — how function logs work end to end: capture via edge-runtime Log events with a request-id tag, request records from the gateway, fnlogs buffer/flush/ring, SSE tail, CLI and console; plus what was tried and dropped (AsyncLocalStorage).
---

# Function logs as built

**Status:** built 2026-12-02, verified by `scripts/e2e-logs.sh` (15 checks, real edge-runtime) and a browser
pass over the Logs tab. Decisions: `decision-function-logs-opt-in.md`. User docs: `docs/logs.md`,
`docs/core-api.md#function-logs`.

**Code:** `server/internal/fnlogs/`, `server/internal/edge/js/{user/prelude.js,user/runtime.js,events/index.ts,main/index.ts,scrub.js}`,
`server/internal/gateway/gateway.go` (`serveFunction`, `onEvent`), `server/internal/cli/cmd_logs.go`,
`apps/console/src/{components/apps/logs-panel.tsx,routes/app/apps.$appId_.logs.tsx,lib/logs.ts}`,
`packages/sdk/src/logs.ts`, migration `0008_fn_logs.sql`.

## Path of a console line

1. Gateway (logs on for the app): new request id (16 hex) → `X-Hoard-Request-Id` to the main service, which sets
   `hoard-request-id` on the request the function sees (visitor-sent values are replaced). Visitor gets
   `Hoard-Request-Id` back.
2. `runtime.js` sets `current.rid` for the request; `prelude.js` wraps `console.{log,info,debug,warn,error,trace,dir}`
   and prefixes lines with `\x1ehoard:<rid>\x1e`, capping 100 lines per request (one "dropped" notice at the end).
3. edge-runtime sends every user-worker console write to the event worker as a `Log` event
   (`{msg, level: Debug|Info|Warning|Error}`, metadata with our otel attrs `hoard.app/org/deploy`). Verified it
   arrives before a CPU-limit kill, so the last lines before a `while(true)` are kept.
4. Event worker strips tag, ANSI (also `NO_COLOR=1` on the runtime) and shim stack frames, then runs the shared
   path scrubber (`js/scrub.js`, the same one the main service and shim use for errors;
   `fix-function-import-sandbox.md`): the line's own deployment (VFS form, from `hoard.app`/`hoard.deploy`)
   becomes relative, any other path becomes `(server path)`. Posts batches every 250 ms to
   `http://hoard.internal/events`.
5. `fnlogs.Console` drops lines of apps with logs off (lookup = `apps.SiteByID`, cached, invalidated on toggle),
   re-caps (100 + 5 slack per request id; per app per minute for lines without one), cuts to 4 KB.
6. Request records come from the gateway after `edge.Serve` (and on the 429 quota path); `x-hoard-error` /
   `x-hoard-error-message` headers from the main service or `runtime.js` give outcome and message.

## Storage and tail

- In-memory buffer, ids assigned at record time (seeded from `MAX(id)`), fanned out to tails immediately,
  flushed every 1 s via `store.WriteQuiet` (serialized writer, no sync-feed wake). Prune every minute: newest
  `KeepPerApp` (10k) per recently written app, `MaxAge` (3 d) globally, rows of deleted apps.
- Tail: subscribe, flush, read backlog, send, then live; dedupe by id. Heartbeat 15 s also re-resolves the
  principal (`api.Server.Resolve`) and the app; mismatch → `event: end`.

## Gotchas found

- `node:async_hooks` in the prelude broke every function: importing any `node:` module makes edge-runtime fetch
  `@types/node` from npm at boot, which the egress proxy refuses (same as `finding-function-imports.md`). With
  `--policy per_request` a worker serves one request at a time (e2e: 4 parallel requests keep their own lines),
  so a plain variable is enough.
- A throw at module top level is not a boot error: the worker is created, then dies with `event loop error:` on
  the first request. The main service maps that to `exception`; `boot_error` is left for parse/link failures.
- A CPU-limit kill also emits `UncaughtException: "event loop error: Uncaught null"`; ignored (the request record
  says `limit_exceeded`).
- CPU per request is unknown (lands when the isolate ends, `dataplane-metering.md`), so records carry wall time only.
