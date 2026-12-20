---
name: sync-feed
description: How the Go live sync feed (server/internal/livesync) works — shapes, scope checks, stream loop ordering, must-refetch triggers, and how to add a data-plane shape in one line.
---

# Live sync feed (Go)

**Status:** built 2026-12-02. Wire reference: `docs/core-api.md#live-sync`.
**Code:** `server/internal/livesync/{shape,shapes_core,stream,feed,log}.go`, `server/internal/api/handlers_sync.go`

## Model

- A **shape** = name + `Kind` (org, org-admin, user, platform) + the `changes.tbl` values it depends on +
  a `Loader(ctx, q, scope, keys)` that returns visible rows (all when `keys == nil`).
- The log is read as **row pointers** (`decision-sync-row-pointers.md`): each change routes to a key, the
  loader re-reads it with the caller's scope, and the stream sends the row (upsert) or a delete.
- `Route` decides relevance: `Own` (send a delete if gone), `Refresh` (send if visible; delete only keys this
  stream sent, so other orgs' ids never leak), `Skip`. Default: `(row_id, Own)`; org shapes also filter the
  log by `org_id` in SQL.

## Ordering (tested in `api/sync_test.go` `ordering`)

- Snapshot: read `MAX(seq)` first, then rows. Writes in between are in the rows and replayed; replays are
  idempotent upserts.
- Stream loop: take `Store.Changed()` **before** reading the log, read `(offset, head]`, send, wait. A commit
  after the take closes the channel, so nothing is missed. No DB polling; heartbeat (15 s) re-reads head.
- `compacted_through` is read **after** the changes: if retention deleted past `offset` first, it shows.

## Scope changes

On every wake and heartbeat the stream re-resolves the principal from the request's cookie/bearer
(`api.Server.resolve`, read-only: no cookie renewal, no key touch) and compares each shape's scope token
(`user`, or `user:org:role`). Mismatch, sign-out, ban, revoked key → `must-refetch {reason: scope}` for that
shape. Clients pass the snapshot's `scope` token back, so a snapshot from org A never continues on org B.

## Adding a shape

```go
core.Sync().Register(livesync.OrgSQL("apps", "apps", "id",
    `SELECT id, json_object('id', id, 'name', name, 'createdAt', created_at) FROM apps WHERE org_id = ? AND %s ORDER BY name`))
```

Needs a trigger on the table that logs `org_id` and `row_id = id` (rows can be `NULL`; only routing uses
them). Booleans from `json_object` are 0/1. For computed fields write a `Shape` with a Go loader (see
`shapes_core.go`). Client: `sync.collection<App>({ shape: "apps", getKey: (a) => a.id, ... })`.

## Costs to know

- Each wake costs every open stream ~3 queries (principal recheck) plus one log read per shape. Fine for a
  control plane; coalesce wakes if write rates grow.
- `org_usage.fn_requests_today` and `api_keys.last_used_at` are not logged (they churn per request), so those
  fields refresh only with another change to the row or a new snapshot. Live per-day usage comes from
  `usage_daily`, logged through a throttled `published_at` bump (`decision-live-usage-throttle.md`).
