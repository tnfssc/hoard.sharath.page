---
name: orgs-invitations
description: Agent decision 2026-12-02 — org roles admin/member (owner maps to admin), last-admin protection, DNS-label slugs shared Go/TS, invitation links shown in the UI instead of email, email must match.
---

# Orgs, members, invitations

**Status:** agent decision 2026-12-02.
**Code:** `server/internal/api/handlers_org.go`, `server/internal/slug`, `packages/sdk/src/slug.ts`

- **Roles:** `admin` and `member` only (zevium's two-role decision). `owner` from other systems normalizes to
  `admin`. Creator of an org is its admin. The last admin can't be demoted or removed (`409 last_admin`).
- **Slugs:** DNS-label rules (3–40, `[a-z][a-z0-9-]*`, no `--`, no trailing `-`) plus a reserved list, so a slug
  can become a hostname label unchanged. Immutable for now. Go and TS both run
  `server/internal/slug/testdata/cases.json`.
- **Invitations:** id = `inv_` + 128 random bits and is the link secret (`BASE_URL/invite/<id>`). Admins see
  and copy links in the console. With SMTP configured (`email-smtp.md`) the link is also emailed; the link is
  always shown, so nothing depends on mail. 7-day expiry, single use,
  revocable. Accepting requires being signed in with the **same email**; with `SIGNUP_MODE=invite` the
  invitation id lets a new user sign up and join in one step.
- **Org-less users** are sent to `/app/orgs/new`. There's no personal org.

Why links first: self-host with zero config. SMTP is optional on top (user decision 2026-12-02, `email-smtp.md`).
