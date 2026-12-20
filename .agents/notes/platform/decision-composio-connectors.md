---
name: decision-composio-connectors
description: User decision 2026-12-02 — OAuth connectors go through Composio (org brings its API key, functions run Composio tools via env.CONNECTORS) instead of hoard's own OAuth2 broker, which was removed; trade-offs, and the agent's choices for user_id, viewer tokens and the endpoint allowlist.
---

# OAuth connectors through Composio, not our own broker

**Status:** decided by user 2026-12-02 ("we just tell people to log in there and use their stuff"); the identity,
token and allowlist details below are agent decisions 2026-12-02. Built and verified the same day.
**Code:** `server/internal/connectors/composio.go` (+ `composio_test.go`), `proxy.go`, `gateway.Gateway.Viewers`,
`edge/js/user/runtime.js`, migration `0011_composio_connections.sql`; OAuth broker removed in `0012`.
User-facing: `docs/connectors.md#composio`, `skills/hoard-app/SKILL.md`.

## What

- **Stop building an OAuth broker.** The PKCE flow, provider presets (GitHub, Slack, Linear, Google), OAuth
  clients (table, `oauth_clients` shape, console UI, API) are gone. Existing `oauth2` connections are deleted by
  migration `0012`.
- **Composio holds OAuth accounts and runs tools.** An org (`org:`) or a member (`owner:`) stores a Composio
  project API key as a `composio` connection: the `secret` connector machinery and AES-GCM sealing, a new kind.
- **Apps bind it in `hoard.json`** and call it through `env.CONNECTORS.<name>.fetch()`. Go pins the host to
  `COMPOSIO_BASE_URL` + `/api/v3.1` and injects `x-api-key`; functions never see the key.
- **Plain `secret` connections stay** for API keys and bot tokens: the no-third-party path.
- **Hosting:** hoard will be a paid hosted SaaS and self-hostable (user, 2026-12-02). Composio as a hosted
  dependency is accepted. On hosted hoard each org brings its own Composio key; hoard doesn't resell Composio.

## Why

- A broker means owning OAuth apps per provider, verification (Google restricted scopes), refresh quirks and
  token custody. Composio already hosts managed OAuth apps for hundreds of toolkits.
- Viewer connectors (open question 2) come almost free: Composio scopes accounts by a caller-chosen `user_id`,
  so hoard only has to pick that id per visitor.

**Trade-off:** Composio is a hosted service. Tokens live there, not in hoard; it isn't self-hostable (their SDK
is MIT, the auth/token service isn't). Calls need Composio reachable and count against Composio's per-org rate
limit (2,000/min Hobby, shared by every app using the key). Self-hosters who want no third party use `secret`
connections.

## Agent decisions inside it

- **The proxy picks `user_id`, never the function.** `as: "app"` (default) → `hoard:app:<appId>`;
  `as: "viewer"` → `hoard:app:<appId>:user:<userId>`. Scoped by app so accounts connected through one app
  can't be used by another app of the same org (Composio project keys can act for any `user_id`).
- **Viewer identity = a per-request token**, not the Access JWT. The gateway mints a random token for each
  function request of a signed-in visitor (`connectors.Service.BeginViewer`), passes it as
  `X-Hoard-Viewer-Token`; `runtime.js` strips it from the request user code sees and adds it to connector calls
  made while that request runs (`current.viewer`; workers serve one request at a time with
  `--policy per_request`). Go revokes it when the response ends. Forwarding the 5-minute Access JWT instead
  would let a function replay a visitor's identity in other visitors' requests.
- **Endpoint allowlist** (relative to `/api/v3.1`): `GET /tools[/{slug}]`, `GET /toolkits[/{slug}]`,
  `POST /tools/execute/{slug}` (not `proxy`), `POST /connected_accounts/link`, `GET /connected_accounts`
  (`user_ids` forced), `GET`/`DELETE /connected_accounts/{id}` (owner checked via a GET first).
  Refused: `connected_account_id`, `custom_auth_params`, `custom_connection_data` in execute bodies (another
  user's account, or the stored token sent to a caller-chosen base URL), auth configs, webhooks, triggers,
  proxy execute, sessions. `user_id*`/`entity_id*` query params are dropped everywhere.
- **No hoard consent page** for viewer bindings: Composio's connect link is the per-account consent, and only
  Access-protected apps have visitors.
- `COMPOSIO_BASE_URL` (default `https://backend.composio.dev`) exists for tests and relays; the e2e points it at
  a fake.

## Composio API facts used (checked 2026-12-02)

From `@composio/client@2.1.36` (generated client both SDKs pin) and `github.com/ComposioHQ/composio` at
981f45c, plus docs.composio.dev; no live calls (no account available).

- Current API is `/api/v3.1` (`/api/v3` frozen but supported). Auth: `x-api-key` = project key. Org keys
  (`x-org-api-key`) and user keys (`x-user-api-key`) are separate; two credential headers → 401, so hoard
  strips client-sent ones.
- `POST /tools/execute/{slug}` body `{arguments | text, user_id, connected_account_id?, version?, …}` →
  `200 {data, error, successful, log_id?}`; a tool failure is a 200 with `successful: false`. Omitted
  `version` = latest on v3.1.
- Connect: `POST /connected_accounts/link {auth_config_id, user_id, callback_url?, alias?}` →
  `201 {link_token, redirect_url, expires_at, connected_account_id}`. The old `POST /connected_accounts`
  initiate no longer works for Composio-managed OAuth (all orgs since 2026-07-03).
- `GET /connected_accounts` filters by comma-joined `user_ids`, `toolkit_slugs`, …; without `user_ids` it
  lists every user's accounts. `GET /connected_accounts/{id}` has top-level `user_id`.
- Non-2xx bodies: `{error: {message, code, slug, status, request_id?, suggested_fix?}}`.
- Unconfirmed: whether Composio checks that a `connected_account_id` belongs to the `user_id` (assumed not,
  hence refused), link expiry, MCP host.

## Consequences

- No live test against real Composio yet: the e2e and Go tests use fakes built from the client's types.
- Triggers/webhooks, tool router sessions and MCP are out; adding one means extending the allowlist with the
  same `user_id` forcing.
- Per-app rate limiting against Composio's shared org limit isn't built (calls are metered as subrequests).
