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

Mutations on synced tables (orgs, members, invitations, API keys, quotas, users) return `"txid": n`, the
position in the `changes` log after the write. A client keeps its optimistic change until the live feed
reports `up-to-date` at or past that offset (see [Live sync](#live-sync)).

## Routes

Times are unix milliseconds. Types: `packages/sdk/src/types.ts`.

| Method & path                   | Who                 | Body → response                                                                                             |
| ------------------------------- | ------------------- | ----------------------------------------------------------------------------------------------------------- |
| `GET /config`                   | anyone              | → `{signupMode, needsBootstrap, baseUrl, appUrlTemplate}`                                                   |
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
| `PATCH /admin/users/{id}`       | platform admin      | `{banned?, banReason?, platformAdmin?}` → `{ok, txid}`; not on yourself                                     |
| `GET /admin/orgs`               | platform admin      | → `{orgs (with overrides, usage, limits), defaults}`                                                        |
| `PUT /admin/orgs/{id}/quota`    | platform admin      | `{storageBytes, maxApps, fnRequestsPerDay, cpuMsPerRequest}` (null = default) → `{limits, overrides, txid}` |

Outside the API: `GET /healthz` and `GET /_hoard/healthz` → `{ok}` (database ping).

## Live sync

Read-only feed of named **shapes** for TanStack DB collections (client: `@hoard/sync`). The scope comes only
from the session or API key, exactly like the REST routes; nothing in the URL selects an org.

| Shape              | Who            | Key         | Rows                                                                                                                       |
| ------------------ | -------------- | ----------- | -------------------------------------------------------------------------------------------------------------------------- |
| `members`          | member         | `id`        | `Member` (with user email/name)                                                                                            |
| `invitations`      | org admin      | `id`        | pending, unexpired `Invitation` (with `url`)                                                                               |
| `api_keys`         | member         | `id`        | unrevoked `ApiKey` (`lastUsedAt` only as fresh as the last row event)                                                      |
| `org_quotas`       | member         | `orgId`     | `{orgId, overrides, limits, updatedAt}`                                                                                    |
| `usage`            | member         | `orgId`     | `{orgId, storageBytes, apps, fnRequestsToday, updatedAt}`                                                                  |
| `my_orgs`          | user           | `id`        | `Membership` per org the caller belongs to                                                                                 |
| `admin_users`      | platform admin | `id`        | `AdminUser`                                                                                                                |
| `admin_orgs`       | platform admin | `id`        | `{...Org, members, usage}`                                                                                                 |
| `admin_org_quotas` | platform admin | `orgId`     | `org_quotas` rows of every org, plus `defaults`                                                                            |
| `apps`             | member         | `id`        | `App` + `url`, `activeDeployment {id, createdAt, size, fileCount}`, `today {requests, staticRequests, cpuMs, egressBytes}` |
| `deployments`      | member         | `id`        | ready `Deployment`s of the org's apps (pruned ones leave); active = app's `activeDeploymentId`                             |
| `usage_daily`      | member         | `appId/day` | `{appId, day, requests, staticRequests, wallMs, cpuMs, egressBytes, subrequests}`, last 31 UTC days                        |
| `admin_apps`       | platform admin | `id`        | `apps` rows of every org (join `admin_orgs` on `orgId`)                                                                    |
| `connections`      | member         | `id`        | connector `Connection` metadata + `ownerName`/`ownerEmail`: org ones and your own; admins also members' (never secrets)    |
| `oauth_clients`    | member         | `id`        | the org's connector `OAuthClient`s (never the client secret)                                                               |

Usage rows (`usage_daily`, `today` on apps) are announced at most once a minute per app and day (first change at
once, the rest when the minute ends); counters themselves land every 5 s and REST reads are exact.

Routes:

| Method & path                                     | Response                                                               |
| ------------------------------------------------- | ---------------------------------------------------------------------- |
| `GET /sync/{shape}`                               | `{offset, scope, rows}`: the rows now, the log offset read before them |
| `GET /sync?live=1&s={shape}:{offset}:{scope}&...` | `text/event-stream` for up to 32 shapes (browsers: one stream per tab) |
| `GET /sync/{shape}?live=1&offset=N&scope=S`       | the same stream for one shape                                          |

Events (`data:` is JSON):

- `change` `{shape, op: "upsert" | "delete", key, value?}`: the row as it is now (or gone). Upserts are
  idempotent; deletes may name keys the client never had.
- `up-to-date` `{offset}` with `id: offset`: every shape of the stream has applied the log up to `offset`.
  Sent after each batch and as a heartbeat every 15 s (under Cloudflare's 100 s response / 125 s idle limits).
  Apply buffered changes as one transaction here; any `txid <= offset` is confirmed.
- `must-refetch` `{shape, reason}`: that shape left the stream; load a new snapshot and rejoin. `reason` is
  `scope` (signed out, banned, role changed, active org switched, not allowed, or the `scope` token is from
  another principal) or `offset` (behind the retained log, or ahead of it after a database reset).

`EventSource` reconnects send `Last-Event-ID`; the server resumes from it. The change log keeps 7 days, at most
100k changes (`livesync.DefaultRetention`); older offsets get `must-refetch`.

Access gateway ([docs/access.md](access.md)); policies are `{mode: public|org|allowlist, emails?, orgMembers?}`,
invalid ones get `400 invalid_policy`:

| Method & path                  | Who       | Body → response                                                                       |
| ------------------------------ | --------- | ------------------------------------------------------------------------------------- |
| `PUT /apps/{id}/access`        | org admin | `Policy` → `{accessPolicy, txid}` (normalized)                                        |
| `GET /org/access-policy`       | member    | → `{accessPolicy}`: default for new apps (`public` when unset)                        |
| `PUT /org/access-policy`       | org admin | `Policy` → `{accessPolicy, txid}`                                                     |
| `GET /access/sessions`         | user      | → `{sessions: [{id, appId, appLabel, appName, createdAt, expiresAt, ip, userAgent}]}` |
| `DELETE /access/sessions/{id}` | user      | → `{ok}`; revokes one of your app sessions                                            |
| `DELETE /access/sessions`      | user      | → `{ok}`; revokes all your app sessions                                               |

`POST /auth/sign-out` and banning a user also revoke all of that user's app sessions.

Outside the API: `GET /healthz` and `GET /_hoard/healthz` → `{ok}` (database ping). Access pages on the control
host: `GET /_hoard/access/authorize`, `POST /_hoard/access/sign-out`, `GET /_hoard/access/signed-out`,
`GET /_hoard/access/certs` (JWKS).
