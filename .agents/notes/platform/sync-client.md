---
name: sync-client
description: How @hoard/sync turns shapes into TanStack DB collections (snapshot, shared stream, txid confirmation, PrincipalScope) and the panel rules for optimistic vs request/response mutations.
---

# @hoard/sync and the live panels

**Status:** built 2026-12-02 on `@tanstack/db` / `@tanstack/react-db` `1.0.0-rc.1.6` (pinned exactly; both
must resolve to one `@tanstack/db` copy).
**Code:** `packages/sync/src/{collection,mux,principal,txid,react}.ts`, `apps/console/src/lib/{hoard,live}.ts`,
`apps/admin/src/lib/{hoard,live}.ts`

## Collection lifecycle

1. `GET /sync/{shape}` → `begin({snapshot: true})`, insert rows, `commit()`, `markReady()`.
2. Join the client's one SSE stream (`StreamMux`). `change` events buffer; `up-to-date` applies them as one
   sync transaction (`rowUpdateMode: "full"`, insert vs update chosen from a known-key set) and advances the
   txid tracker.
3. `must-refetch` → new snapshot replaces every row, then rejoin. Closed stream → backoff reconnect from the
   last offset; after 3 failures every feed reloads its snapshot (that surfaces 401s).
4. 401/403/404 before ready → `fail()`; after ready → rows cleared + `reportError`. `409 no_active_org` →
   ready and empty (an org switch brings new collections).

## Mutations

Handlers call the core API and return `{txid}` (or an array). The wrapper awaits `utils.awaitTxId(max)`; the
txid resolves right after the sync `commit()` (not its receipt, which waits for the optimistic tx: deadlock).
Panel rule: optimistic where the client knows the result (role change, remove member, revoke invite/key,
ban/admin toggle, quota edit). Request/response where the server creates a secret (invite link, API key) or
the caller loses access (leaving an org → full reload).

## Principal changes

`PrincipalScope` (port of zevium's principal-cache) owns one set of collections per `user:org`. Panels call
`followPrincipal(me)` after sign-in/out, org create/switch (`principalChanged`) and whenever `me` refetches
(layout effect). A different key aborts the old client's stream, swaps in fresh collections (unique ids) and
cleans the old ones up a tick later (`cleanup({dependents: true})`). `onMustRefetch(reason "scope")`
invalidates `me`, so role-gated UI follows a promotion without reload; `useActiveMembership()` (console)
reads the live role from `my_orgs`.
