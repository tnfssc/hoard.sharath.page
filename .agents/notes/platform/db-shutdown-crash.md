---
name: db-shutdown-crash
description: Verified 2026-12-02 — the "turso segfault on shutdown" was purego < v0.11 crashing whenever a Go thread exits in a cgo build with libturso loaded (edge-runtime exit retires its locked thread); fixed by purego v0.11.3, ordered shutdown added; recommend sqlite as default.
---

# Segfault on shutdown with DB_DRIVER=turso

**Status:** root cause found and fixed 2026-12-02.
**Code:** `server/go.mod` (purego), `server/cmd/hoard/main.go` (`run`), `server/internal/dataplane/dataplane.go`,
`server/internal/livesync/feed.go` (`Feed.Close`), `server/internal/edge/sandbox_linux.go` (`launch`).

## Root cause

Not `db.Close()` and not goroutines racing the database. The core showed the crashing thread in
`runtime.mexit`: a Go thread being torn down, returning into a garbage address. That happens when a goroutine
ends while locked with `runtime.LockOSThread`. `edge.launch` does this on purpose: the Landlock-restricted
thread is retired whenever edge-runtime exits, which includes `Runtime.Close` at shutdown.

With `github.com/ebitengine/purego` v0.9.1 (pulled in by tursogo v0.8.4), once libturso is `dlopen`ed, any Go
thread exit crashes the process. That includes threads that never called turso. It reproduces in a 30-line
program. Bisected: v0.10.2 crashes, v0.11.0 and later don't.

- Only cgo builds crash (`go build` default, so e2e scripts and `go test`). `CGO_ENABLED=0` (the Dockerfile)
  goes through purego's fakecgo and did not crash in the repro. Shipped images were probably not affected.
- `DB_DRIVER=sqlite` never loads libturso, so it was clean.
- This was not only a shutdown bug. Any edge-runtime exit while serving (crash, or the health probe killing
  it) would segfault a cgo-built hoard.

## Fix

- Pin purego v0.11.3 as an indirect requirement. tursogo still asks for v0.9.1, but MVS picks the newer one.
  Don't let `go mod tidy` or a tursogo bump drop it below v0.11.
- Ordered shutdown in `run`: `srv.Shutdown`, which also ends live sync streams through `RegisterOnShutdown`
  (otherwise an open console tab holds Shutdown for the full 10 s). Then cancel background work and wait for
  it (janitor, sync compaction, access sweeper, metering, egress proxy). Then `dp.Close` (edge-runtime, proxy,
  final usage flush). `db.Close` comes last. A listener failure goes through the same path.
- Durability: tursogo leaves `hoard.db-wal` un-checkpointed on close. A restart replays it. Write, SIGTERM,
  restart and read back all checked on both drivers, so no checkpoint workaround is needed.

## Regression checks

- `internal/db` `TestThreadExitAfterTurso` re-runs itself as a child, retires locked threads after loading
  turso, and fails on a crash. Verified it fails on purego v0.9.1.
- `cmd/hoard` `TestRunShutdownKeepsWrites`, on both drivers: sign up, hold a live stream, cancel, require
  exit within 5 s with nil error, restart, sign in.
- Each `scripts/e2e-*.sh` ends with SIGTERM and asserts exit 0. With old purego it fails with status 139.

## Recommendation

Done 2026-12-02: `sqlite` (modernc) is the default and `turso` is opt-in until tursogo reaches 1.0 (decision-sqlite-default.md). The crash came from
tursogo's dependency stack, not the engine, but turso has other costs. It extracts a native `.so` at runtime.
It depends on an old purego. Every `database/sql` connection opens its own `TursoDatabase` on the same file.
It is pre-1.0 (v0.8.4 is the latest stable). modernc passes the same suite with none of these. See
open-questions #45.
