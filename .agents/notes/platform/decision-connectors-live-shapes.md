---
name: decision-connectors-live-shapes
description: Agent decision 2026-12-02 — connections feed the org-wide change log as pointers (owner id only) and sync through the `connections` shape; why that doesn't leak owner connections, and what members' streams skip.
---

# Connector tables on the change log

**Status:** agent decision 2026-12-02, built. Supersedes the "Not in sync" line of `connectors-secret-at-rest.md`.
**Code:** `server/internal/db/migrations/0007_connectors_live.sql`, `server/internal/livesync/shapes_connectors.go`
(+ test), `apps/console/src/lib/hoard.ts`.

- The earlier reason to keep connectors off the log ("owner connections are private and the log is org-wide")
  stopped holding once the feed re-reads rows through each shape's loader (`decision-sync-row-pointers.md`):
  the log row is only a pointer, so visibility lives in the loader.
- Triggers log `row_json = {ownerId}` for `connections` (the `oauth_clients` shape and its table went with the
  OAuth broker, migration 0010). Never a
  secret column. `last_used_at` isn't in the update trigger's column list (touched up to once a minute per
  connection on calls).
- `connections` loader = REST `GET /connectors/connections`: org connections + the caller's own; admins see
  every member's. Rows add `ownerName`/`ownerEmail` (users join) for the admin list.
- Routing: admins `Own` every key; members `Skip` changes to other members' owner connections (decided from
  `ownerId`), so those ids never reach a member's stream, not even as deletes. `Refresh` would have been
  wrong here: the stream's `sent` map resets on reconnect, so deletes of snapshot rows would be lost.
- A role change already restarts the shape (`must-refetch scope`), which covers admin ↔ member visibility.
- Connector writes now return `txid`, so the console's optimistic deletes and request/response creates settle
  on the feed like every other collection.
