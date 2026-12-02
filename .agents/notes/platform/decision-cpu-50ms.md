---
name: decision-cpu-50ms
description: User decision 2026-12-02 — default function CPU per request is 50 ms (was 10 ms); 10 ms stays a per-org override. Says where the default lives, how existing orgs move, and what the e2e CPU-kill tests prove.
---

# Default CPU per request: 50 ms

**Status:** decided by user 2026-12-02 (open-questions #71). Basis: research-convex.md, "CPU default recommendation".
**Code:** `server/internal/quota/quota.go` (`BuiltinDefaults`), `server/internal/config/config.go`
(`DEFAULT_QUOTA_CPU_MS_PER_REQUEST`), `server/internal/db/migrations/0009_cpu_default_50ms.sql`

## What

- Platform default is 50 ms CPU per function request. Env `DEFAULT_QUOTA_CPU_MS_PER_REQUEST` defaults to 50.
- `org_quotas.cpu_ms_per_request` has no column default. NULL means "use the platform default", so new orgs get
  50 with no DDL.
- Migration 0009 moves rows holding exactly 10 to 50. It can't tell an old default from an admin override set to
  10 on purpose, so both move. The admin can set 10 again.
- Admins can still set 10 ms per org. The admin form and console read the server value; no default is hardcoded there.

## Why

At 10 ms, edge-runtime's worker boot (8–12 ms CPU, no separate startup limit) uses up the request budget. On a slow
host the warm-up fails and every request to that function dies. 50 ms leaves headroom and matches Netlify Edge and
Fastly. Cloudflare's 10 ms is no longer the default, though orgs can still pick it.

## Consequences

- Hard limit is 50 ms and soft limit 37 ms (`gateway.go`, `hard*3/4`).
- Runaway loops are now killed after 50 ms of CPU, not 10 ms. `scripts/e2e-dataplane.sh` and `scripts/e2e-logs.sh`
  still assert the kill with a 5xx and a wall-time bound, so the limit is still proven. `quota_test.go` asserts the
  default is 50 and an override of 10 wins.
- The separate startup budget is still not built (`fix-cold-start-cpu.md`). Revisit it then; the per-request
  default can drop back once startup has its own limit.
