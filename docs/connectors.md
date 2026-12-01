# Connectors

Connectors let an app's functions call third-party APIs (Slack, Linear, GitHub, Google, any REST API) with
credentials that hoard holds. A function calls `env.CONNECTORS.<name>.fetch(path, init)`. hoard adds the
credential, sends the request to the connection's base URL and streams the answer back. The token never enters
the function's isolate. Source: `server/internal/connectors`.

## Concepts

- **Connection:** a stored credential plus the API base URL it is valid for.
  - `secret`: an API key, personal access token, bot token or custom header (Linear API keys, GitHub PATs, Slack
    bot tokens, any REST API).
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
| `.connection`       | `org:<name>` or `owner:<name>` (`viewer:` is reserved, see "Not yet").                                                                                                                                                                                                                                                                                                                                          |
| `.allow`            | Optional rules `"METHOD /path"`. Method is `GET` `HEAD` `POST` `PUT` `PATCH` `DELETE` `OPTIONS` or `*`. A path matches itself and everything below it, on segment boundaries: `/repos` matches `/repos/a` but not `/repository`. A trailing `*` makes it a raw prefix: `/search*`. `GET` also allows `HEAD`. Without rules, every path is allowed.                                                              |
| `.readOnly`         | Only `GET`/`HEAD`, except calls that match a rule naming their method explicitly. For example, `"POST /graphql"` keeps a read-only GraphQL binding usable; GraphQL mutations aren't detected.                                                                                                                                                                                                                   |
| `publicData`        | Required (`true`) when the app has no access policy (`{"mode":"public"}`, the default) and declares connectors: anyone on the internet can read what the functions return. It is checked at deploy time **and** on every call, so switching a protected app to public later stops its connector calls until it is redeployed with the acknowledgement. Any policy mode other than `public` counts as protected. |

Other top-level keys belong to other features and are ignored. Unknown keys inside a binding are rejected, to
catch typos.

**Deploy errors** (HTTP 400, `{"error":{"code","message"}}`):

| Code                   | Cause                                                                                        |
| ---------------------- | -------------------------------------------------------------------------------------------- |
| `invalid_manifest`     | Bad JSON, bad names, bad refs or bad rules.                                                  |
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

**Metering:** each call that reaches the upstream counts as one subrequest in `usage_daily`. Bytes in both
directions count as egress.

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

| Method & path                                 | Who                                 | Body → response                                                                                                                                                                                                                                                                                                                                                                         |
| --------------------------------------------- | ----------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /connectors/presets`                     | member                              | → `{presets, callbackUrl}` (github, slack, linear, google endpoints)                                                                                                                                                                                                                                                                                                                    |
| `GET /connectors/oauth-clients`               | member                              | → `{oauthClients, callbackUrl}` (no secrets)                                                                                                                                                                                                                                                                                                                                            |
| `PUT /connectors/oauth-clients/{name}`        | org admin                           | `{clientId, clientSecret, preset?, authUrl?, tokenUrl?, baseUrl?, scopes?, options?}` → `201`/`200 {oauthClient, callbackUrl}`. A name matching a preset uses that preset. On update, omitted fields (including the secret) are kept. `options`: `{scopeSeparator?, authParams?, tokenAuth?: "post"\|"basic"}`                                                                          |
| `DELETE /connectors/oauth-clients/{name}`     | org admin                           | → `{ok}`                                                                                                                                                                                                                                                                                                                                                                                |
| `GET /connectors/connections`                 | member                              | → `{connections}`: org connections plus your own. Admins see every member's too.                                                                                                                                                                                                                                                                                                        |
| `POST /connectors/connections`                | member (`owner`), org admin (`org`) | see below → `201 {connection, authorizeUrl?}`                                                                                                                                                                                                                                                                                                                                           |
| `GET /connectors/connections/{id}`            | can see                             | → `{connection}`                                                                                                                                                                                                                                                                                                                                                                        |
| `PATCH /connectors/connections/{id}`          | manager                             | `{baseUrl?, auth?, secret?, scopes?}` → `{connection}`. A new `secret` resets the status to ready.                                                                                                                                                                                                                                                                                      |
| `DELETE /connectors/connections/{id}`         | manager, or org admin               | → `{ok}`                                                                                                                                                                                                                                                                                                                                                                                |
| `POST /connectors/connections/{id}/authorize` | manager                             | `{returnTo?}` → `{authorizeUrl}` (reconnect or re-consent)                                                                                                                                                                                                                                                                                                                              |
| `POST /connectors/connections/{id}/test`      | manager                             | `{method?: GET\|HEAD\|POST, path?: "/"}` → `{ok, status?, error?, durationMs}`. Never returns the body.                                                                                                                                                                                                                                                                                 |
| `GET /connectors/oauth/callback`              | the member who started              | Provider redirect target. Redirects to `returnTo?connection=…&status=connected\|error&error=…`, or answers with a plain-text page.                                                                                                                                                                                                                                                      |
| `GET /apps/{id}/connectors`                   | member                              | → `{deploymentId, deployerId?, publicData, error?, bindings: [{name, connection, allow, readOnly, ok, connectionId?, status?, error?}]}`: the active deployment's bindings, resolved with the runtime's rules (ownership, departed deployer, status). `error` on the root is an app-wide failure (`public_data_not_acknowledged`); `connectionId` only when you may see the connection. |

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

| Env                        | Default                 |                                                                                                                                                                                                                                                    |
| -------------------------- | ----------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `HOARD_SECRET`             | `DATA_DIR/hoard.secret` | At least 16 characters. Derives the encryption key. Back it up with the database.                                                                                                                                                                  |
| `CONNECTORS_ALLOW_PRIVATE` | off                     | **Dev and tests only.** `1` lets connections use `http://` base URLs and reach loopback and private addresses (the e2e uses this for its fake upstream). In production it would let any org admin aim a credentialed proxy at hoard's own network. |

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
- `scripts/e2e-connectors.sh` builds the real binary with edge-runtime, deploys a function that calls
  `env.CONNECTORS.demo.fetch("/me")` against a fake upstream on loopback, and asserts the upstream saw the
  credential while the function never did.

## Not yet

- **Viewer connections** (`viewer:`): each visitor's own account, with a consent page. They need Access to
  expose viewer identity per request, and per-app origins.
- **Remote MCP** (`kind: "mcp"`, `callTool`/`listTools`): the schema, API and JS seam are reserved.
- **`env.AI`:** an org BYOK model key proxied the same way, with per-app budgets.
- **Smarter limits:** per-connection rate limits, a per-invocation call cap, and GraphQL operation-type
  checks for `readOnly`.
