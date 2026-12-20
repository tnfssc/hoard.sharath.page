---
name: access-console
description: How the console exposes Access (2026-12-02) — shared policy editor for apps and the org default, Settings page, Account "Signed-in apps" over REST (no sync shape) and why.
---

# Access in the console

**Status:** built 2026-12-02, verified in a browser (`connectors-console.md` "Verified").
**Code:** `apps/console/src/components/access-policy-editor.tsx`, `components/apps/access-policy-card.tsx`,
`routes/app/{settings,account}.tsx`.

- One editor (`AccessPolicyEditor`) for both the app policy (optimistic on the `apps` collection) and the org
  default (`PUT /org/access-policy`, request/response). Each mode has a one-line explanation and the card links
  `docs/access.md` ("How Access works"). Members see it read-only.
- **Settings** holds the org name (admins) and "Default access for new apps", with the rule spelled out: new
  apps copy it, existing apps keep theirs.
- **Account → Signed-in apps** reads `GET /access/sessions` as a plain query, not a sync shape: `app_sessions`
  has no trigger, expiry is time-based (no write), and sign-ins happen on app hosts. It refetches on focus;
  revoking one is optimistic on the query cache, "Sign out of all apps" calls `DELETE /access/sessions`.
  Rows link to the app when it belongs to the active org; device is parsed from the user agent.
