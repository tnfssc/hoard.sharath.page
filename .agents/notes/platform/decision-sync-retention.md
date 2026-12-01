---
name: decision-sync-retention
description: Agent decision 2026-12-02 — change-log retention is 7 days or 100k changes, aged by hourly checkpoints of the log head (changes.at is the row's time, not the commit time).
---

# Change-log retention

**Agent decision, 2026-12-02** (open question 22). **Code:** `server/internal/livesync/log.go` (`Compact`),
`Feed.Run` started from `main.go`.

- Hourly, `Compact` records `(now, head)` in `sync_checkpoints`, then deletes changes up to the newer of: the
  newest checkpoint older than 7 days, and `head - 100_000`. The newest change always stays (head never moves
  back). `sync_state.compacted_through` records the cut.
- Why checkpoints: `changes.at` comes from the row (`members_upd` writes the member's `created_at`), so it
  can't date a change. Checkpoints are durable across restarts.
- Clients with `offset < compacted_through` (or `> head`, e.g. a reset database) get `must-refetch` and
  reload snapshots: cheap for control-plane data. Retention isn't configurable by env yet.
