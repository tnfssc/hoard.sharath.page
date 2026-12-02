---
name: email-smtp
description: User decision 2026-12-02 — optional SMTP (SMTP_URL, MAIL_FROM) for password reset and invite emails; what works without mail, transport rules, token handling and the admin fallback.
---

# Optional SMTP email

**Status:** decided by user 2026-12-02 (open-questions #15). Defaults taken on the way are open-questions #72–#76.
**Code:** `server/internal/config/mail.go`, `server/internal/mail/` (`mail.go` sender, `templates.go`, `mailtest/` fake relay), `server/internal/api/handlers_password.go`, `mailInvite` in `server/internal/api/handlers_org.go`, `server/internal/store/password_resets.go`, migration `0009_password_resets.sql`.

## Decision

- Email is optional. Hoard must run with no mail configured (self-host first).
- Without SMTP: no "Forgot password" link, invites show the link only, and platform admins can issue a reset link
  to hand over themselves (admin users list).
- With SMTP: password reset emails, invite emails, and the same admin action can email the link.
- No email verification (#72).

## Configuration

| Variable   | Meaning                                                                                                   |
| ---------- | --------------------------------------------------------------------------------------------------------- |
| `SMTP_URL` | `smtp://[user:pass@]host[:587]` (STARTTLS) or `smtps://[user:pass@]host[:465]` (implicit TLS)              |
| `MAIL_FROM` | `addr@example.com` or `Name <addr@example.com>`                                                          |

Both or neither. Validated at startup; the error names the variable. Percent-encode special characters in the password.
`GET /config` returns `mailEnabled`, which the console and admin panels read.

## Transport

- Go `net/smtp` from the standard library. No new dependency. One message gets 30 s end to end.
- `smtps://`: TLS from the first byte, certificate verified against the host name.
- `smtp://`: STARTTLS is used when offered and required for any host that is not loopback. Loopback relays
  (Mailpit, a local MTA) may stay plain.
- AUTH uses `net/smtp`'s PlainAuth, which refuses unencrypted non-loopback connections.

## Password reset

- `POST /auth/password/forgot {email}` returns `{ok: true}` for every well-formed address. Unknown and banned
  addresses get the same answer and no mail. Limits (silent 200 when hit): 10 per IP per minute, 5 per email per
  hour, in memory.
- With SMTP off the route answers `404 mail_disabled`. That reveals the server setting, not any account.
- Mail goes out from a background goroutine, so response time doesn't reveal the account. A failure is logged with
  the user id only.
- Token: 32 random bytes. The DB keeps only `token_hash` (SHA-256). Valid 30 minutes, single use (`used_at`).
  A new request deletes the user's earlier open tokens.
- Link: `BASE_URL/reset-password#token=…`. The token is in the fragment, so browsers never send it to the server.
  The console reads it once and removes it from the address bar.
- `POST /auth/password/reset {token, password}`. The password is checked before the token is spent, so a typo
  doesn't burn the link. Unknown, used or expired gives `410 reset_invalid`. On success the password changes, every
  console session is deleted, app sessions are revoked (the `OnRevokeUser` hook), and nothing signs in. The user
  signs in again.
- The janitor deletes expired reset rows hourly.

## Admin reset (works without SMTP)

- `POST /admin/users/{id}/password-reset {deliver?: "email" | "link"}`. Default: `email` when mail is on, else `link`.
- `link` returns `url`, shown once in the dialog. `email` mails the link and returns no URL.
- Banned users get `403`. A failed send gives `502 mail_failed`; the token then expires unused.

## Invites

- `POST /org/invitations` mails the invite synchronously when SMTP is on and reports `emailed`. The link is always
  returned, so the admin can still share it.

## Storage and logging rules

- Tokens and passwords are never logged. A reset link exists only in the mail body and the admin response.
- `password_resets` has no triggers, so it never enters the `changes` log that sync streams read. A test checks that
  a token is absent from `changes.row_json`.
- Subjects and headers are one line (CR and LF are replaced). Mail bodies are never logged.

## Tests

- `internal/mail/mailtest`: fake SMTP relay that records messages, with plain and STARTTLS (self-signed) modes.
- `internal/mail/mail_test.go`: plain send, STARTTLS send (the message must arrive over TLS), refusal of plaintext
  to a non-loopback host, header injection.
- `internal/api/password_test.go`, on both DB drivers: full reset flow, no enumeration, single use, expiry, a newer
  request superseding an older token, weak password not spending the token, session and app-session revocation,
  hashed storage, banned accounts, rate limit, mail disabled, admin link and email, invite mail.
