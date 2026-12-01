---
name: quotas
description: Agent decision 2026-12-02 — per-org quotas as nullable overrides over env defaults (Cloudflare-free-plan-like), usage counters as placeholders the data plane will fill, CheckAdd helper for enforcement.
---

# Quotas

**Status:** agent decision 2026-12-02.
**Code:** `server/internal/quota`, `server/internal/store/quotas.go`, `apps/admin/src/routes/orgs.tsx`

- Four limits: storage bytes, max apps, function requests/day, CPU ms/request.
- `org_quotas` columns are **nullable overrides**; NULL = platform default from env
  (`DEFAULT_QUOTA_*`). Changing an env default reaches every org without an override.
- Built-in defaults: 1 GiB, 10 apps, 100,000 requests/day, 10 ms CPU (the last two match Cloudflare Workers'
  free plan, per the brief's "as aggressive as Cloudflare's free plan").
- `org_usage` holds counters (storage bytes, apps, requests today) that stay 0 until the data plane exists.
  Enforcement helper `quota.CheckAdd(usage, limits, resource, n)` returns `*ExceededError` → API code
  `quota_exceeded`. Nothing calls it yet.
- Admin UI edits overrides per field; empty = default; storage entered in MiB.

Open: how usage is metered (per-request counters vs. periodic rollups) belongs to the runtime/metering work.
