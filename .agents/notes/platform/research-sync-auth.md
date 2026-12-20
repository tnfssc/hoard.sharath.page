---
name: platform-research-sync-auth
description: How the Go hoard server feeds TanStack DB live from Turso, org-scoped — trigger-fed change log, snapshot + SSE wire protocol, custom collection with txid confirmation; Turso Go driver findings.
---

# Live sync from Go + Turso into TanStack DB

> Built 2026-12-02 with changes to this sketch: scope from the session (no org in the path), one
> multiplexed stream per tab, rows re-read per change. Current behavior: `sync-feed.md`, `sync-client.md`.

Verified on 2026-12-01 (npm registry, Go module proxy, GitHub API, official docs, local smoke tests).
User decisions: store is **Turso** ("Taro" in the voice note), backend is **Go**, single binary; frontend is
a React SPA with TanStack DB; auth is written in Go (Better Auth is out).

## Recommendation

**Option (a): a custom TanStack DB collection fed by the Go server.** Turso is embedded in the Go process
(one file on a volume). SQLite triggers write every change into an org-tagged `changes` log. Go serves a
snapshot plus an SSE tail filtered by the session's org. Writes go through Go endpoints that return a txid
(the log seq); the client keeps the optimistic row until the feed passes that txid.

- (b) **Electric protocol:** Electric itself needs Postgres, so it's out. Emulating its HTTP shape protocol in
  Go to reuse `@tanstack/electric-db-collection` isn't worth it either. The protocol is Postgres-flavoured
  (`snapshot-end` carries `xmin/xmax/xip_list`, Postgres type schema, handle/cursor caching, subset queries),
  part of it is only in the OpenAPI spec, and we'd chase client releases. Borrow its ideas instead: offset,
  `up-to-date`, `must-refetch`, txids.
- (c) **Query collection + polling** (`@tanstack/query-db-collection` 1.5.3, `refetchInterval`): it works and
  ships in a day, but every poll refetches the whole list and edits lag by the poll interval. Keep it for
  low-traffic admin lists or as a stopgap. The query collection also has `utils.writeUpsert/writeDelete`,
  but writes pushed from outside get clobbered by the next refetch. The custom collection is cleaner.
- **Turso's own sync** (`NewTursoSyncDb` push/pull in Go, `@tursodatabase/sync[-wasm]` in JS) is rejected
  for clients. It replicates the whole database (no row or org filter), applies client statements with
  "last push wins", and the self-hosted `tursodb --sync-server` is a local dev tool with no auth. It might
  later serve as a server-side backup/replica path.

## Wire protocol sketch

All routes need a session or API token. The org comes from the path and is checked against membership,
never trusted from the client. Every row has `org_id`.

```
GET /api/o/{org}/sync/{table}                      -> snapshot
  200 {"offset": 1842, "rows": [ {...}, ... ]}       rows + max seq read in ONE read transaction

GET /api/o/{org}/sync/{table}/live?offset=1842     -> text/event-stream (Last-Event-ID also accepted)
  id: 1843
  event: change
  data: {"op":"insert|update|delete","key":"p_1","row":{...}}

  event: up-to-date            after each batch and as a ~15s heartbeat
  data: {"offset": 1850}       global committed max seq; also confirms txids whose changes this org can't see

  event: must-refetch          offset older than retained log, schema/epoch change, membership/role change
  data: {}                     client restarts with a snapshot (begin({snapshot:true}))

POST   /api/o/{org}/{table}         body row      -> 200 {"txid": 1851, "row": {...}}
PATCH  /api/o/{org}/{table}/{id}    body changes  -> 200 {"txid": 1852}
DELETE /api/o/{org}/{table}/{id}                  -> 200 {"txid": 1853}
  4xx {"error": ...} -> handler throws -> TanStack DB rolls back the optimistic state
```

Server (Go):
- `changes(seq INTEGER PRIMARY KEY AUTOINCREMENT, org_id, tbl, pk, op, row JSON, at)` plus an
  `(org_id, tbl, seq)` index. `AFTER INSERT/UPDATE/DELETE` triggers fill it with `json_object(...)` so every
  write path is caught. List columns explicitly so secrets never enter the log.
- `txid` = `max(seq)` read inside the write transaction, after the statement.
- **Writes must stay serialized** (one writer connection; don't use `BEGIN CONCURRENT` on synced tables).
  With concurrent writers, seq order ≠ commit order, and a tail reading `seq > offset` can skip a row that
  commits late. Single-writer SQLite makes `seq` a commit-ordered log for free.
- After each commit, wake the SSE handlers (a closed-and-replaced channel or `sync.Cond`). Each one re-runs
  `SELECT ... FROM changes WHERE org_id=? AND tbl=? AND seq>? ORDER BY seq LIMIT 1000`. No polling. Set
  `X-Accel-Buffering: no` for proxies.
- Retention: delete log rows older than N days. If `offset < min(seq)`, send `must-refetch`. On a member
  removal or role change, close that user's streams with `must-refetch`.
- Per-user visibility inside an org: add `user_id`/`visibility` to `changes` and to the filter.

Client (TS, `@tanstack/db` 1.0 RC):
- `createCollection({ id, getKey, sync: { sync({ begin, write, commit, markReady, reportError }) {...} },
  onInsert, onUpdate, onDelete })`. Load the snapshot with `begin({ snapshot: true })`, write all rows,
  `commit()`, `markReady()`, then apply one sync transaction per SSE change. The cleanup returns
  `() => abort()`.
- Keep `seen = max(change ids, up-to-date offsets)`. Each mutation handler calls the endpoint, then
  `await waitFor(seen >= txid)` (the same idea as Electric's `utils.awaitTxId`), so the optimistic row drops
  exactly when the synced row lands. Expose it as `collection.utils.awaitTxId` for custom actions.
- Large tables later: `syncMode: 'on-demand'` + `loadSubset` exist in the RC types. Start eager; it's fine
  for per-org data.
- Optional offline cache: `@tanstack/browser-db-sqlite-persistence`.

## Turso from Go (hands-on, `turso.tech/database/tursogo` v0.8.4, 2026-11-20)

- `sql.Open("turso", path)`, database/sql. Engine is the Turso Rust rewrite, MIT, pre-1.0 ("keep backups").
- Builds with `CGO_ENABLED=0` via purego, but the binary is **dynamically linked** (glibc interpreter,
  26 MB). It embeds `libturso_sync_sdk_kit.so` and extracts it at startup to `$TURSO_GO_CACHE_DIR` (default
  user cache dir), then dlopens it. A `musl` build tag exists.
- Docker runs: `distroless/static` fails (`exec: no such file`), `alpine` with the glibc build fails,
  `distroless/base` fails (`libgcc_s.so.1` missing), **`distroless/cc-debian13` works**. A read-only rootfs
  fails unless `TURSO_GO_CACHE_DIR` points at a writable path. The current Dockerfile
  (`CGO_ENABLED=0` + `distroless/static`) needs to move to `distroless/cc` + that env var.
- Verified in Go: triggers + `json_object` + AUTOINCREMENT change log work. Turso CDC also works
  (`PRAGMA capture_data_changes_conn('full')` → `turso_cdc`; decode with
  `bin_record_json_object(table_columns_json_array(table_name), after)`; skip COMMIT rows where
  `table_name` is NULL).
- Why triggers over CDC: CDC is "Early Preview", per-connection, rowid tables only, deletes need `before` mode
  to know the org, writes each change 3x, and it's Turso-only. Triggers use standard SQLite.
- Fallback if Turso pre-1.0 bites: `modernc.org/sqlite` v1.64.0 (pure Go, keeps the static image) reads the
  same file format. The trigger log design is identical, so it's a driver swap. `go-libsql` (cgo, embedded
  replicas) and `libsql-server` (last release 2025-02-14) aren't worth starting on.

Client side verified separately in TS (`.tmp/research-sync/smoke/`, Node 24, `@tanstack/db@1.0.0-rc.1.6`).
Two orgs against one server: optimistic insert shows at once, `tx.when('settled')` resolves after the synced
row arrives, each client sees only its org, restart reloads from the snapshot, missing org → 401. RC API
notes: `tx.isPersisted.promise` is gone (use `await tx.when('settled')`); use `begin({ snapshot: true })` for
full snapshots. Go smoke: `.tmp/research-sync/gosmoke/`.

## Landscape (2026-12-01)

TanStack DB core/react `1.0.0-rc.1.6` (2026-11-27). First-party collections: electric, powersync (+direct),
trailbase, rxdb, convex, supabase, query (1.5.3). None for Turso/libSQL, Zero, InstantDB, Jazz, LiveStore or
Triplit. Electric (`@core/sync-service` 1.8.1) and Zero need Postgres. PowerSync needs a
PG/Mongo/MySQL/MSSQL source plus bucket storage. TrailBase (v0.37.2, OSL-3.0) is SQLite but its own Rust
server.

## Auth (Go, own implementation): what carries over

- Session cookie on the platform domain. If shared across subdomains, every subdomain can read it, so
  tenant-hosted apps must live on a separate domain (see the shared-origin caveat in `apps/decisions.md`).
- Sync endpoints authorize per request **and** per stream: on a membership or role change, close the stream
  with `must-refetch`.
- Auth tables (users, orgs, members, sessions, hashed API tokens) sit in the same Turso file. Keep them out
  of `changes` triggers, or log only safe columns.

## Sources

- TanStack DB: https://tanstack.com/db/latest/docs/overview,
  https://tanstack.com/db/latest/docs/guides/collection-options-creator, https://github.com/TanStack/db
- Turso Go: https://docs.turso.tech/sdk/go/quickstart,
  https://github.com/tursodatabase/turso/tree/main/bindings/go
- Turso Sync: https://docs.turso.tech/sync/usage, https://docs.turso.tech/sync/local-sync-server
- Turso status, CDC, compat: https://github.com/tursodatabase/turso (README FAQ, `docs/manual.md` § CDC,
  `COMPAT.md`); libSQL notice: https://github.com/tursodatabase/libsql
- Electric HTTP API / auth: https://electric.ax/docs/api/http, https://electric.ax/docs/guides/auth
- PowerSync self-host: https://docs.powersync.com/self-hosting/getting-started
- TrailBase record APIs: https://trailbase.io/documentation/apis_record/
