---
name: decision-go-core-dogfood-panels
description: User decisions 2026-12-01 night — single Go binary for the performance path; admin/client panels are React SPAs shipped as dogfooded system apps talking only to the core API.
---

# Go core, panels as system apps

User, in a series of voice notes on 2026-12-01 late night:

1. Ship as a **single binary**; Docker only wraps it.
2. **"Golang where you can"**, then refined: performance-heavy parts in Go; low-traffic parts (admin panel and
   its server logic) need not be Go.
3. **Dogfood:** the admin panel should be built with the platform itself.

Resulting shape:

- **Go core** (one CGO-free binary if possible): host routing, static serving, function runtime supervision +
  metering, sync feed for TanStack DB, auth/sessions, Access gateway, orgs/members/API keys, storage and
  quotas, core HTTP API under `/_hoard/api/v1`.
- **Panels** (admin, client console): React SPAs (TanStack Router + TanStack DB + shadcn), packaged as
  **system apps** in the tenant-app shape (static + optional `api/` functions), embedded in the binary and
  served through the same app path. They may only use the core API, like any tenant app, so they can move
  onto the app runtime unchanged.
- Better Auth and TanStack Start SSR are out (no Node server in the binary). Auth is written in Go.

Sync design carried over from `research-sync-auth.md`: SQLite triggers → org-tagged `changes` table →
org-scoped SSE feed (org from session) → custom TanStack DB collection; writes via HTTP returning a txid.
