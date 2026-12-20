---
name: dataplane-metering
description: Agent decision 2026-12-02 — usage_daily columns and their meaning, where each counter comes from, in-memory accumulation with 5 s flush, and the daily function request quota (429).
---

# Metering and request quota

**Status:** agent decision 2026-12-02, built in `server/internal/metering` and the gateway.

`usage_daily (org_id, app_id, day UTC, requests, static_requests, wall_ms, cpu_ms, egress_bytes, subrequests)`:

| Column | Meaning | Source |
|---|---|---|
| `requests` | function invocations (what `fn_requests_per_day` limits) | gateway |
| `static_requests` | static file hits | gateway |
| `wall_ms` | function time | measured in Go |
| `cpu_ms` | CPU time | edge-runtime event worker |
| `egress_bytes` | response bytes to visitors (static + functions) + bytes moved by subrequests | gateway + egress proxy + connector proxy |
| `subrequests` | outbound requests, incl. connector calls that reached the upstream | egress proxy + connector proxy |

- **CPU:** `Shutdown`, `UncaughtException` and `BootFailure` events carry cumulative `cpu_time_used` per worker.
  - The event worker reports only the growth per `execution_id`, batched each second to
    `http://hoard.internal/events`.
  - CPU lands when a worker ends (killed, idle-evicted after 60 s, or at its 5 min lifetime), not per request.
- Counters accumulate in memory and flush every 5 s, on shutdown and before usage reads, so a crash loses ≤ 5 s.
  Flushes also announce changed rows to the live feed at most once a minute per row
  (`decision-live-usage-throttle.md`).
  This assumes one hoard process per data dir.
- **Daily quota:**
  - The per-org count for today is seeded from `usage_daily` on first use, then kept in memory.
  - Over the limit: 429 `quota_exceeded` with `Retry-After` to 00:00 UTC.
  - Static files never count.
  - Org limits are cached 5 s, so admin quota changes apply within 5 s.
- `org_usage.fn_requests_today` is refreshed on flush; it goes stale overnight until the next request.
  `org_usage.storage_bytes` and `apps` are maintained by the apps service.
- API: `GET /usage/daily?days=30[&appId=]`, `GET /apps/{id}/usage`.
