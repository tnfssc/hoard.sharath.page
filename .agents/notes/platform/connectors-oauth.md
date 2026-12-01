---
name: connectors-oauth
description: Agent decision 2026-12-02 — generic OAuth2 code + PKCE for connectors: org-registered clients with github/slack/linear/google presets, state bound to the starting user, callback on the core API, refresh on expiry and on 401, failure states.
---

# OAuth2 connections

**Status:** agent decision, built 2026-12-02 (`server/internal/connectors/oauth.go`, `api.go`).
Tested against a fake provider in `oauth_test.go`; not yet tried against a real provider.

- **Clients:** org admins register them with `PUT /connectors/oauth-clients/{name}`. They're stored in
  `connector_oauth_clients` with the client secret sealed.
  - Presets (`github`, `slack`, `linear`, `google`) supply only endpoints, default scopes and quirks:
    - Slack and Linear join scopes with commas.
    - Google sends `access_type=offline&prompt=consent`.
  - The operator always brings the client id and secret. No hosted broker: self-host first.
- **Flow:** creating an `oauth2` connection makes it `pending` and returns `authorizeUrl` (S256 PKCE, a 32-byte
  state).
  - `connector_oauth_states` stores the state hashed and the verifier sealed. It is single-use with a 10-minute
    TTL, and expired rows are swept on each new flow.
  - The callback is `GET /_hoard/api/v1/connectors/oauth/callback` on the control host. The session cookie is
    Lax, so it arrives on the provider's top-level redirect.
  - The callback requires the **same user** who started the flow. This stops someone attaching their account
    to another member's connection, or tricking a member into it. A CLI-started flow must be finished in a
    browser signed in as that user.
  - The token request uses `client_secret_post` by default (`options.tokenAuth: "basic"` is optional) and sends
    `Accept: application/json`.
  - Replies parsed: JSON, form-encoded (GitHub without Accept), and Slack's `{ok:false}`.
- **Refresh:**
  - Before a call, when the token expires within 1 minute.
  - Once after an upstream `401`. The request body is buffered (≤ 10 MB) so the retry can resend it.
  - There's a per-connection mutex, and the connection is re-read after taking it, so concurrent calls refresh
    once.
  - A missing new refresh token keeps the old one.
  - A refused refresh sets `status=error` with `last_error`, and calls get `connection_error`.
  - A failed re-authorize leaves a `ready` connection `ready`.
- **returnTo:** must be a same-origin path (no `//`, no scheme). The callback redirects with
  `connection`, `status` and `error` query params, so a future console page can show the result.
