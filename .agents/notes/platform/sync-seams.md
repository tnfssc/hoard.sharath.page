---
name: sync-seams
description: State 2026-12-02 of the live-sync groundwork — changes table + triggers, serialized writes returning txid, Store.Changed() notifier are built; the SSE feed and TanStack DB collections are NOT built (next agent).
---

# Sync groundwork (built) and what's left

**Status:** groundwork built 2026-12-02; feed not started. Design: `research-sync-auth.md`.
**Code:** `server/internal/db/migrations/0001_init.sql`, `server/internal/store/store.go`

## Built

- `changes(seq AUTOINCREMENT, org_id, tbl, op, row_id, row_json, at)` + index `(org_id, tbl, seq)`.
- Triggers on `orgs`, `members`, `invitations`, `api_keys`, `org_quotas`. `row_json` keys match the REST JSON
  (camelCase, unix ms), so one TS row type serves REST and sync. Secrets (password/key hashes) never logged;
  `members` rows lack user name/email (join client-side or extend the trigger with a subquery).
- `store.Write` holds one mutex for all writes → `seq` order = commit order. It returns
  `txid = MAX(seq)` read inside the transaction, and every mutating endpoint returns it.
- `Store.Changed()` returns a channel closed after each commit (close-and-replace), for SSE handlers to wait on.

## Not built (next agent)

- `GET /_hoard/api/v1/sync/{table}` snapshot + `/live?offset=` SSE (`change`, `up-to-date`, `must-refetch`),
  org from the principal; close streams with `must-refetch` on membership/role change.
- Change-log retention + `must-refetch` when offset < min(seq).
- `@tanstack/db` custom collection in `@hoard/sdk` with `awaitTxId`; swap `apps/*/src/lib/hoard.ts` queries for
  collections. Panels currently use TanStack Query + invalidation, so lists go stale until refetch (e.g. an
  admin's pending-invitation list after the invitee accepts).
- No triggers on `users`/`sessions` by design; the admin panel's user list stays on REST/polling unless a
  platform-scoped feed is added.
