---
name: access-policies
description: Agent decision 2026-12-02 — access policy JSON shape (public | org | allowlist with emails/@domains + orgMembers), org default policy for new apps, normalization on write, fail-closed reads, who may set them.
---

# Access policies

**Status:** agent decision 2026-12-02. **Code:** `server/internal/access/policy.go`, `store.go`;
`apps.API.setAccess` validates through `access.ReadPolicy`.

- Shape kept from the data plane's `{"mode": …}`:
  `{"mode":"public"}`, `{"mode":"org"}`,
  `{"mode":"allowlist","emails":["a@x.com","@partner.io"],"orgMembers":true}`.
- `@domain` matches that exact domain, not subdomains (`@partner.io` ≠ `eve@sub.partner.io`). Up to 500
  entries; emails lowercased, trimmed, de-duplicated. Unknown fields and fields that don't fit the mode are
  rejected (`400 invalid_policy`). The stored value is the normalized JSON.
- **Org default** (`org_access_policies`, synced via `changes` as `org_access_policies`): new apps copy it at
  creation inside the create transaction; no row = public. Changing it doesn't touch existing apps.
- Reads fail closed: an unparseable stored policy is treated as `org`, never `public`.
- Org admins set app and org policies (existing rule from the data plane); members can read the org default.
- Platform admins get no bypass: Access is about the app owner's audience, as in Cloudflare Access.
