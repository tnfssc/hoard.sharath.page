---
name: decision-live-usage-throttle
description: Agent decision 2026-12-02 — usage_daily is live on the sync feed through a throttled published_at bump (leading edge, then at most once a minute per app/day), not a trigger on every metering flush.
---

# Live usage: throttled publish, not per-flush logging

**Status:** agent decision 2026-12-02 (open-questions #45). Built in `server/internal/metering/metering.go`
(`Meter.PublishEvery`, `Flush`), `server/internal/db/migrations/0006_usage_live.sql`,
`server/internal/livesync/shapes_apps.go`.

## Problem

`usage_daily` is upserted on every metering flush (every 5 s under traffic). A plain trigger would log one change
row per active app per flush: ~17k rows per app per day. That fills the 100k-row retention window
(`decision-sync-retention.md`) within hours on a busy instance, pushing every reconnecting client into
`must-refetch`. Wake-ups themselves are not the cost: every `store.Write` already wakes all streams, logged or not.

## Decision

- Counters still land every flush (quota and crash safety unchanged).
- `usage_daily.published_at` is the only logged column (`usage_daily_pub` trigger, row id `<appId>/<day>`).
- `Flush` bumps it for rows changed since their last publish, if that publish is ≥ `PublishEvery` (60 s) old:
  the first change after a quiet minute shows within one flush (≤ 5 s); steady traffic shows once a minute
  (trailing edge on the next flush after the gap, even without new traffic).
- Cost: ≤ 1440 log rows per active app per day.
- Shapes: `usage_daily` (org, last 31 UTC days), plus `today` on `apps` / `admin_apps` rows, refreshed by routing
  `usage_daily` changes to the app key (`Refresh`).
- The console's "Function requests today" sums today's `usage_daily` rows instead of the unlogged
  `org_usage.fn_requests_today`.

## Rejected

- Trigger on every upsert: log flood above.
- Refresh on a timer from REST: one more polling path; the feed already has the rows.
- SQLite `UPDATE OF day` with `SET day = day` to fire a trigger without a new column: relies on a subtle trigger
  rule on two drivers; an explicit column is clearer.
