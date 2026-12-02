---
name: auth-sessions
description: Agent decision 2026-12-02 — how Go auth works: argon2id passwords, DB sessions keyed by SHA-256 of a random token, host-only __Host- cookie, sliding expiry, no server secret, first user / ADMIN_EMAILS are platform admins.
---

# Auth and sessions (Go)

**Status:** agent decision 2026-12-02 (Better Auth dropped by the user's Go pivot).
**Code:** `server/internal/auth`, `server/internal/api/{server.go,handlers_auth.go}`, `server/internal/store/sessions.go`

## What

- **Passwords:** argon2id, m=19 MiB, t=2, p=1 (OWASP baseline; fits a 512 MB VPS), PHC string. 8–256 chars.
  Unknown emails burn a dummy verification so timing doesn't reveal accounts.
- **Sessions:** 32 random bytes in the cookie; `sessions.id` = SHA-256 hex of it. TTL `SESSION_TTL` (720h),
  renewed when under half remains. Cookie `hoard_session`, or `__Host-hoard_session` when `BASE_URL` is https
  (Secure, Path=/, no Domain → tenant subdomains can't read or overwrite it). HttpOnly, SameSite=Lax.
- **Active org** lives on the session row and is re-checked against `members` on every request; removal from an
  org clears it on all the user's sessions.
- **No server secret for sessions.** Tokens and API keys have 256 bits of entropy, so a plain hash suffices
  and secret rotation can't log everyone out. Signed things (Access state cookies and JWTs) use `HOARD_SECRET`
  (`server-secret-and-proxies.md`).
- **Sign-out and bans also revoke app sessions** (Access) through `api.Server.OnRevokeUser`, in the same write.
- **Platform admins:** the first account (counted inside the serialized write) plus `ADMIN_EMAILS`. Env admins
  are effective admins regardless of the DB flag and can't be demoted in the UI. Admins can't ban or demote
  themselves. Ban deletes all sessions; API keys of banned users stop working.
- **Sign-up:** `SIGNUP_MODE=open` (default) or `invite` (first account always allowed). No email verification
  (open-questions #72). Mail is optional: with `SMTP_URL` set, password reset works (`email-smtp.md`); a reset
  signs out every session and app session.
- **Rate limit:** in-memory fixed window, 10/min per IP for sign-up and per IP+email for sign-in.

## Why

Self-host first: nothing external to configure, one binary. Server-side sessions (not JWTs) so bans, removals
and sign-out take effect immediately.
