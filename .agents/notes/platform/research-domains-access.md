---
name: research-domains-access
description: Research + experiments (2026-12-01/02) on app hostnames, TLS (Cloudflare Tunnel, Caddy on-demand, DNS-01), local dev domains and a Cloudflare-Access-style gateway with per-host sessions. Recommends flat one-level app labels and a built-in gateway.
---

# Domains, TLS and Access for hoard apps

Verified 2026-12-01/02. **T** = tested here, **R** = read in the linked primary source. Prototype:
`.tmp/research-domains/exp/` (`compose.yml`, `Caddyfile`, `server.mjs`, `handshake.sh`).

## Recommendation

> **Superseded for hostnames (2026-12-02):** the user chose nested `<app>.<org>.<APPS_DOMAIN>` by default, with a
> flat `<app>--<org>` option for free-plan Cloudflare (`decision-nested-org-hostnames.md`). Labels are per org,
> not global. The cost analysis below still holds; updated sources in `research-cloudflare-nested-tls.md`.

- **Hostnames: flat, one level.** App host = `<label>.<APPS_DOMAIN>`, with label `<app>-<org>` or a random slug,
  unique in the DB. The gateway looks up the whole label and never parses it. Reserve control-plane names.
  Don't put `--` at positions 3–4 (reserved for IDNA-style labels; believed rejected by LE, unverified). Max 63 chars.
  - This replaces the brief's "wildcard per org" (`todo.acme.base`). Through Cloudflare, nested names cost money,
    and they give no isolation benefit (see the costs below). An "org" becomes a label suffix, not a DNS level.
    **User should confirm.**
  - **`APPS_DOMAIN` must be a zone apex on CF Free.** A dedicated zone (`hoardapps.dev`) is best: one level is
    covered free, and tenants are cross-site to the control plane. Fallback: share the user's zone (`*.example.com`
    apps, control plane `hoard.example.com`). Explicit DNS records override the wildcard, so existing subdomains
    keep working.
    [CF wildcard DNS](https://developers.cloudflare.com/dns/manage-dns-records/reference/wildcard-dns-records/)
  - `*.apps.example.com` is two levels below the apex, so it needs ACM ($10/mo) plus a manually ordered cert.
- **TLS modes** (the binary only speaks HTTP; TLS is outside it):
  1. **Cloudflare Tunnel (user's default).** Plain HTTP to cloudflared, no ACME at all.
  2. **Direct self-host.** Caddy sidecar in the Docker image with **on-demand TLS + `ask`** pointing at our app.
     Option: an xcaddy build with a caddy-dns module for one DNS-01 wildcard `*.APPS_DOMAIN`, when there are
     more than about 50 new apps per week.
  3. **Behind any other proxy.** HTTP, trust `X-Forwarded-*` from a configured proxy CIDR only.
- **Access: build it into the control plane** (Pomerium-style per-host callback). Don't run
  Authelia/oauth2-proxy/authentik. Optional mode: verify `Cf-Access-Jwt-Assertion` when the user puts CF Access in
  front.

## Why not nested `*.org.base`

- **CF Universal SSL** covers only the apex and first-level names. Even `x.hoard.example.com` is uncovered
  ([limits](https://developers.cloudflare.com/ssl/edge-certificates/universal-ssl/limitations/), R).
  - The tunnel docs say multi-level tunnel hostnames need an Advanced Certificate
    ([errors](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/troubleshoot-tunnels/common-errors/), R).
  - **Total TLS does not issue for Tunnel hostnames**
    ([Total TLS](https://developers.cloudflare.com/ssl/edge-certificates/additional-options/total-tls/), R).
  - So nested names mean ACM at $10/mo, plus a manual `*.acme.base` cert per org. Each cert holds up to 50
    names, and each wildcard covers one level
    ([ACM](https://developers.cloudflare.com/ssl/edge-certificates/advanced-certificate-manager/), R).
  - Setting up a subdomain as its own zone is Enterprise-only; partial (CNAME) setup needs Business or higher (R).
- **CF Access** wildcard apps cover exactly one level
  ([app paths](https://developers.cloudflare.com/cloudflare-one/access-controls/policies/app-paths/), R).
- **Let's Encrypt** needs DNS-01 for each org wildcard, i.e. a DNS API token per deployment.
- **Cookies are worse.** Tested in Chrome 150 and Firefox 151: `Domain=acme.localhost` set by one org app is
  accepted and sent to its sibling apps (T). Nested names give orgs a shared cookie parent that apps can toss into.

## TLS options compared (direct self-host)

| Option | Wildcard / nested | Custom build | Notes |
|---|---|---|---|
| Caddy on-demand (`tls { on_demand }` + `on_demand_tls { ask … }`) | Per-host certs at any depth (T) | No | `ask` gets `GET ?domain=<host>`; any 2xx allows. JSON `ask` is deprecated in favour of `permission http`; the Caddyfile `ask` still works. Caddy v2.11.9 ([options](https://caddyserver.com/docs/caddyfile/options), [ondemand.go](https://github.com/caddyserver/caddy/blob/master/modules/caddytls/ondemand.go)) |
| Caddy DNS-01 (`acme_dns <provider>`) | Wildcards, any level | xcaddy + [caddy-dns](https://github.com/caddy-dns) module (~108 providers; libdns 1.0 broke older modules in 2.10) | Since 2.10, a managed wildcard is used for its subdomains automatically; `prefer_wildcard` was removed ([2.10.0](https://github.com/caddyserver/caddy/releases/tag/v2.10.0)) |
| Traefik v3.8 | Wildcard via DNS-01; [lego's ~237 providers](https://go-acme.github.io/lego/dns/) built in | No | **No on-demand TLS** ([#3652](https://github.com/traefik/traefik/issues/3652) open). Every host needs a router, so it's poor for dynamic hosts. |
| ACME in-app | Go [certmagic](https://github.com/caddyserver/certmagic) does on-demand + DNS-01 + ARI; Go `autocert` has no DNS-01 | n/a | Node [acme-client](https://github.com/publishlab/node-acme-client) last released 2024-07; greenlock is dead; Bun has no ACME. Not viable for a TS/Bun binary. |

- **Let's Encrypt limits** ([rate limits](https://letsencrypt.org/docs/rate-limits/), R):
  - 50 new certs per registered domain per 7 days, refilling about 1 every 202 min, across all accounts.
  - 300 new orders per account per 3h. 5 duplicates per week.
  - 5 failed authorizations per host per hour; 1,152 consecutive failures pauses that account for the host.
  - ARI renewals are exempt from all limits.
  - Consequence for on-demand: about 7 new app hosts per day in steady state, burst 50. Renewals are free.
- **Let's Encrypt changes:** limits moved to token buckets in 2025. OCSP ended 2025-08-06. The 6-day `shortlived`
  profile went GA 2026-01-15. The default lifetime drops to 64 days on 2027-02-10, then 45 days on 2028-02-16
  ([64-day](https://letsencrypt.org/2026/10/07/64-day-certs), R). DNS-PERSIST-01 is not in production as of
  June 2026 (R; status after that unverified).
- **PSL:** listing `APPS_DOMAIN` would give every app its own limit and cross-site isolation. But the PSL rejects
  entries made to dodge rate limits, needs 2+ years of registration, and has no SLA
  ([guidelines](https://github.com/publicsuffix/list/wiki/Guidelines)). Not a default.
- **ZeroSSL fallback:** Caddy adds it only when an email is configured
  ([automation.go](https://github.com/caddyserver/caddy/blob/master/modules/caddytls/automation.go), R). Its real
  free limits are unverified.
- **The `ask` endpoint must deny unknown hosts.** Otherwise anyone pointing DNS at the box, or sending random SNI,
  burns the rate limit. Tested: `evil.localhost` got a TLS alert and no cert.
- **Behind the CF orange-cloud proxy without a tunnel:**
  - TLS-ALPN-01 can't work, because CF terminates TLS.
  - HTTP-01 works only with Always-Use-HTTPS bypassed for `/.well-known/acme-challenge/` (community reports, no
    CF doc).
  - Better: use a tunnel, or a [CF Origin CA](https://developers.cloudflare.com/ssl/origin-configuration/origin-ca/)
    cert (15 years, up to 200 SANs, trusted only by CF).

## Cloudflare Tunnel specifics (R)

- **Routing:**
  - Use a proxied DNS `*` record at the apps zone apex, CNAMEd to `<tunnel-uuid>.cfargotunnel.com`, with ingress
    `hostname: "*.example.com"` → `http://hoard:PORT`.
  - cloudflared matches by suffix, and the Host header passes through unchanged
    ([config file](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/do-more-with-tunnels/local-management/configuration-file/),
    [ingress.go](https://github.com/cloudflare/cloudflared/blob/master/ingress/ingress.go)).
  - Wildcards in dashboard-managed tunnels are undocumented, so use a config file or the API and create the
    CNAME yourself.
  - A plain `http://` service needs no `noTLSVerify`.
- **Headers:**
  - Client IP: use `CF-Connecting-IP` (trust it only when the request comes from cloudflared). `X-Forwarded-For`
    is appendable by the client.
  - `X-Forwarded-Proto` is set by CF. Enable Always Use HTTPS
    ([headers](https://developers.cloudflare.com/fundamentals/reference/http-headers/)).
- **WebSockets** work on all plans; send pings, because edge restarts drop connections
  ([websockets](https://developers.cloudflare.com/network/websockets/)).
- **SSE:**
  - cloudflared flushes `text/event-stream` and responses without a length
    ([connection.go](https://github.com/cloudflare/cloudflared/blob/master/connection/connection.go)).
  - Send `Cache-Control: no-transform`, and heartbeat well under the **125 s** read timeout (524 error;
    Enterprise-only to change)
    ([limits](https://developers.cloudflare.com/fundamentals/reference/connection-limits/)).
- **Body limits:** 100 MB upload on Free/Pro, 200 MB on Business, up to 5 GB on Enterprise. The largest cacheable
  file is 512 MB ([cache](https://developers.cloudflare.com/cache/concepts/default-cache-behavior/)). Bundle
  uploads over 100 MB need chunking. Tunnel terms bar serving large media on non-Enterprise plans.
- **CF Access in front (optional):**
  - Limits: 500 apps per account, app URL ≤ 63 chars, Free Zero Trust capped at 50 users, then $7/user/mo.
  - Apps and policies are API-manageable, so policies could be synced.
  - cloudflared can enforce the JWT itself (`originRequest.access`).
  - Good as an extra outer wall. Too limited to be the per-app gateway.
- **Tenant vanity domains later:** Cloudflare for SaaS includes 100 custom hostnames free, then $0.10 each. Use a
  catch-all ingress plus our own Host→app lookup
  ([plans](https://developers.cloudflare.com/cloudflare-for-platforms/cloudflare-for-saas/plans/)).

## Local dev

- **Default:** `hoard.localhost` for the control plane and `todo-acme.localhost` for apps. Plain HTTP is enough.
  - **Resolution:**
    - Chrome hardcodes `*.localhost` to loopback (R: `net/base/url_util.cc`).
    - Firefox has done the same since 84 (R: bug 1220810).
    - Safari works only from macOS 26; older versions need `/etc/hosts` (R: WebKit 160504).
    - curl ≥ 7.85 resolves it internally (T: curl 8.20 resolves nested names; R: curl PR 9296).
    - On this host, glibc via systemd-resolved and Node 24 resolve it (T).
  - **Secure context and cookies:**
    - `http://*.localhost` is a secure context (T: `isSecureContext` true in Chrome 150 and Firefox 151).
    - `Secure` and `__Host-` cookies work over http there in Chrome and Firefox (T). Safari refuses them (R).
    - `Domain=localhost` is rejected (T), so dev cookies are host-only like prod.
  - **Not inside Docker containers:** `getent` fails on Alpine and Debian (T). Use `extra_hosts` per name, a
    dnsmasq `address=/localhost/<ip>`, or call by IP with a `Host:` header.
- **Local TLS:** Caddy `local_certs` + on-demand works for flat and nested `*.localhost` (T).
  - The root is at `/data/caddy/pki/authorities/local/root.crt`; leaf certs last 12h.
- **Alternatives** (all resolve nested names to 127.0.0.1, T): `lvh.me`, `localtest.me`, and
  `todo.acme.127.0.0.1.nip.io` / `sslip.io` (same operator since 2025-07).
  - Router DNS-rebinding filters (OpenWrt default) block them.
  - `traefik.me` certificates were revoked in 2025-03.

## Access gateway: the handshake to build

**How Cloudflare does it (R).**

- Flow:
  - The app redirects to `<team>.cloudflareaccess.com/cdn-cgi/access/login/<app-host>?kid=<AUD>&redirect_url=…`.
    The team domain holds the global `CF_Authorization` session (HttpOnly).
  - It then bounces back to the app host, which sets its own per-host `CF_Authorization`. That cookie is not
    HttpOnly by default; SameSite is configurable.
  - The callback path `/cdn-cgi/access/authorized` is not documented.
- Cookie hardening: an optional `CF_Binding` cookie, stripped before the request reaches the origin.
- Tokens: RS256 JWTs, also sent as the `Cf-Access-Jwt-Assertion` header, with keys at `/cdn-cgi/access/certs`.
- Sessions: the global session is 15 min to 1 month, the app session is per-policy.
- Logout on any host revokes every app.
- Docs: [cookie](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/authorization-cookie/),
  [validate](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/authorization-cookie/validating-json/),
  [sessions](https://developers.cloudflare.com/cloudflare-one/access-controls/access-settings/session-management/),
  [Pages plugin login URL](https://github.com/cloudflare/pages-plugins/blob/main/packages/cloudflare-access/src/api/index.ts).

**Open-source options (R).**

- **Pomerium** (Apache-2.0) uses the same pattern: per-route `/.pomerium/callback`, a host-only `_pomerium`
  cookie, `X-Pomerium-Jwt-Assertion` with JWKS.
- **authentik** single-app forward auth is host-only per app.
- **Authelia** cookies sit on a parent domain, and it can't use an external OIDC IdP.
- **oauth2-proxy** policies are global (one instance per app).
- **Caddy `forward_auth`** is only a mechanism.
- None gives us dynamic per-app policy from our DB plus Better Auth users without a second user store, and the
  handshake is small. **So we build it.** We are copying Pomerium's design.

**Protocol (T = prototyped in `server.mjs` behind Caddy).** `/.hoard/*` on app hosts is reserved, handled by the
gateway and never routed to tenant code.

1. **Request to a protected app** with no valid app session (top-level navigation): the gateway sets
   `__Host-hoard_state = b64(state, return_path).HMAC` (Max-Age 600, Lax). It then 302s to
   `https://<CONTROL>/access/authorize?host=<app-host>&state=<state>`. (T)
   - For non-navigation requests (`Sec-Fetch-Mode` ≠ `navigate`: fetch, XHR, WebSocket, SSE), return 401 JSON
     instead, because a cross-origin redirect fails CORS anyway. (Design, not tested.)
2. **Control plane `/access/authorize`:**
   - Needs the Better Auth session, which is host-only on CONTROL and sent because this is a top-level Lax GET.
     With no session, it goes to login and comes back.
   - `host` must be a registered app host. The redirect is built from it, so there is no open redirect (T).
   - It evaluates the policy (public / org members / emails / email domains) and returns 403 on deny (T).
   - It issues a **code**: 256-bit random, single use, 60 s, bound to {user, host, state}. Then it 302s to
     `https://<app-host>/.hoard/callback?code&state`.
3. **App host `/.hoard/callback`:**
   - Requires the state cookie, a valid HMAC, and a matching state.
   - Consumes the code (it must match this host).
   - Sets `__Host-hoard_app = <opaque session id>` (Secure, HttpOnly, Lax, no Domain), clears the state cookie,
     and 302s to the return path.
   - The code exchange is in-process (gateway and control plane are the same binary), so there is no client
     secret or back channel.
   - A callback link without the browser's state cookie is rejected (T). That blocks login-CSRF and session
     fixation.
4. **App session:**
   - Stored server-side, keyed by id, with host and user. The TTL comes from the policy (default 24h).
   - The gateway checks host match and expiry, and re-evaluates the policy on each request (cache it). Revocation
     and policy edits take effect immediately.
   - When it expires while the control-plane session is alive, steps 1–3 are an invisible redirect bounce.
5. **Logout:**
   - App `/.hoard/logout` clears the app cookie, then goes to control-plane logout.
   - Control-plane logout ends the Better Auth session and **deletes all app sessions of that user** (T). Use
     POST + CSRF on the control plane.
6. **Before invoking tenant code:** strip `__Host-hoard_*` cookies and any client-sent `Hoard-Access-*` headers
   (T: a spoofed email header did not reach the function).

**Cookie and site rules (why).**

- Tenant JS and Workers run on app hosts. Any `Domain=` cookie on a parent domain is sent to every tenant host,
  where Worker code can read it from the `Cookie` header, and tenants can toss cookies into that parent. GitHub
  moved Pages to `github.io` for exactly this ([GitHub blog](https://github.blog/engineering/yummy-cookies-across-domains/)).
- So every platform cookie is host-only, and `__Host-` where possible: it forbids `Domain`, so it can't be tossed
  or shadowed from a sibling. Verified with curl: the jar records host-only cookies; the control-plane cookie never
  appeared in an app host's `Cookie` header, and app A's cookie never reached app B (T).
- Never use Better Auth `crossSubDomainCookies`
  ([cookies](https://www.better-auth.com/docs/concepts/cookies)).
- Without a PSL entry, all `*.APPS_DOMAIN` apps are **same-site** with each other, and with the control plane when
  they share a zone. SameSite then gives no cross-tenant CSRF protection
  ([MDN site](https://developer.mozilla.org/en-US/docs/Glossary/Site)). The control plane must check
  Origin/CSRF on every mutation; Better Auth `trustedOrigins` handles its own routes. A separate apps zone fixes
  this for the control plane.
- Tenants can still toss non-prefixed cookies at each other's apps. Document it; PSL listing is the only full fix.

## Identity for functions

- The gateway injects `Hoard-Access-Jwt-Assertion`, a short-lived JWT (5 min).
  - Claims: `iss` = control-plane URL, `aud` = app id/host, `sub` = user id, `email`, `org`, `role`, `iat`, `exp`.
  - It is signed with the **Better Auth JWT plugin** key (EdDSA by default) and verifiable at `/api/auth/jwks`
    ([jwt plugin](https://www.better-auth.com/docs/plugins/jwt)).
  - Convenience header: `Hoard-Access-Authenticated-User-Email`. (T, with HS256 in the prototype.)
- The workerd sandbox is reachable only through the gateway, so functions may trust the headers. The JWT exists
  for forwarding to third parties and for CF-style code.
- Better Auth's old `oidcProvider` plugin was removed in 1.7. If tenants ever need real OIDC, use
  `@better-auth/oauth-provider` ([docs](https://www.better-auth.com/docs/plugins/oauth-provider)). It is not needed
  for this handshake.
- **CF-Access-in-front mode:** validate `Cf-Access-Jwt-Assertion` against `<team>/cdn-cgi/access/certs` (`aud` =
  app AUD tag), then map the email to a hoard identity.

## Experiment log (2026-12-01/02, Docker 29.6.2, caddy:2 = v2.11.9, node:24-alpine)

- **Run:** `cd .tmp/research-domains/exp && docker compose up -d` (Caddy on 127.0.0.1:8443, app on :3300), then
  `docker compose cp caddy:/data/caddy/pki/authorities/local/root.crt .`.
- **On-demand TLS:**
  - Command: `curl --cacert root.crt https://{pub-acme,todo.acme,hoard}.localhost:8443/`
  - Result: 200 for each. The leaf for `todo.acme.localhost` is issued by "Caddy Local Authority - ECC
    Intermediate", SAN = exact host, 12h.
  - `evil.localhost` got `tlsv1 alert internal error`; `ask` logged `false`.
- **Handshake:** `bash handshake.sh` → steps 1–10 as described above:
  - 302 to authorize, then 3 redirects to a final 200 with identity.
  - Jar: `todo-acme.localhost FALSE __Host-hoard_app` and `hoard.localhost FALSE __Host-hoard_cp`.
  - bob was denied on the org-only app and allowed on the allowlisted one.
  - Unknown host → 400. Callback without state cookie → 400. Logout → app redirects to login again.
- **Tunnel simulation:** plain HTTP to :3300 with `Host`, `X-Forwarded-Proto: https` and `CF-Connecting-IP` routed
  correctly. Protected apps still redirect to https authorize.
- **No real cloudflared test:** it needs a CF account. Not tested.
- Containers and volumes removed after the run (`docker compose down -v`).

## Open / unverified

- Whether dashboard-managed tunnels accept `*` hostnames. Whether LE rejects `ab--x` labels. ZeroSSL's real
  limits. Whether Better Auth can use a `__Host-` cookie prefix (its default prefix is `__Secure-`; either way keep
  it host-only). Real browser run of the handshake (curl only here; the cookie rules were browser-tested
  separately).
