---
name: decision-sync-row-pointers
description: Agent decision 2026-12-02 — the sync feed treats the changes log as row pointers and re-reads each row through the shape's scoped loader, instead of shipping the trigger's row_json.
---

# Changes are pointers; rows come from the shape loader

**Agent decision, 2026-12-02** (open question 20).

The feed routes each logged change to a key and re-reads that row with the shape's SQL and the caller's
scope; it sends the current row or a delete. `row_json` is only used for routing (e.g. `members.userId`).

Why:

- One query per shape defines visibility for snapshot and stream alike: pending-only invitations (accept or
  revoke becomes a delete, which fixed the stale-invites bug), unrevoked keys, members joined with user
  name/email, computed fields (`url`, `limits`, `adminViaEnv`) identical to REST.
- Triggers stay dumb and can't leak more than the loader would show.
- Replays and overlaps (snapshot vs stream, reconnect) are idempotent upserts.

Cost: one keyed query per batch per stream (keys deduped). The row sent can be newer than the change being
processed; that is fine because later changes resend it and txid confirmation only needs "at least".
