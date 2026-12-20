---
name: db-drivers
description: Finding/decision 2026-12-02 — modernc.org/sqlite is the default driver (DB_DRIVER=sqlite, decision-sqlite-default.md), tursogo is DB_DRIVER=turso; both pass the full test suite; schema has no FOREIGN KEYs; image must be distroless/cc on a Debian builder.
---

# Database drivers

**Status:** coordinator guidance + agent findings 2026-12-02.
**Code:** `server/internal/db/db.go`, `server/internal/db/migrations/`, `Dockerfile`

- `db.Open(driver, url, dataDir)`: `sqlite` (default since 2026-12-02, `modernc.org/sqlite`, WAL, busy_timeout,
  `_txlock=immediate`) or `turso` (`turso.tech/database/tursogo` v0.8.4). Same SQL, same file format. Selected with
  `DB_DRIVER`. Only `file:` URLs; remote Turso isn't wired (see open questions).
- Both drivers run `internal/db` (migrations + triggers) and the full `internal/api` flow test. Verified with
  tursogo: triggers, `json_object`, `AUTOINCREMENT`, `AFTER UPDATE OF col`, `ON CONFLICT DO UPDATE`.
- **No FOREIGN KEY constraints.** Turso's FK support wasn't verified, so cascades are done in code (ban →
  delete sessions; member removal → clear active org). Add FKs once confirmed on both drivers.
- Migrations: embedded `migrations/NNNN_*.sql`, applied at startup in order, one transaction each, tracked in
  `schema_migrations`.
- tursogo extracts its engine `.so` at runtime into `TURSO_GO_CACHE_DIR`; hoard defaults it to
  `DATA_DIR/.cache/turso` so read-only roots work.

## Gotchas found

- `golang:*-alpine` builder → binary's ELF interpreter is musl → `exec /hoard: no such file or directory` on
  distroless/cc. Build on `golang:1.27.3-trixie`.
- The binary is dynamically linked (glibc loader) even with `CGO_ENABLED=0`, via purego. Cross-compiles to
  darwin/arm64 and linux/arm64 fine.
- Both drivers in one binary: 34 MB stripped; image 91 MB.
- purego must stay at v0.11 or later (pinned indirect). Older versions segfault the process whenever a Go
  thread exits in cgo builds once libturso is loaded (`db-shutdown-crash.md`).
