# Connectors

Connectors let an app's functions call third-party APIs (Slack, Linear, GitHub, Google, any REST API) with
credentials that hoard holds. A function calls `env.CONNECTORS.<name>.fetch(path, init)`. hoard adds the
credential, sends the request to the connection's base URL and streams the answer back. The token never enters
the function's isolate. Source: `server/internal/connectors`.

## Concepts

- **Connection:** a stored credential plus the API base URL it is valid for.
  - `secret`: an API key, personal access token, bot token or custom header (Linear API keys, GitHub PATs, Slack
    bot tokens, any REST API).
  - `composio`: a [Composio](https://composio.dev) project API key. Composio holds the OAuth accounts (GitHub,
    Slack, Gmail, …) and runs tools with them; see [Composio](#composio).
  - `oauth2`: authorization code + PKCE, with refresh, through an OAuth client that an org admin registered.
  - `mcp`: reserved for remote MCP servers. Not supported yet: creating one returns `501 not_supported`.
- **Scope:** who a connection belongs to.
  - `org` (`org:<name>`): created and managed by org admins. Every app in the org that declares it can use it.
  - `owner` (`owner:<name>`): a member's own account. Only deployments **made by that member** can use it.
    If another member redeploys the app (even a one-file edit), the new deployment resolves `owner:<name>` in
    _their_ account, never the first member's. If the deployer leaves the org, their deployments lose access.
- **Binding:** an entry in the app's `hoard.json` that maps a name used in code to a connection, plus rules.

Secrets are encrypted at rest with AES-256-GCM. The key is derived (HKDF-SHA256) from `HOARD_SECRET`. When that
variable is unset, hoard uses `DATA_DIR/hoard.secret`, which it generates with mode 0600 on first start. If the
secret changes, stored credentials can't be decrypted: calls fail with `connection_unreadable`, and the owners
must re-enter secrets or reconnect.

## `hoard.json`

Put `hoard.json` at the bundle root. hoard reads it on every deploy (bundle, single-file edit or delete) and
never serves it as a static file.

```json
{
  "connectors": {
    "linear": { "connection": "org:linear-main", "allow": ["POST /graphql"], "readOnly": true },
    "gh": { "connection": "owner:github", "allow": ["GET /user", "GET /repos/"] }
  },
  "publicData": false
}
```

| Key                 | Meaning                                                                                                                                                                                                                                                                                                                                                                                                         |
| ------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `connectors.<name>` | Binding name: a JS identifier, up to 32 bindings.                                                                                                                                                                                                                                                                                                                                                               |
| `.connection`       | `org:<name>` or `owner:<name>`. To act as each visitor, use a composio connection with `"as": "viewer"`.                                                                                                                                                                                                                                                                                                        |
| `.allow`            | Optional rules `"METHOD /path"`. Method is `GET` `HEAD` `POST` `PUT` `PATCH` `DELETE` `OPTIONS` or `*`. A path matches itself and everything below it, on segment boundaries: `/repos` matches `/repos/a` but not `/repository`. A trailing `*` makes it a raw prefix: `/search*`. `GET` also allows `HEAD`. Without rules, every path is allowed.                                                              |
| `.readOnly`         | Only `GET`/`HEAD`, except calls that match a rule naming their method explicitly. For example, `"POST /graphql"` keeps a read-only GraphQL binding usable; GraphQL mutations aren't detected.                                                                                                                                                                                                                   |
| `.as`               | Composio connections only: `"app"` (default, one Composio user per app) or `"viewer"` (each signed-in visitor of a protected app). See [Composio](#composio).                                                                                                                                                                                                                                                   |
| `publicData`        | Required (`true`) when the app has no access policy (`{"mode":"public"}`, the default) and declares connectors: anyone on the internet can read what the functions return. It is checked at deploy time **and** on every call, so switching a protected app to public later stops its connector calls until it is redeployed with the acknowledgement. Any policy mode other than `public` counts as protected. |

Other top-level keys belong to other features and are ignored. Unknown keys inside a binding are rejected, to
catch typos.

**Deploy errors** (HTTP 400, `{"error":{"code","message"}}`):

| Code                   | Cause                                                                                        |
| ---------------------- | -------------------------------------------------------------------------------------------- |
| `invalid_manifest`     | Bad JSON, bad names, bad refs or bad rules, or `as` on a non-composio connection.            |
| `connection_not_found` | Lists the refs that don't exist. Owner refs are looked up in the deploying member's account. |
| `public_data_required` | The app is public, declares connectors and has no `"publicData": true`.                      |

hoard records the bindings with each deployment, so a rollback reuses what that deployment declared.

## In functions

```js
export default async function (req, env) {
  const res = await env.CONNECTORS.gh.fetch("/user", { headers: { accept: "application/vnd.github+json" } });
  if (!res.ok) return new Response("GitHub said " + res.status, { status: 502 });
  return Response.json(await res.json());
}
```

`fetch(path, init)` works like `fetch`:

- **Path:** relative to the connection's base URL and must start with `/`. It may carry a query string.
- **`init`:** `method`, `headers`, `body` and `signal` are passed through.
- **Response:** you get the upstream `Response` back. `Set-Cookie` is stripped.

hoard drops these headers you set: `Authorization`, `Cookie`, `Host`, `X-Forwarded-*` and `X-Hoard-*`, plus the
connection's own auth header.

**Upstream errors** (4xx/5xx from the API) come back as normal responses. **hoard-side failures** throw a
`ConnectorError` with these fields:

| Field       | Value                                  |
| ----------- | -------------------------------------- |
| `name`      | `"ConnectorError"`                     |
| `connector` | The binding name.                      |
| `code`      | One of the codes below.                |
| `status`    | The HTTP status.                       |
| `message`   | What happened and what to do about it. |

| Code                           | Status | Meaning                                                                                               |
| ------------------------------ | ------ | ----------------------------------------------------------------------------------------------------- |
| `connector_not_declared`       | 404    | The binding isn't in this deployment's `hoard.json`. The message lists the declared names.            |
| `not_allowed`                  | 403    | The method or path isn't permitted by `allow`/`readOnly`.                                             |
| `invalid_path`                 | 400    | Not a single leading `/`; contains `.`/`..` segments, `//` or encoded slashes.                        |
| `public_data_not_acknowledged` | 403    | The app is public and the deployment lacks `publicData`.                                              |
| `connection_missing`           | 409    | The connection was deleted.                                                                           |
| `connection_unavailable`       | 409    | The owner connection's deployer left the org.                                                         |
| `connection_not_ready`         | 409    | The OAuth connection was never authorized.                                                            |
| `connection_error`             | 409    | A refresh failed or the OAuth client was deleted. The owner must reconnect.                           |
| `connection_expired`           | 409    | The token expired and there is no refresh token.                                                      |
| `connection_unreadable`        | 409    | The server secret changed.                                                                            |
| `redirect_blocked`             | 502    | The upstream redirected off-host, outside the base path, or somewhere the rules forbid.               |
| `too_many_redirects`           | 502    | More than 5 redirects.                                                                                |
| `upstream_blocked`             | 502    | The base URL resolves to a private or reserved address.                                               |
| `upstream_unreachable`         | 502    | hoard couldn't reach the upstream API.                                                                |
| `upstream_timeout`             | 504    | No answer within 60 s.                                                                                |
| `response_too_large`           | 502    | The response is over 10 MB (a declared length is refused; a streamed body is cut and the read fails). |
| `request_too_large`            | 413    | The request body is over 10 MB.                                                                       |
| `not_supported`                | 501    | MCP: `listTools()`/`callTool()` exist as a typed seam and always throw this for now.                  |
| `viewer_required`              | 401    | Composio `"as": "viewer"` outside a signed-in visitor's request (public app, or after the response).  |
| `not_found`                    | 404    | Composio: the connected account doesn't belong to this binding's user.                                |
| `connection_kind_mismatch`     | 409    | `as` is set but the connection is no longer a composio connection.                                    |
| `upstream_error`               | 502    | Composio failed while hoard checked who owns a connected account.                                     |

**Metering:** each call that reaches the upstream counts as one subrequest in `usage_daily`. Bytes in both
directions count as egress.

## Composio

hoard doesn't run OAuth sign-in itself. For OAuth APIs, bring a [Composio](https://composio.dev) project: Composio
hosts the OAuth apps and stores the tokens; hoard stores only your Composio **project API key** and proxies
functions' calls to Composio's API.

Trade-off: Composio is a hosted service. Account tokens live there, not in hoard, and that part isn't
self-hostable. On hosted hoard each org brings its own Composio key (hoard doesn't resell Composio). Plain
`secret` connections stay the no-third-party path for API keys and bot tokens.

**Setup:**

1. Create a Composio project and copy its API key (Composio dashboard → project settings). Create an auth config
   for each toolkit you need (Composio-managed or your own OAuth app) and note its id (`ac_…`).
2. Store the key: Console → Connectors → New connection → Composio, or
   `POST /connectors/connections {"name":"composio","scope":"org","kind":"composio","secret":"<key>"}`.
   The base URL is pinned to `<COMPOSIO_BASE_URL>/api/v3.1` and the key is sent as `x-api-key`.
3. Declare it in `hoard.json`:

```json
{ "connectors": { "composio": { "connection": "org:composio", "as": "viewer" } } }
```

**Who calls act as.** Composio scopes connected accounts by a `user_id`. hoard always sets it; whatever a function
sends is replaced:

| `as`            | `user_id`                         | Use                                                                |
| --------------- | --------------------------------- | ------------------------------------------------------------------ |
| `app` (default) | `hoard:app:<appId>`               | One shared identity per app (a team bot, an org dashboard).        |
| `viewer`        | `hoard:app:<appId>:user:<userId>` | Each signed-in visitor of a protected app uses their own accounts. |

User ids are scoped by app, so accounts a visitor connects through one app are never usable by another. A `viewer`
binding only works while the function handles that visitor's request: the gateway hands the isolate a token for
the request and revokes it when the response ends. Public apps have no visitors, so `viewer` calls there throw
`viewer_required`.

**Allowed endpoints** (paths relative to `/api/v3.1`; everything else throws `not_allowed`):

| Call                                    | hoard does                                                                                                                                |
| --------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /tools`, `GET /tools/{slug}`       | Passes through (tool catalog).                                                                                                            |
| `GET /toolkits`, `GET /toolkits/{slug}` | Passes through.                                                                                                                           |
| `POST /tools/execute/{slug}`            | Sets `user_id`, drops `entity_id`. Refuses `connected_account_id`, `custom_auth_params`, `custom_connection_data`. `proxy` isn't allowed. |
| `POST /connected_accounts/link`         | Sets `user_id`. Returns Composio's `{redirect_url, connected_account_id, …}`: send the visitor to `redirect_url` to connect.              |
| `GET /connected_accounts`               | Forces `user_ids` to this binding's user.                                                                                                 |
| `GET`/`DELETE /connected_accounts/{id}` | Only when Composio says the account belongs to this binding's user (`not_found` otherwise).                                               |

`user_id`/`entity_id` query parameters are dropped from every call. `allow` and `readOnly` still apply on top (an
execute is a `POST`, so a `readOnly` binding needs an explicit `"POST /tools/execute/..."` rule).

```js
export default async function (req, env) {
  const c = env.CONNECTORS.composio;
  const run = await c.fetch("/tools/execute/GITHUB_GET_THE_AUTHENTICATED_USER", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ arguments: {} }),
  });
  const out = await run.json(); // Composio's { successful, data, error }
  if (out.successful) return Response.json(out.data);
  // Not connected yet: hand the visitor a connect link.
  const link = await c.fetch("/connected_accounts/link", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ auth_config_id: "ac_your_github_config", callback_url: new URL("/", req.url).href }),
  });
  return Response.json({ connect: (await link.json()).redirect_url }, { status: 409 });
}
```

Not covered: Composio triggers, webhooks, MCP servers and sessions (tool router), and Composio's per-org rate limit
(shared by every app using the key; hoard meters each call as a subrequest).

## How a call flows

1. The gateway gives each function invocation a token: an HMAC over (app, deployment), passed to the isolate
   as `HOARD_CONNECTORS_TOKEN`. It authorizes only that deployment's bindings and holds no third-party
   credential.
2. `runtime.js` sends `ANY http://hoard.internal/connectors/<binding>` through the egress proxy, with the token
   and the target path in headers.
3. Go checks, in order:
   1. the token
   2. the deployment's recorded bindings
   3. the app's access policy (`publicData`)
   4. the path (normalized) and the allow rules
   5. for composio connections: the endpoint allowlist and the `user_id` (from the viewer token for `"as":
"viewer"`)
4. Go resolves the connection, with ownership checks. It refreshes OAuth tokens that expire within a minute.
   On a `401` it refreshes once and retries.
5. Go builds `baseUrl + path`, so the host can't change. Its HTTP client:
   - ignores proxy variables
   - refuses private and reserved addresses
   - follows at most 5 redirects, and only same-origin ones under the base path that the rules allow
6. Go adds the credential and streams the response back, capped at 10 MB.

Functions still can't reach private addresses themselves: the egress proxy, `deny_net` and Landlock still apply.

## Core API

Under `/_hoard/api/v1`. Auth is as in `core-api.md` (session + `X-Hoard-CSRF`, or `Authorization: Bearer hrd_…`).
Responses never include secrets, tokens or client secrets.

| Method & path                                 | Who                                 | Body → response                                                                                                                                                                                                                                                                                                                                                                              |
| --------------------------------------------- | ----------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /connectors/presets`                     | member                              | → `{presets, callbackUrl}` (github, slack, linear, google endpoints)                                                                                                                                                                                                                                                                                                                         |
| `GET /connectors/oauth-clients`               | member                              | → `{oauthClients, callbackUrl}` (no secrets)                                                                                                                                                                                                                                                                                                                                                 |
| `PUT /connectors/oauth-clients/{name}`        | org admin                           | `{clientId, clientSecret, preset?, authUrl?, tokenUrl?, baseUrl?, scopes?, options?}` → `201`/`200 {oauthClient, callbackUrl}`. A name matching a preset uses that preset. On update, omitted fields (including the secret) are kept. `options`: `{scopeSeparator?, authParams?, tokenAuth?: "post"\|"basic"}`                                                                               |
| `DELETE /connectors/oauth-clients/{name}`     | org admin                           | → `{ok}`                                                                                                                                                                                                                                                                                                                                                                                     |
| `GET /connectors/connections`                 | member                              | → `{connections}`: org connections plus your own. Admins see every member's too.                                                                                                                                                                                                                                                                                                             |
| `POST /connectors/connections`                | member (`owner`), org admin (`org`) | see below → `201 {connection, authorizeUrl?}`                                                                                                                                                                                                                                                                                                                                                |
| `GET /connectors/connections/{id}`            | can see                             | → `{connection}`                                                                                                                                                                                                                                                                                                                                                                             |
| `PATCH /connectors/connections/{id}`          | manager                             | `{baseUrl?, auth?, secret?, scopes?}` → `{connection}`. A new `secret` resets the status to ready.                                                                                                                                                                                                                                                                                           |
| `DELETE /connectors/connections/{id}`         | manager, or org admin               | → `{ok}`                                                                                                                                                                                                                                                                                                                                                                                     |
| `POST /connectors/connections/{id}/authorize` | manager                             | `{returnTo?}` → `{authorizeUrl}` (reconnect or re-consent)                                                                                                                                                                                                                                                                                                                                   |
| `POST /connectors/connections/{id}/test`      | manager                             | `{method?: GET\|HEAD\|POST, path?: "/"}` → `{ok, status?, error?, durationMs}`. Never returns the body.                                                                                                                                                                                                                                                                                      |
| `GET /connectors/oauth/callback`              | the member who started              | Provider redirect target. Redirects to `returnTo?connection=…&status=connected\|error&error=…`, or answers with a plain-text page.                                                                                                                                                                                                                                                           |
| `GET /apps/{id}/connectors`                   | member                              | → `{deploymentId, deployerId?, publicData, error?, bindings: [{name, connection, allow, readOnly, as?, ok, connectionId?, status?, error?}]}`: the active deployment's bindings, resolved with the runtime's rules (ownership, departed deployer, status). `error` on the root is an app-wide failure (`public_data_not_acknowledged`); `connectionId` only when you may see the connection. |

"Manager" means an org admin for `org` connections, or the owner for `owner` connections. Admins can delete
members' connections but can't read or change their credentials. Members can't see each other's. Writes
(connections and OAuth clients) also return `txid`; the `connections` and `oauth_clients` sync shapes carry the
same metadata live (`core-api.md#live-sync`).

Create bodies:

```jsonc
// secret: Authorization: Bearer <secret> by default
{"name": "linear-main", "scope": "org", "kind": "secret", "baseUrl": "https://api.linear.app",
 "secret": "lin_api_…", "auth": {"type": "header", "header": "Authorization", "prefix": ""}}
// auth.type: "bearer" | "header" ({header, prefix}) | "basic" ({username}; secret = password)

// composio: only the project API key; baseUrl and auth are fixed (PATCH may only replace the secret)
{"name": "composio", "scope": "org", "kind": "composio", "secret": "<Composio project API key>"}

// oauth2: uses the org's OAuth client; baseUrl defaults to the client's
{"name": "github", "scope": "owner", "kind": "oauth2", "oauthClient": "github",
 "scopes": ["repo"], "returnTo": "/connections"}
```

An `oauth2` connection starts `pending`. Open `authorizeUrl` in a browser **signed in to hoard as the same
member**, because the state is bound to that user. The provider redirects to the callback, hoard exchanges the
code (with the PKCE verifier) and the connection becomes `ready`. States are single-use and expire after 10
minutes. Statuses: `ready`, `pending`, `error` (see `lastError`).

### Registering an OAuth app (operator)

Register an app with the provider using the callback URL
`<BASE_URL>/_hoard/api/v1/connectors/oauth/callback`. Then, as an org admin, use Connectors → OAuth apps in
the console, or:

```bash
curl -X PUT "$HOARD/_hoard/api/v1/connectors/oauth-clients/github" -H "Authorization: Bearer $KEY" \
  -H 'Content-Type: application/json' -d '{"clientId":"…","clientSecret":"…","scopes":["read:user","repo"]}'
```

Preset notes:

| Provider | Notes                                                                                                              |
| -------- | ------------------------------------------------------------------------------------------------------------------ |
| GitHub   | OAuth apps issue non-expiring tokens; GitHub Apps' user tokens refresh.                                            |
| Slack    | `scope` gives a bot token; comma-separated scopes.                                                                 |
| Linear   | Comma-separated scopes.                                                                                            |
| Google   | Sends `access_type=offline&prompt=consent` so a refresh token is issued. Base URL is `https://www.googleapis.com`. |

## Console

- **Connectors** (sidebar): org connections (admins create, test, replace the secret, delete), OAuth apps
  (admins register GitHub/Slack/Linear/Google or a custom provider; the callback URL is shown with a copy
  button), and for admins the members' own connections (metadata only, delete).
- **Account → My connections:** your owner connections in the active org. Add a key, or "Sign in with OAuth"
  through one of the org's OAuth apps; the browser returns to the same page with the result.
- **App page → Connectors:** the active deployment's bindings and whether each resolves right now.
- A secret is typed once and never shown again, to anyone.

## Configuration

| Env                        | Default                        |                                                                                                                                                                                                                                                    |
| -------------------------- | ------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `HOARD_SECRET`             | `DATA_DIR/hoard.secret`        | At least 16 characters. Derives the encryption key. Back it up with the database.                                                                                                                                                                  |
| `CONNECTORS_ALLOW_PRIVATE` | off                            | **Dev and tests only.** `1` lets connections use `http://` base URLs and reach loopback and private addresses (the e2e uses this for its fake upstream). In production it would let any org admin aim a credentialed proxy at hoard's own network. |
| `COMPOSIO_BASE_URL`        | `https://backend.composio.dev` | Origin every `composio` connection is pinned to (`/api/v3.1` is appended). Change it only for tests (a fake Composio) or a relay you run; a private address also needs `CONNECTORS_ALLOW_PRIVATE=1`.                                               |

## Tests

- `go test ./internal/connectors` covers:
  - encryption round-trip
  - manifest validation and allow rules
  - path normalization and host pinning
  - same-origin-only redirects
  - ownership (member Y's deployment can't use member X's connection)
  - the public-data rule
  - an OAuth flow against a fake provider (PKCE, state bound to the user, refresh on expiry and on 401, revoked
    refresh)
  - Composio: the endpoint allowlist, forced `user_id` (app and viewer), viewer tokens bound to app, deployment
    and request lifetime, other users' accounts refused (`composio_test.go`, fake Composio)
- `scripts/e2e-connectors.sh` builds the real binary with edge-runtime, deploys a function that calls
  `env.CONNECTORS.demo.fetch("/me")` against a fake upstream on loopback, and asserts the upstream saw the
  credential while the function never did. It then points `COMPOSIO_BASE_URL` at a fake Composio and calls a
  protected app as a signed-in visitor through the Access handshake (`as` app and viewer, connect link, refused
  endpoints, viewer token hidden from the function).

## Not yet

- **Consent for viewer bindings:** a visitor of a protected app is acted for without a hoard consent page;
  Composio's connect link is the consent for each account.
- **Remote MCP** (`kind: "mcp"`, `callTool`/`listTools`): the schema, API and JS seam are reserved.
- **`env.AI`:** an org BYOK model key proxied the same way, with per-app budgets.
- **Smarter limits:** per-connection rate limits, a per-invocation call cap, and GraphQL operation-type
  checks for `readOnly`.
