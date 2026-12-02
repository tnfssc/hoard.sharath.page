---
name: connectors-runtime-proxy
description: Verified 2026-12-02 — how env.CONNECTORS.<name>.fetch reaches the upstream API without the token entering the isolate: per-deployment HMAC token, hoard.internal/connectors, check order, host pinning, redirect and size rules, metering.
---

# Connector calls at runtime

**Status:** agent decision, built 2026-12-02 (`server/internal/connectors/proxy.go`, `edge/js/user/runtime.js`).
Verified by `go test ./internal/connectors` and `scripts/e2e-connectors.sh`.

- **Token:** the gateway puts `egress.Signer.ConnectorsToken(app, deploy)` (`<app>.<dep>.<hmac>`, per-process
  key) in `edge.Call`. The main service passes it to the worker as env `HOARD_CONNECTORS_TOKEN`.
  - It is per deployment, not per app, so an isolate of an old version still applies *its* `hoard.json` and
    deployer while a redeploy rolls out.
  - It carries no third-party credential.
- **Shim:** `env.CONNECTORS` is a Proxy, so any name yields a binding and the server rejects undeclared ones
  with the list of declared names.
  - `fetch` sends `ANY http://hoard.internal/connectors/<binding>` via `originalFetch`, which goes through the
    egress proxy to its internal host. The target path travels in `X-Hoard-Connector-Path`, never in the URL,
    so ServeMux can't clean or redirect it.
  - Responses carrying `X-Hoard-Connector-Error` become a thrown `ConnectorError {connector, code, status}`.
- **Check order in Go:**
  1. token
  2. deployment bindings (10 s cache)
  3. binding declared
  4. app policy vs `publicData`, re-checked per call
  5. `cleanPath`: single leading `/`, no `.`/`..`, no `//`, no `%2F`/`%5C`
  6. allow rules
  7. resolve the connection (ownership)
  8. body ≤ 10 MB
  9. composio only: `user_id` (viewer token for `as: viewer`), endpoint allowlist and body/query rewrite,
     connected-account owner check (`composio.go`)
  10. credential (decrypt)
- **Viewer token:** for signed-in visitors of protected apps the gateway mints a per-request token
  (`BeginViewer`, revoked when `serveFunction` returns) → `X-Hoard-Viewer-Token` → main service → worker request;
  `runtime.js` removes it from the `Request` user code gets and attaches it to connector calls while that
  request runs. Bound to app + deployment.
- **Composio pinning:** base is always `COMPOSIO_BASE_URL/api/v3.1` from config, whatever the row's `base_url`
  says; client `x-api-key`/`x-user-api-key`/`x-org-api-key`/`x-org-id`/`x-project-id` are dropped.
- **Pinning:**
  - The upstream URL is always `baseUrl + path`.
  - The client has `Proxy: nil` and its own dialer, which refuses non-public IPs via `egress.Allowed` unless
    `CONNECTORS_ALLOW_PRIVATE=1`.
  - Redirects: at most 5, same scheme+host only, under the base path, and allowed by the rules. Anything else
    is `redirect_blocked`, and the other host is never contacted.
- **Headers:**
  - Dropped from the function: `Authorization`, `Cookie`, `Host`, `X-Forwarded-*`, `X-Hoard-*`.
  - Dropped from upstream responses: `Set-Cookie`, hop-by-hop, `X-Hoard-*` (so an upstream can't spoof
    `ConnectorError`).
  - The edge-runtime `SupabaseEdgeRuntime … ref=` UA stamp is cut.
- **Size:** a declared `Content-Length` over 10 MB gets `response_too_large`. A streamed body is cut at 10 MB
  by aborting the handler, so the function sees a failed read, not a short body.
- **Metering:** each call that got an upstream response counts as 1 `subrequests` and its bytes as
  `egress_bytes`, via `metering.Meter.Add`. The egress proxy doesn't count internal-host traffic.
  `connections.last_used_at` is written at most once a minute per connection.
- **Cost:** a function making ~6 connector calls exceeded the 10 ms default CPU on a cold isolate in e2e (default now 50 ms, decision-cpu-50ms.md). The
  e2e raises `DEFAULT_QUOTA_CPU_MS_PER_REQUEST` to 200.
