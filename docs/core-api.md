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
`invitation_email`, `rate_limited`, `quota_exceeded`, `reset_invalid`, `mail_disabled`, `mail_failed`, `internal`.

## Writes and `txid`

Mutations on synced tables (orgs, members, invitations, API keys, quotas, users) return `"txid": n`, the
position in the `changes` log after the write. A client keeps its optimistic change until the live feed
reports `up-to-date` at or past that offset (see [Live sync](#live-sync)).

## Routes

Times are unix milliseconds. Types: `packages/sdk/src/types.ts`.

| Method & path                           | Who                 | Body → response                                                                                                                                                                                        |
| --------------------------------------- | ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GET /config`                           | anyone              | → `{signupMode, needsBootstrap, baseUrl, appUrlTemplate, mailEnabled}`; template like `http://{label}.{org}.hoard.localhost:3000/`                                                                     |
| `POST /auth/sign-up`                    | anyone              | `{name, email, password, invitationId?}` → `201 Me` + cookie                                                                                                                                           |
| `POST /auth/sign-in`                    | anyone              | `{email, password}` → `Me` + cookie                                                                                                                                                                    |
| `POST /auth/sign-out`                   | anyone              | → `{ok}`, clears cookie                                                                                                                                                                                |
| `POST /auth/password/forgot`            | anyone              | `{email}` → `{ok}` (200 for known and unknown addresses alike); `404 mail_disabled` without SMTP                                                                                                       |
| `POST /auth/password/reset`             | anyone with token   | `{token, password}` → `{ok}`; signs out every session, doesn't sign in; `410 reset_invalid` if used/expired                                                                                            |
| `GET /me`                               | anyone              | → `{user \| null, via, activeOrg, orgs}`                                                                                                                                                               |
| `PUT /me/active-org`                    | session             | `{orgId}` → `Me` (must be a member, else 404)                                                                                                                                                          |
| `GET /orgs`                             | user                | → `{orgs: Membership[]}`                                                                                                                                                                               |
| `POST /orgs`                            | session             | `{name, slug?}` → `201 {org, txid}`; becomes active org. The slug is fixed and is the org's DNS level (`<app>.<slug>.<APPS_DOMAIN>`); reserved names and the control host's own label → `invalid_slug` |
| `GET /org`                              | member              | → `{org: Membership}`                                                                                                                                                                                  |
| `PATCH /org`                            | org admin           | `{name}` → `{txid}`                                                                                                                                                                                    |
| `GET /org/usage`                        | member              | → `{limits, usage}` (effective quota)                                                                                                                                                                  |
| `GET /org/members`                      | member              | → `{members}`                                                                                                                                                                                          |
| `PATCH /org/members/{userId}`           | org admin           | `{role: admin\|member}` → `{txid}`; can't demote the last admin                                                                                                                                        |
| `DELETE /org/members/{userId}`          | org admin or self   | → `{txid}`; can't remove the last admin                                                                                                                                                                |
| `GET /org/invitations`                  | org admin           | → `{invitations}` (pending, each with `url`)                                                                                                                                                           |
| `POST /org/invitations`                 | org admin           | `{email, role?}` → `201 {invitation, txid, emailed}` (share `invitation.url`; `emailed` when SMTP sent it)                                                                                             |
| `DELETE /org/invitations/{id}`          | org admin           | → `{txid}`                                                                                                                                                                                             |
| `GET /invitations/{id}`                 | anyone with link    | → `{id, email, role, status, expired, org: {name, slug}}`                                                                                                                                              |
| `POST /invitations/{id}/accept`         | session, same email | → `{orgId, txid}`; becomes active org                                                                                                                                                                  |
| `GET /org/api-keys`                     | member              | → `{apiKeys}` (prefix only, never the key)                                                                                                                                                             |
| `POST /org/api-keys`                    | session member      | `{name}` → `201 {apiKey, key, txid}`; `key` is shown only here                                                                                                                                         |
| `DELETE /org/api-keys/{id}`             | org admin or owner  | → `{txid}`                                                                                                                                                                                             |
| `GET /admin/stats`                      | platform admin      | → `{stats}`                                                                                                                                                                                            |
| `GET /admin/users`                      | platform admin      | → `{users}` (`adminViaEnv` marks `ADMIN_EMAILS`)                                                                                                                                                       |
| `PATCH /admin/users/{id}`               | platform admin      | `{banned?, banReason?, platformAdmin?}` → `{ok, txid}`; not on yourself                                                                                                                                |
| `POST /admin/users/{id}/password-reset` | platform admin      | `{deliver?: email\|link}` → `{emailed, expiresAt, url?}`; `url` only for `link`; banned users 403; see [Email](deploy.md#email)                                                                        |
| `GET /admin/orgs`                       | platform admin      | → `{orgs (with overrides, usage, limits), defaults}`                                                                                                                                                   |
| `PUT /admin/orgs/{id}/quota`            | platform admin      | `{storageBytes, maxApps, fnRequestsPerDay, cpuMsPerRequest}` (null = default) → `{limits, overrides, txid}`                                                                                            |

Outside the API: `GET /healthz` and `GET /_hoard/healthz` → `{ok}` (database ping).

## Apps and usage

Mounted by the data plane (`server/internal/apps`, `server/internal/metering`). `{id}` is an app id (`app_…`)
inside the caller's org. Deploy, file and rollback routes return `{app, deployment, txid}`, with `app.url` the
public URL (`<label>.<org-slug>.<APPS_DOMAIN>`, empty when `APPS_DOMAIN` is unset). The `hoard` CLI wraps all of these
(`hoard help`).

| Method & path                     | Who       | Body → response                                                                                       |
| --------------------------------- | --------- | ----------------------------------------------------------------------------------------------------- |
| `GET /apps`                       | member    | → `{apps}`                                                                                            |
| `POST /apps`                      | member    | `{label?, name?}` → `201 {app, txid}`; empty label = random; label unique per org (`409 label_taken`) |
| `GET /apps/{id}`                  | member    | → `{app}`                                                                                             |
| `PATCH /apps/{id}`                | member    | `{name?, logsEnabled?}` → `{txid}`                                                                    |
| `DELETE /apps/{id}`               | org admin | → `{txid}`; removes files, deployments and KV                                                         |
| `GET /apps/{id}/deployments`      | member    | → `{deployments}` (newest first, `active` marks the live one)                                         |
| `POST /apps/{id}/deployments`     | member    | raw zip or tar.gz body (≤ 100 MB, ≤ 256 MB unpacked, ≤ 5000 files) → `201`; activates it              |
| `POST /apps/{id}/rollback`        | member    | `{deploymentId?}` (default: the one before the active) → `200`                                        |
| `GET /apps/{id}/files`            | member    | → `{files: [{path, size}]}` of the active deployment                                                  |
| `PUT /apps/{id}/files/{path}`     | member    | raw file body → `200`; new deployment = active + this file                                            |
| `DELETE /apps/{id}/files/{path}`  | member    | → `200`; new deployment = active − this file                                                          |
| `PUT /apps/{id}/access`           | org admin | access policy JSON, e.g. `{"mode":"org"}` → `{accessPolicy, txid}` (see [access.md](access.md))       |
| `GET /usage/daily?days=30&appId=` | member    | → `{since, days: [{appId, day, requests, staticRequests, cpuMs, wallMs, egressBytes, …}], total}`     |
| `GET /apps/{id}/usage?days=30`    | member    | same, one app                                                                                         |
| `GET /apps/{id}/logs`             | member    | → `{entries, hasMore, logsEnabled, retention}`; see [Function logs](#function-logs)                   |
| `DELETE /apps/{id}/logs`          | member    | → `{deleted}`                                                                                         |

Bundle errors: `400 invalid_bundle` (unsafe path, link, file/dir clash, no files), `413 too_large`,
`400 invalid_path`, `403 quota_exceeded` (storage or app count).

## Connectors

`/connectors/connections[/{id}[/test]]` and `GET /apps/{id}/connectors`: stored credentials apps reach through
`env.CONNECTORS` and `hoard.json`. Connection kinds: `secret` (API key or token, any HTTPS API) and `composio` (a
Composio project API key; functions run Composio tools as the app or, with `"as": "viewer"`, as each signed-in
visitor). Bodies, rules and errors: [connectors.md](connectors.md).

## Function logs

Console output of an app's functions plus one record per invocation, recorded only while the app's
`logsEnabled` is on (off by default; `PATCH /apps/{id}`). Guide: [logs.md](logs.md).

`GET /apps/{id}/logs` query: `since` (unix ms, RFC 3339, or `10m`/`2h`/`3d` back from now), `after` / `before`
(entry id cursors), `limit` (1–1000, default 100), `level` (minimum: `debug` < `info` < `warn` < `error`), `kind`
(`log` | `request`), `requestId`. Returns the newest matching entries in id order (with `after`: the oldest
past the cursor). Entry:

```json
{
  "id": 42,
  "ts": 1796162203552,
  "appId": "app_…",
  "deploymentId": "dep_…",
  "requestId": "6aa480b652b8f5db",
  "kind": "request",
  "level": "error",
  "method": "GET",
  "path": "/api/boom",
  "status": 500,
  "wallMs": 40,
  "outcome": "exception",
  "message": "Uncaught exception: x is not a function"
}
```

Console lines have `kind: "log"`, `level`, `message` and (inside a request) `requestId`. `outcome` is one of `ok`,
`exception`, `limit_exceeded`, `timeout`, `boot_error`, `quota_exceeded`, `canceled`, `error`.

**Live tail:** `GET /apps/{id}/logs?follow=1` (same filters; `limit` 0–1000 is the backlog) is
`text/event-stream`, separate from the sync feed so log volume never wakes data streams:

| Event                | Data                                                             |
| -------------------- | ---------------------------------------------------------------- |
| `entry` (with `id:`) | one entry; reconnects send `Last-Event-ID` and resume after it   |
| `ready`              | `{logsEnabled, retention}` once, after the backlog               |
| `dropped`            | `{count}`: this tail fell behind and skipped entries             |
| `end`                | `{reason: "scope" \| "not_found"}`, then the stream closes       |
| `: ping` comment     | every 15 s (keeps proxies and Cloudflare Tunnel from timing out) |

The stream re-checks the caller every heartbeat: sign-out, a revoked key, an org switch or the app's deletion
ends it.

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

| Method & path                  | Who       | Body → response                                                                      |
| ------------------------------ | --------- | ------------------------------------------------------------------------------------ |
| `PUT /apps/{id}/access`        | org admin | `Policy` → `{accessPolicy, txid}` (normalized)                                       |
| `GET /org/access-policy`       | member    | → `{accessPolicy}`: default for new apps (`public` when unset)                       |
| `PUT /org/access-policy`       | org admin | `Policy` → `{accessPolicy, txid}`                                                    |
| `GET /access/sessions`         | user      | → `{sessions: [{id, appId, appHost, appName, createdAt, expiresAt, ip, userAgent}]}` |
| `DELETE /access/sessions/{id}` | user      | → `{ok}`; revokes one of your app sessions                                           |
| `DELETE /access/sessions`      | user      | → `{ok}`; revokes all your app sessions                                              |

`POST /auth/sign-out` and banning a user also revoke all of that user's app sessions.

Outside the API: `GET /healthz` and `GET /_hoard/healthz` → `{ok}` (database ping). Access pages on the control
host: `GET /_hoard/access/authorize`, `POST /_hoard/access/sign-out`, `GET /_hoard/access/signed-out`,
`GET /_hoard/access/certs` (JWKS).
