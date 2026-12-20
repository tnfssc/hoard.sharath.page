# Hoard API (v1)

JSON over HTTP at `/_hoard/api/v1`. Both panels (`/` and `/admin`) and the CLI use this API with no private endpoints.

## Auth & safety

- **Browser:** `hoard_session` cookie (`__Host-hoard_session` on HTTPS), HttpOnly, Lax. Non-GET requests must include `X-Hoard-CSRF: 1` (plus Go's `CrossOriginProtection`).
- **CLI / agent:** `Authorization: Bearer hrd_…` (org-scoped API key, inherits its creator's org role; cannot switch orgs, create orgs/keys, accept invites, or access `/admin/*`).
- **Tenant:** always from the session's active org or API key's org, never from the URL or body.
- **Errors:** `{"error": {"code": "...", "message": "..."}}`.

## Routes

| Method & path                              | Who            | Purpose                                                               |
| ------------------------------------------ | -------------- | --------------------------------------------------------------------- |
| `GET /config`                              | anyone         | Public config (`signupMode`, `needsBootstrap`, TTL/chunk limits)      |
| `POST /auth/sign-up`                       | anyone         | `{name, email, password, invitationId?}` → `201 Me` + session cookie  |
| `POST /auth/sign-in`                       | anyone         | `{email, password}` → `Me` + session cookie                           |
| `POST /auth/sign-out`                      | anyone         | Clears session + cookie                                               |
| `POST /auth/password/reset`                | token holder   | `{token, password}` → `{ok}` (signs out all sessions)                 |
| `GET /me`                                  | anyone         | `{user \| null, via, activeOrg, orgs}`                                |
| `PUT /me/active-org`                       | session        | `{orgId}` → `Me`                                                      |
| `GET /orgs` / `POST /orgs`                 | user / session | List or create org (`{name, slug?}`)                                  |
| `GET /org` / `PATCH /org`                  | member / admin | Get or rename active org                                              |
| `PATCH /org/file-settings`                 | org admin      | `{defaultFileTtl}` (empty inherits server default)                    |
| `GET /org/usage`                           | member         | `{limits: {storageBytes}, usage: {storageBytes}}`                     |
| `GET /org/members`                         | member         | List org members                                                      |
| `PATCH / DELETE /org/members/{userId}`     | admin / self   | Change role (`admin`\|`member`) or remove/leave                       |
| `GET / POST / DELETE /org/invitations`     | org admin      | List, create (returns shareable `url`), or revoke pending invitations |
| `GET / POST /invitations/{id}[/accept]`    | link holder    | Inspect or accept invitation                                          |
| `GET / POST / DELETE /org/api-keys[/{id}]` | member         | List, create (returns full `key` once), or revoke API keys            |
| `GET /files`                               | member         | List unexpired files in active org                                    |
| `PUT /files/upload/{filename}?ttl=`        | member         | Direct raw upload (≤ `maxChunkBytes`, default 95 MiB)                 |
| `POST /files/uploads`                      | member         | Start chunked upload `{filename, size, contentType, ttl}`             |
| `PUT /files/uploads/{id}/chunks/{index}`   | member         | Upload chunk (idempotent)                                             |
| `POST /files/uploads/{id}/complete`        | member         | Assemble chunks `{chunks}` → `201 {file}`                             |
| `DELETE /files/uploads/{id}`               | member         | Abort chunked upload                                                  |
| `PATCH /files/{id}`                        | member         | Update expiry `{ttl}` → `{file}`                                      |
| `DELETE /files/{id}`                       | member         | Delete file + recompute org storage                                   |
| `GET /admin/stats`                         | platform admin | Platform totals                                                       |
| `GET / PATCH /admin/users[/{id}]`          | platform admin | List users; ban/unban or toggle platform admin                        |
| `POST /admin/users/{id}/password-reset`    | platform admin | Issue single-use reset link (`{url, expiresAt}`)                      |
| `GET /admin/orgs`                          | platform admin | List orgs with storage usage, overrides, limits, and defaults         |
| `PUT /admin/orgs/{id}/quota`               | platform admin | Set per-org storage override `{storageBytes: number \| null}`         |

Public non-API routes: `GET /healthz`, `GET /f/{id}/{filename}` (Range-capable serving; `?download=1` forces attachment; HTML/SVG sandboxed when `FILES_DOMAIN` is unset).
