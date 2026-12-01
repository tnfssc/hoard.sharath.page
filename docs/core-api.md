# Hoard core API (v1)

JSON over HTTP at `/_hoard/api/v1` on the control-plane host. The console and admin panels use exactly this
API (through `@hoard/sdk`), with no private endpoints. Source: `server/internal/api`.

## Auth

| Caller      | How                                    | Notes                                                                     |
| ----------- | -------------------------------------- | ------------------------------------------------------------------------- |
| Browser     | `hoard_session` cookie (HttpOnly, Lax) | Named `__Host-hoard_session` when `BASE_URL` is https. Set by sign-in/up. |
| CLI / agent | `Authorization: Bearer hrd_…`          | Org-scoped API key; acts with its creator's current role in that org.     |

- **CSRF:** every non-GET request without a bearer key must send `X-Hoard-CSRF: 1`. Go's
  `CrossOriginProtection` also rejects cross-site browser requests (`Sec-Fetch-Site`/`Origin`).
- **Tenant:** org-scoped routes (`/org/...`) act on the session's active org, or the API key's org. The org is
  never taken from the URL. No active org → `409 no_active_org`.
- API keys can't: switch org, create orgs, create keys, accept invitations, or use `/admin/*`.

## Errors

Non-2xx responses are `{"error": {"code": "...", "message": "..."}}`. `message` is safe to show to people.

Codes: `invalid`, `invalid_slug`, `slug_taken`, `unauthenticated`, `invalid_credentials`, `banned`, `forbidden`,
`csrf`, `no_active_org`, `not_found`, `conflict`, `last_admin`, `invitation_used`, `invitation_expired`,
`invitation_email`, `rate_limited`, `quota_exceeded`, `internal`.

## Writes and `txid`

Mutations on synced tables (orgs, members, invitations, API keys, quotas) return `"txid": n`, the position in
the org-scoped `changes` log after the write. The planned sync feed confirms optimistic updates by waiting for
`txid` (see `.agents/notes/platform/sync-seams.md`).

## Routes

Times are unix milliseconds. Types: `packages/sdk/src/types.ts`.

| Method & path                   | Who                 | Body → response                                                                                             |
| ------------------------------- | ------------------- | ----------------------------------------------------------------------------------------------------------- |
| `GET /config`                   | anyone              | → `{signupMode, needsBootstrap, baseUrl}`                                                                   |
| `POST /auth/sign-up`            | anyone              | `{name, email, password, invitationId?}` → `201 Me` + cookie                                                |
| `POST /auth/sign-in`            | anyone              | `{email, password}` → `Me` + cookie                                                                         |
| `POST /auth/sign-out`           | anyone              | → `{ok}`, clears cookie                                                                                     |
| `GET /me`                       | anyone              | → `{user \| null, via, activeOrg, orgs}`                                                                    |
| `PUT /me/active-org`            | session             | `{orgId}` → `Me` (must be a member, else 404)                                                               |
| `GET /orgs`                     | user                | → `{orgs: Membership[]}`                                                                                    |
| `POST /orgs`                    | session             | `{name, slug?}` → `201 {org, txid}`; becomes active org                                                     |
| `GET /org`                      | member              | → `{org: Membership}`                                                                                       |
| `PATCH /org`                    | org admin           | `{name}` → `{txid}`                                                                                         |
| `GET /org/usage`                | member              | → `{limits, usage}` (effective quota)                                                                       |
| `GET /org/members`              | member              | → `{members}`                                                                                               |
| `PATCH /org/members/{userId}`   | org admin           | `{role: admin\|member}` → `{txid}`; can't demote the last admin                                             |
| `DELETE /org/members/{userId}`  | org admin or self   | → `{txid}`; can't remove the last admin                                                                     |
| `GET /org/invitations`          | org admin           | → `{invitations}` (pending, each with `url`)                                                                |
| `POST /org/invitations`         | org admin           | `{email, role?}` → `201 {invitation, txid}` (share `invitation.url`)                                        |
| `DELETE /org/invitations/{id}`  | org admin           | → `{txid}`                                                                                                  |
| `GET /invitations/{id}`         | anyone with link    | → `{id, email, role, status, expired, org: {name, slug}}`                                                   |
| `POST /invitations/{id}/accept` | session, same email | → `{orgId, txid}`; becomes active org                                                                       |
| `GET /org/api-keys`             | member              | → `{apiKeys}` (prefix only, never the key)                                                                  |
| `POST /org/api-keys`            | session member      | `{name}` → `201 {apiKey, key, txid}`; `key` is shown only here                                              |
| `DELETE /org/api-keys/{id}`     | org admin or owner  | → `{txid}`                                                                                                  |
| `GET /admin/stats`              | platform admin      | → `{stats}`                                                                                                 |
| `GET /admin/users`              | platform admin      | → `{users}` (`adminViaEnv` marks `ADMIN_EMAILS`)                                                            |
| `PATCH /admin/users/{id}`       | platform admin      | `{banned?, banReason?, platformAdmin?}` → `{ok}`; not on yourself                                           |
| `GET /admin/orgs`               | platform admin      | → `{orgs (with overrides, usage, limits), defaults}`                                                        |
| `PUT /admin/orgs/{id}/quota`    | platform admin      | `{storageBytes, maxApps, fnRequestsPerDay, cpuMsPerRequest}` (null = default) → `{limits, overrides, txid}` |

Outside the API: `GET /healthz` and `GET /_hoard/healthz` → `{ok}` (database ping).

## Apps and usage

Mounted by the data plane (`server/internal/apps`, `server/internal/metering`). `{id}` is an app id (`app_…`)
inside the caller's org. Deploy, file and rollback routes return `{app, deployment, txid}`, with `app.url` the
public URL (`<label>.<APPS_DOMAIN>`, empty when `APPS_DOMAIN` is unset). The `hoard` CLI wraps all of these
(`hoard help`).

| Method & path                     | Who       | Body → response                                                                                   |
| --------------------------------- | --------- | ------------------------------------------------------------------------------------------------- |
| `GET /apps`                       | member    | → `{apps}`                                                                                        |
| `POST /apps`                      | member    | `{label?, name?}` → `201 {app, txid}`; empty label = random; `409 label_taken`                    |
| `GET /apps/{id}`                  | member    | → `{app}`                                                                                         |
| `PATCH /apps/{id}`                | member    | `{name}` → `{txid}`                                                                               |
| `DELETE /apps/{id}`               | org admin | → `{txid}`; removes files, deployments and KV                                                     |
| `GET /apps/{id}/deployments`      | member    | → `{deployments}` (newest first, `active` marks the live one)                                     |
| `POST /apps/{id}/deployments`     | member    | raw zip or tar.gz body (≤ 100 MB, ≤ 256 MB unpacked, ≤ 5000 files) → `201`; activates it          |
| `POST /apps/{id}/rollback`        | member    | `{deploymentId?}` (default: the one before the active) → `200`                                    |
| `GET /apps/{id}/files`            | member    | → `{files: [{path, size}]}` of the active deployment                                              |
| `PUT /apps/{id}/files/{path}`     | member    | raw file body → `200`; new deployment = active + this file                                        |
| `DELETE /apps/{id}/files/{path}`  | member    | → `200`; new deployment = active − this file                                                      |
| `PUT /apps/{id}/access`           | org admin | access policy JSON, e.g. `{"mode":"org"}` → `{accessPolicy, txid}` (see [access.md](access.md))   |
| `GET /usage/daily?days=30&appId=` | member    | → `{since, days: [{appId, day, requests, staticRequests, cpuMs, wallMs, egressBytes, …}], total}` |
| `GET /apps/{id}/usage?days=30`    | member    | same, one app                                                                                     |

Bundle errors: `400 invalid_bundle` (unsafe path, link, file/dir clash, no files), `413 too_large`,
`400 invalid_path`, `403 quota_exceeded` (storage or app count).
