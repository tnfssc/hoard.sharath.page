---
name: apps-decisions
description: User decisions (2026-12-01) on hoard apps scope — hosted bundles first, per-app KV, public-only network, shared origin.
---

# Decisions (user, 2026-12-01)

- **Mode:** hosted bundles on hoard first (zip/tar.gz upload, served under `/t/<tenant>/a/<id>/`). A local
  live-dir mode can reuse the same runtime later.
- **Storage:** each app gets a small KV, scoped per app by the runtime and deleted with the app.
- **Network:** functions reach the public internet only; loopback, private ranges and metadata IPs blocked.
- **Origin:** all apps share hoard's origin for now. Fine while apps are the user's own; revisit (per-app
  subdomain) before untrusted tenants host apps.

The rest of `proposed-design.md` was taken as the plan. Implementation delegated to Haiku 5.5 subagents at
the user's request.

## Later the same day

- **Updates:** allowed. The tenant JWT proves ownership: replace whole bundle (`PUT /t/<tenant>/apps/<id>`, same
  URL, KV kept) or one file (`PUT|DELETE /t/<tenant>/apps/<id>/files/<path>`). The user briefly dropped
  updates, then brought them back on realising auth already exists.
- **TTL:** apps follow the same tenant TTL rules as files; `?ttl=` on an update re-extends, capped at max.
- **Security:** out of scope for now. The user considered HttpOnly-cookie helpers for secrets, then dropped it:
  shared origin means nothing in the browser is private anyway. No cookie utilities.
- **Skill first:** the `skills/hoard-app` skill is the most important deliverable — a dedicated section on
  writing/formatting apps, plus `validate.mjs` so agents validate (and pack) a bundle before uploading instead
  of iterating against server errors.
