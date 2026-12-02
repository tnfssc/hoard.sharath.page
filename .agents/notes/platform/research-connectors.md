---
name: research-connectors
description: Research (verified 2026-12-01) on app connectors — how Claude artifacts, ChatGPT apps and MCP Apps pick credentials, OSS peers, self-hostable OAuth brokers, and a proposed owner/org/viewer connector design with env.CONNECTORS and env.AI bindings.
---

# Connectors for platform apps: research and proposal

> **Superseded in part (2026-12-02):** the user chose Composio for OAuth connectors and the self-built OAuth
> broker was removed (`decision-composio-connectors.md`). Section 3's "Composio … not usable" reflected a
> self-host-only constraint the user has since relaxed.

Verified 2026-12-01 against vendor docs, specs and `gh` repo metadata. Claims marked *unverified* weren't
confirmed from a primary source. The proposal at the end is the agent's; the user hasn't decided anything.

## 1. How the big hosts do it

All three hosts work the same way. The host holds per-user OAuth tokens and proxies calls. The sandboxed page
never sees a token. The viewer consents before the first call.

- **Claude artifacts** ([code artifacts doc](https://code.claude.com/docs/en/artifacts),
  [share](https://support.claude.com/en/articles/9547008-share-artifacts),
  [artifacts](https://support.claude.com/en/articles/9487310-what-are-artifacts-and-how-do-i-use-them),
  [blog](https://claude.com/blog/claude-powered-artifacts)):
  - **Viewer's connectors by default.** "the call uses the account of the person viewing the page, not the
    account of the person who published it", and "The page never sees anyone's credentials; claude.ai makes the
    calls on the page's behalf". Side-effect actions run as whoever clicks.
  - **Consent:** claude.ai asks each viewer before the page's first connector call. A viewer who declines, or
    who hasn't connected the app, sees the page without its live sections. Publishing a page that declares new
    runtime capabilities asks the author first.
  - **Exception:** Claude Data "live sharing" dashboards show org members results from the **sharer's**
    connection. This owner mode is opt-in.
  - **Anonymous or outside-org viewers** get no connector calls and no Claude calls.
  - **Billing:** Claude calls count against the viewer's own plan ("no cost to you").
  - **Storage:** per-viewer private storage, plus shared storage behind a warning.
  - **Sandbox:** pages run on `*.claudeusercontent.com` with a strict CSP (fetch to own origin only).
  - *Unverified:* the JS API names (`window.claude.complete`, `window.storage`) appear only in third-party
    write-ups.
- **ChatGPT Apps SDK** ([auth](https://developers.openai.com/apps-sdk/build/auth),
  [reference](https://developers.openai.com/apps-sdk/reference)):
  - An app is an MCP server plus an optional UI in a sandboxed iframe that talks JSON-RPC over postMessage.
    The UI calls `tools/call`; `window.openai.callTool` is a legacy alias.
  - **Auth:** OAuth 2.1 + PKCE for each ChatGPT user. The MCP server is the resource server. Client
    registration prefers CIMD, then DCR.
  - **Billing:** the developer pays for their own server. Model-cost attribution isn't documented (*unverified*).
- **MCP Apps** (SEP-1865, `io.modelcontextprotocol/ui`):
  - **Status:** stable spec dated 2026-01-26 ([spec](https://github.com/modelcontextprotocol/ext-apps)). ChatGPT
    endorses it.
  - **UI resources:** `ui://` resources with mime `text/html;profile=mcp-app`, linked from a tool via
    `_meta.ui.resourceUri`.
  - **Tool visibility:** `["model","app"]`. App-only tools are hidden from the model but callable by the UI. The
    host MUST reject UI calls to tools without `app` visibility.
  - **Sandbox:** web hosts MUST double-iframe, with the sandbox proxy on a different origin. CSP is built from
    the declared `connectDomains`/`resourceDomains`.
  - **Auth:** not defined by the extension. The host holds the tokens.
- **MCP authorization** ([latest = 2026-07-28](https://modelcontextprotocol.io/specification/latest/basic/authorization),
  [changelog](https://modelcontextprotocol.io/specification/2026-07-28/changelog)):
  - OAuth 2.1, RFC 9728 protected-resource metadata, PKCE, and RFC 8707 `resource`.
  - Client registration: **CIMD is SHOULD; DCR is deprecated** in 2026-07-28.
  - Token passthrough is banned (audience must match).
  - Sampling is deprecated.

## 2. OSS and adjacent products (owner vs viewer)

- **LibreChat** (MIT, very active): artifacts + MCP with **per-user** MCP OAuth. "Your OAuth tokens … are
  never used for anyone else". [docs](https://www.librechat.ai/docs/features/mcp)
- **Open WebUI** (custom BSD+branding licence, not OSI): artifacts + MCP, per-user OAuth 2.1. Known flaw: a
  tool fails if the user never connected. Lesson: prompt the user to connect before the first call.
  [docs](https://docs.openwebui.com/features/extensibility/mcp)
- **e2b Fragments, `vercel/chatbot`**: artifacts with no connector model. Open-artifacts projects are dead.
- **Windmill** (AGPL/EE): "Apps are executed on behalf of publishers". Each app gets an auto-generated
  **policy** that whitelists which runnables and inputs viewers may call. Viewer resources are opt-in.
  [public apps](https://www.windmill.dev/docs/apps/public_apps)
- **n8n** (fair-code): shared credentials, plus Enterprise **end-user credentials**. The admin defines a
  template, and each user connects their own account, which is resolved per triggering user.
  [docs](https://docs.n8n.io/administer/manage-credentials/end-user-credentials)
- **Retool** (closed): the exact toggle is "Share OAuth2.0 credentials between users" (off = per-user token).
  Workflows require shared credentials. Authenticated resources don't work in public apps.
  [docs](https://docs.retool.com/data-sources/guides/authentication/api)
  **ToolJet** (AGPL) has the same switch, "Authentication required for all users".
  **Budibase** (GPL) binds per-user SSO tokens, and its 2026 CVEs leaked those tokens to builders. Never
  expose a viewer token to anything another user can read.
- **Val Town** (closed): public HTTP vals run with the **owner's** env secrets for every visitor. To use their
  own credentials, a viewer must remix the val. [docs](https://docs.val.town/reference/environment-variables/)
- **MixOS** (MPL-2.0, tiny): the closest peer to us. It has admin-shared connectors plus `userScoped` ones
  that each user connects, encrypted under separate keys. [repo](https://github.com/mixoshq/mixos)

**Consensus:** the mode is chosen per connector binding, not per platform. Shared/owner credentials are the
default in internal-tool builders, and viewer OAuth is the default in AI hosts. Anonymous viewers never reach
credentialed data.

## 3. Connector infrastructure we could run

- **Nango** (ELv2, very active):
  - Free self-host is "for hobby projects", **Auth + Proxy only**. It has no MCP server, syncs or tools
    ([table](https://nango.dev/docs/guides/platform/self-hosting.md)). Enterprise self-host is paid.
  - ELv2 forbids offering Nango as a managed service, which is a grey area if our platform is hosted for
    others.
  - It's a Node + Postgres sidecar. Its `providers.yaml` (1,500+ APIs) is useful as reference.
- **Composio, Arcade, Pipedream Connect, Paragon, Merge, Unified, Auth0 Token Vault:** cloud-only, or
  self-host only with an enterprise contract. Not usable.
- **Smithery Connect** shut down on 2026-10-31 ([notice](https://smithery.ai/future)).
- **Klavis:** repo archived (verified via `gh`).
- **Activepieces pieces** (MIT outside `packages/ee`): about 750 TS integrations. They need a
  pieces-framework shim, so they're good reference code but not a vault.
- **Building blocks for our TS stack:**
  - `arctic` (MIT): OAuth2 provider clients.
  - `@modelcontextprotocol/sdk` (client OAuth with CIMD, `clientMetadataUrl`).
  - `cloudflare/workers-oauth-provider` (MIT): use it if we expose our own MCP server.
  - Better Auth `linkSocial` + `getAccessToken`, which handles refresh. Its client `getAccessToken` hands raw
    tokens to the browser, so keep connector tokens out of login accounts.
- **Vendor remote MCP servers** (agent-checked via `.well-known`):
  - **No app registration needed:** Linear `mcp.linear.app/mcp` and Notion `mcp.notion.com/mcp` (CIMD + DCR),
    and Atlassian (DCR).
  - **Operator must register an OAuth app** (BYO client id/secret): GitHub `api.githubcopilot.com/mcp/`, Slack
    `mcp.slack.com/mcp` (must be a published or internal Slack app,
    [docs](https://docs.slack.dev/ai/slack-mcp-server/)), and Google Workspace `gmailmcp.googleapis.com/mcp/v1`
    etc. ([docs](https://developers.google.com/workspace/guides/configure-mcp-servers)).
  - **Gmail caveat:** restricted scopes need Google verification for external users. Self-hosters will use
    Internal Workspace apps or testing mode (from memory, *unverified* here).

## 4. Proposal

### Who a binding runs as

Each connector **binding** in the app manifest declares who it runs as.

- **`org`:** a connection owned by the org (bot token, service account, API key, or an admin's OAuth). It
  survives people leaving and suits team dashboards. This is the default for org apps.
- **`owner`:** the deploying user's personal connection. It suits personal apps. The app breaks when the owner
  leaves or revokes.
- **`viewer`:** each viewer's own connection, like Claude.
  - It needs a known viewer, so only Access-protected apps can use it.
  - Before the first call, the platform shows a consent page **on the platform origin, not in the app**. The
    page names the app, the connector, and the scopes or tools.
  - Grants are stored per (viewer, app, binding) and are revocable from the account page.

```json
{
  "connectors": {
    "linear": { "provider": "linear", "as": "org", "access": "read", "allow": ["POST /graphql"] },
    "slack":  { "provider": "slack",  "as": "viewer", "scopes": ["channels:read"] },
    "notion": { "mcp": "https://mcp.notion.com/mcp", "as": "owner", "tools": ["search", "fetch"] }
  },
  "ai": { "dailyBudgetUsd": 2 }
}
```

### Deploying

- The deployer binds each `org`/`owner` binding to a concrete connection. Unbound bindings throw
  `ConnectorNotBound`.
- A redeploy that widens scopes, tools or allow rules asks again, as Claude does for new capabilities.
- An `owner`/`org` binding on a **public** app exposes that data to the internet. That needs an explicit
  acknowledgement and is read-only by default.

### Runtime: tokens never enter the isolate

This mirrors today's KV shim (`runtime/supervisor.js`).

- **What the app code calls:**
  - `env.CONNECTORS.linear.fetch(path, init)`.
  - For MCP-backed bindings, `env.CONNECTORS.notion.callTool(name, args)` and `listTools()`.
- **What the shim does:** it forwards the call to a loopback connector service with an HMAC token over
  (tenant, app, version, binding), plus a signed viewer id.
- **The viewer id:**
  - The front proxy sets it per request from the Access session.
  - The shim strips it from the `Request` before user code sees it.
  - It must be per request, not per isolate, because loaded workers are cached per script@version.
- **What the connector service does:**
  1. Resolves the grant.
  2. Refreshes the token.
  3. Injects `Authorization`.
  4. Pins the host to the provider's API base, so a token can't be sent elsewhere.
  5. Enforces the manifest allow rules: method/path, GraphQL operation type for `read`, MCP tool allowlist.
  6. Rate-limits per app and per viewer, strips `set-cookie`, and logs the call to app logs.
- **Why the rules matter:** the function is the policy (Windmill model), and vibe-coded apps tend to write a
  generic pass-through endpoint. Manifest allow rules cap the damage.
- **Browser-side calls** (Claude style, e.g. `fetch("/_connectors/slack/...")` from static HTML) only make
  sense for `viewer` bindings. Defer them.
- **Origins:** viewer bindings require per-app origins (planned hostnames). On the current shared origin, any
  app's JS could drive another app's endpoints with the viewer's cookies.

### `env.AI`, billed to the owner

Billing to the viewer (Claude's model) needs viewer accounts with credits. Skip it.

1. **Org BYOK:** an AI connector holding an Anthropic, OpenAI, OpenRouter or any OpenAI-compatible key (local
   Ollama included).
   - `env.AI.run({ model?, messages, max_tokens })` is proxied the same way as connectors, with the org's
     default model.
   - Per-app daily budget, plus per-viewer and per-IP rate limits.
   - Usage rows feed future metering.
2. **Operator key + credits charged to the org's plan:** the same binding, but it needs the metering and
   billing work. Do it later.

Public apps with `env.AI` are a cost-abuse risk. Require a budget and default to Access-protected.

### Minimal v1

- **Connection types:**
  - API-key or bot-token connections (Linear key, Slack bot token, GitHub PAT, AI keys), with `as: org|owner`.
  - Generic OAuth2 with operator-registered clients for GitHub, Slack, Google and Linear (`arctic` + an
    encrypted `connections` table).
  - Remote MCP via `@modelcontextprotocol/sdk` client auth (CIMD first; Linear and Notion work with zero
    setup).
- **Runtime:** `env.CONNECTORS` and `env.AI` through the loopback proxy, with manifest allow rules and per-app
  logs.
- **Deferred:** `viewer` bindings until Access exposes viewer identity and apps have their own hostnames. Nango
  stays an optional sidecar if the long tail of providers matters.
