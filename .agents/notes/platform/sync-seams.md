---
name: sync-seams
description: State 2026-12-02 of live sync — changes log + triggers, single-writer txids, the scoped SSE feed (livesync), @hoard/sync collections and live panels are built; what is still open.
---

# Live sync: what's built, what's left

**Status:** built 2026-12-02. Design: `research-sync-auth.md`. Protocol: `sync-feed.md`. Client: `sync-client.md`.
**Code:** `server/internal/db/migrations/{0001_init,0003_sync_feed}.sql`, `server/internal/store/store.go`,
`server/internal/livesync/`, `server/internal/api/handlers_sync.go`, `packages/sync/`, `apps/*/src/lib/{hoard,live}.ts`

## Built

- `changes(seq AUTOINCREMENT, org_id, tbl, op, row_id, row_json, at)` + index `(org_id, tbl, seq)`. Triggers on
  `orgs`, `members`, `invitations`, `api_keys`, `org_quotas` (0001) and `users` (`org_id = ''`), `org_usage`
  (storage/apps only) (0002). `members_del` logs the old row since 0002. Secrets never logged.
- `store.Write` serializes writes → `seq` order = commit order; returns `txid = MAX(seq)`; every mutating
  endpoint returns it (admin user PATCH too, since 0002). `Store.Changed()` wakes streams after each commit.
- Feed: `GET /sync/{shape}` snapshot, `GET /sync?live=1&s=...` multiplexed SSE. 15 shapes (connectors: `connections`, `oauth_clients`, see `decision-connectors-live-shapes.md`; data plane: `apps`, `deployments`, `usage_daily`, `admin_apps` in
  `livesync/shapes_apps.go`, see `apps-console.md`). Retention +
  `must-refetch`. Go tests: scope isolation, ordering race, heartbeat, compaction, mux, admin shapes.
- `@hoard/sync`: custom TanStack DB collection per shape, one stream per client, txid-confirmed mutations,
  `PrincipalScope`. Vitest with a fake EventSource.
- Panels: every list is a `useLiveQuery`; stale-invites bug fixed (verified in two browsers 2026-12-02).

## Not built / open

- Admin overview stats are still a REST query (not a list).
- Per-user visibility inside an org (row-level rules beyond org/role) would need a filter in the shape loader.
- Offline persistence (`@tanstack/browser-db-sqlite-persistence`) not wired.
