---
name: decision-sqlite-default
description: User decision 2026-12-02 — default DB driver is modernc sqlite (DB_DRIVER unset or sqlite); tursogo stays selectable as DB_DRIVER=turso and in the driver test matrix. Settles open-questions #49.
---

# Default DB driver: sqlite (modernc)

**Status:** decided by user 2026-12-02 (open-questions #49). Basis: research-convex.md section 6, db-drivers.md,
db-shutdown-crash.md.
**Code:** `server/cmd/hoard/main.go` (default), `server/internal/db/db.go` (`DriverSQLite`, `DriverTurso`)

## What

- `DB_DRIVER` unset or `sqlite`: modernc.org/sqlite (pure Go, WAL, busy_timeout).
- `DB_DRIVER=turso`: tursogo. Same file format, same SQL.
- Both drivers still run the matrix: `internal/db`, `internal/api`, `internal/apps`, `internal/connectors`,
  `cmd/hoard`.

## Why

tursogo is pre-1.0, dlopens a native `.so` at runtime, and had the purego shutdown crash. Hoard uses no
Turso-only feature. modernc keeps the static `CGO_ENABLED=0` build path.

## Consequences

- A deployment that never set `DB_DRIVER` now opens its existing file with modernc on restart. Same file format
  per db-drivers.md; not re-checked against a live tursogo-written file in this change. To keep tursogo, set
  `DB_DRIVER=turso`.
- The Docker image stays distroless/cc because edge-runtime needs glibc, not because of tursogo.
- Revisit turso when tursogo reaches 1.0 or Turso sync/MVCC becomes a feature hoard needs.
