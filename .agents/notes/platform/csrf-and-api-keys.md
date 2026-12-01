---
name: csrf-and-api-keys
description: Agent decision 2026-12-02 — CSRF via required X-Hoard-CSRF header plus Go CrossOriginProtection; hrd_ API keys are org-bound, hashed, act with the creator's current role and can't do session-only actions.
---

# CSRF and API keys

**Status:** agent decision 2026-12-02.
**Code:** `server/internal/api/server.go` (`withCSRF`, `withPrincipal`), `server/internal/auth/secret.go`

## CSRF

- Every unsafe request without `Authorization: Bearer` must carry `X-Hoard-CSRF` (any value; the SDK sends
  `1`). A cross-origin page can't add custom headers without a CORS preflight, and hoard grants none.
- `http.NewCrossOriginProtection()` (Go 1.25+) wraps the API too: rejects unsafe requests whose
  `Sec-Fetch-Site` isn't same-origin/none, or whose `Origin` host differs. This also covers sibling tenant
  subdomains (same-site but not same-origin) once apps get hostnames.
- Sign-in and sign-up need the header too (login CSRF).

## API keys

- Format `hrd_` + 43 base64url chars. Stored as SHA-256; shown once at creation; list shows a 10-char prefix.
- Bound to the org they were created in, acting with the **creator's current role** there. Creator leaves the
  org → key has no tenant. Creator banned → key refused.
- Session-only actions (keys can't): switch org, create org, create keys, accept invitations, any `/admin/*`.
- `last_used_at` updates at most once a minute; its trigger ignores that column so the sync log doesn't churn.
- Members create keys; members revoke their own, org admins revoke any.

## Why

Simple and stateless (no token store for CSRF). Keys with the creator's role keep one permission model; the
session-only list stops a leaked key from minting more keys or escalating to platform admin.
