# hoard behind a Cloudflare Tunnel

A tunnel puts hoard on the internet with no open ports: cloudflared connects out to Cloudflare, Cloudflare terminates
TLS, and hoard gets plain HTTP on localhost.

> **Verification status.** The hoard side of this guide (configuration, compose profile, headers, limits, both
> hostname schemes) was tested locally on 2026-12-02 by simulating tunnel requests. Nothing here was run against a
> real Cloudflare account. Facts from Cloudflare's documentation (read 2026-12-02) are marked _(CF docs)_; anything
> marked **unverified** is a report or an inference to check on your own account.

## 1. Pick a hostname scheme

Every app's hostname carries its label and its org's slug. `HOSTNAME_SCHEME` decides how, and with it what
Cloudflare charges:

|                       | `HOSTNAME_SCHEME=flat`                       | `HOSTNAME_SCHEME=nested` (default)                            |
| --------------------- | -------------------------------------------- | ------------------------------------------------------------- |
| App host              | `todo--acme.example-apps.com`                | `todo.acme.example-apps.com`                                  |
| DNS levels below apex | one                                          | two; each org owns `*.<org>.<APPS_DOMAIN>`                    |
| Certificate           | free Universal SSL (`*.example-apps.com`)    | Advanced Certificate Manager, $10/month per zone              |
| Work per new org      | none                                         | order one certificate for `*.<org>.<APPS_DOMAIN>` (section 3) |
| `APPS_DOMAIN`         | must be a zone apex for the free certificate | any name in the zone                                          |

- **Free plan → flat.** Universal SSL covers the apex and exactly one level below it _(CF docs)_, and a flat host is
  one level, so one `*` DNS record, one wildcard ingress rule and the free certificate serve every org forever.
- **Nested → ACM.** Two-level names are outside Universal SSL; Total TLS, which would cover them, doesn't issue for
  tunnel hostnames _(CF docs)_. You pay for ACM and order a wildcard per org. Nested names read better and give each
  org its own DNS name; that's why hoard defaults to them.
- Flat joins label and org with `--` (slugs never contain it, so the split is unambiguous). A flat label and org
  slug together must fit one 63-character DNS label; hoard tells the user the limit when creating an app.
- Pick before users create apps: switching changes every app URL (no redirects from the old form).

## 2. Hostnames and configuration

hoard serves the **control plane** (console, admin, API, sign-in) at `BASE_URL`'s host and **apps** under
`APPS_DOMAIN`. Org slugs are fixed when the org is created.

| Layout                 | `BASE_URL`                  | `APPS_DOMAIN`      | Nested app host              | Flat app host                 | DNS records                                         |
| ---------------------- | --------------------------- | ------------------ | ---------------------------- | ----------------------------- | --------------------------------------------------- |
| Same zone              | `https://hoard.example.com` | `example.com`      | `todo.acme.example.com`      | `todo--acme.example.com`      | `hoard` and `*`, both in `example.com`              |
| Separate apps domain   | `https://hoard.example.com` | `example-apps.com` | `todo.acme.example-apps.com` | `todo--acme.example-apps.com` | `hoard` in `example.com`, `*` in `example-apps.com` |
| Apps under a subdomain | `https://hoard.example.com` | `apps.example.com` | `todo.acme.apps.example.com` | `todo--acme.apps.example.com` | `hoard` and `*.apps`, both in `example.com`         |

The last layout is two levels deep even when flat, so it needs ACM too, but only one certificate for
`*.apps.example.com`, ordered once.

- **Same zone** is fine. hoard's own cookies are host-only (`__Host-` over https) and its API checks Origin on every
  write; with nested hosts, hoard refuses an org slug whose name would be the control host or above it (`hoard`
  here). Tenant apps are still _same-site_ with the console, so SameSite gives no protection between them.
- **A separate registrable domain** for apps puts tenant JavaScript on a different site from the console: a second
  wall, if you have a spare domain. It only needs to be a zone on your account.
- **Explicit DNS records beat the wildcard**, and they also hide everything below them _(CF docs)_: with nested
  hosts, if `acme.example.com` exists as a record, `*.example.com` no longer answers for `todo.acme.example.com`.
  Don't create records at org names, or add a `*.<org>` record next to such a record. In the same-zone layout this
  matters for names you already use (`www`, `mail`, ...): an org with that slug would get no apps. Reserved slugs
  cover the common ones; check new orgs against your zone.
- Names that don't fit the configured scheme (the other scheme's form, an org's own `<org>.<APPS_DOMAIN>`, deeper
  names) get hoard's 404.

```ini
BASE_URL=https://hoard.example.com
APPS_DOMAIN=example-apps.com
HOSTNAME_SCHEME=flat        # free plan; leave unset (nested) if you buy ACM
TRUSTED_PROXIES=127.0.0.1,::1
ADDR=127.0.0.1:3000        # binary only; the compose file already binds to loopback
SIGNUP_MODE=invite
ADMIN_EMAILS=you@example.com
```

- `BASE_URL` with `https` makes cookies `Secure` / `__Host-` and turns on HSTS, even though hoard itself speaks HTTP.
- `TRUSTED_PROXIES`: hoard believes `X-Forwarded-Proto` and the client address in `CF-Connecting-IP` only from these
  peers. cloudflared on the same host (or in the compose `tunnel` profile, which shares hoard's network namespace)
  connects from loopback, so `127.0.0.1,::1` is exact. If cloudflared runs elsewhere, list its address. Never list a
  range that untrusted clients can connect from: they could then forge their IP. hoard uses the client IP for Access
  session records; the sign-in rate limiter still keys on the TCP peer.
- Sign up **before** publishing the hostname, or use `SIGNUP_MODE=invite`: the first account becomes platform
  admin.
- Keep hoard off the network (`ADDR=127.0.0.1:3000`, or the compose default `HOARD_BIND=127.0.0.1`). The tunnel is
  the only way in.

## 3. Certificates for org hostnames

**Flat scheme with `APPS_DOMAIN` at a zone apex: skip this section.** Universal SSL already covers
`*.<APPS_DOMAIN>`. (Flat under a subdomain, `apps.example.com`: buy ACM and order one certificate for
`*.apps.example.com` once, as below but without the per-org step.)

**Why nested costs money.** Universal SSL, the free certificate, covers the zone apex and one level (`*.example.com`);
`todo.acme.example.com` is two levels down and gets no certificate _(CF docs)_. Browsers then fail the handshake with
`ERR_SSL_VERSION_OR_CIPHER_MISMATCH` (Chrome) or `SSL_ERROR_NO_CYPHER_OVERLAP` (Firefox), and Cloudflare's tunnel
troubleshooting page says to order an advanced certificate for multi-level names _(CF docs)_. The control plane
(`hoard.example.com`) is one level and stays on the free certificate.

**What doesn't help:**

- **Total TLS** issues a certificate per proxied hostname at any depth, but Cloudflare states it does not issue for
  hostnames used with Cloudflare Tunnel _(CF docs)_.
- **Custom certificate upload** (bring your own Let's Encrypt wildcard) is Business/Enterprise only _(CF docs)_.
- **A zone per org** (subdomain setup) is Enterprise only _(CF docs)_.
- **Cloudflare for SaaS** custom hostnames: wildcard custom hostnames are Enterprise only, so it would be one
  hostname per app at $0.10 each after the first 100 _(CF docs)_. Not worth it.

**What works: Advanced Certificate Manager (ACM).**

- **Cost:** $10/month per zone, a paid add-on available on the Free plan _(CF docs)_. Buy it on the zone that holds
  `APPS_DOMAIN`: **SSL/TLS → Edge Certificates → Advanced Certificate Manager**.
- **Certificates:** up to 50 hostnames each, the zone apex always included; a wildcard covers exactly one level
  _(CF docs)_. So each org needs `*.<org>.<APPS_DOMAIN>` on some certificate.
- **One certificate per org** is the simple scheme: certificates can't be edited after ordering (adding a host means
  ordering a replacement, waiting until it's Active, then deleting the old one) _(CF docs)_. How many certificate
  packs a non-Enterprise zone may hold is **unverified**: check with
  `GET /zones/<ZONE-ID>/ssl/certificate_packs/quota`. If it's low, batch up to 49 org wildcards per certificate
  and rotate when adding orgs.
- **Validation is automatic** on a zone with full DNS setup: Cloudflare adds the TXT records itself and most
  certificates are Active within minutes _(CF docs)_.

### One-time setup (nested)

1. Buy ACM on the apps zone (above).
2. Leave **Total TLS** off: it can't cover tunnel hostnames and only adds noise.
3. Do sections 4 and 5: one `*` DNS record and one wildcard ingress rule cover every org at every depth. Neither
   changes when orgs are added.

### Every time an org is created (nested)

hoard doesn't talk to Cloudflare. When someone creates an org (the admin panel's **Organizations** page lists slugs),
order its certificate:

- **Dashboard:** apps zone → **SSL/TLS → Edge Certificates → Order Advanced Certificate**. Hostnames:
  `*.<org>.<APPS_DOMAIN>` (the apex is added for you). Certificate authority: Google Trust Services. Validation:
  TXT. Validity: 90 days. Save, wait until the status is **Active**.
- **API** (token with _Zone → SSL and Certificates → Edit_ on that zone only):

  ```bash
  ZONE=<ZONE-ID>; ORG=acme; APEX=example-apps.com; APPS_DOMAIN=example-apps.com
  curl -sS -X POST "https://api.cloudflare.com/client/v4/zones/$ZONE/ssl/certificate_packs/order" \
    -H "Authorization: Bearer $CF_API_TOKEN" -H 'Content-Type: application/json' \
    -d "{\"type\":\"advanced\",\"hosts\":[\"$APEX\",\"*.$ORG.$APPS_DOMAIN\"],\"validation_method\":\"txt\",
         \"validity_days\":90,\"certificate_authority\":\"google\"}"
  # then poll GET .../ssl/certificate_packs/<id> until "status": "active"
  ```

  With `APPS_DOMAIN=apps.example.com`, `APEX` is `example.com` and the host is `*.acme.apps.example.com`.

Until the certificate is Active, that org's apps fail with the TLS error above; the console and other orgs are
unaffected. Cloudflare renews advanced certificates itself. hoard never deletes orgs today; if you remove one by
hand, delete its certificate pack too.

Google Trust Services is suggested because Let's Encrypt through ACM is limited to 5 certificates per identical
host set per week and 90-day validity _(CF docs)_; any of the offered CAs works.

## 4. Create the tunnel

### Option A: config file (locally managed, recommended for wildcards)

```bash
cloudflared tunnel login                      # picks the zone, stores cert.pem
cloudflared tunnel create hoard               # writes ~/.cloudflared/<TUNNEL-ID>.json
cloudflared tunnel route dns hoard hoard.example.com
```

`~/.cloudflared/config.yml` (or `/etc/cloudflared/config.yml` for the service):

```yaml
tunnel: <TUNNEL-ID>
credentials-file: /home/you/.cloudflared/<TUNNEL-ID>.json
ingress:
  - hostname: hoard.example.com
    service: http://localhost:3000
  - hostname: "*.example-apps.com" # flat and nested app hosts alike
    service: http://localhost:3000
  - service: http_status:404
```

A `*.example-apps.com` rule matches any name ending in `.example-apps.com`, at any depth: cloudflared compares the
suffix after the `*` (`matchHost` in cloudflared's `ingress/ingress.go`) _(CF source)_. The wildcard must be the
first label _(CF docs)_. Run with `cloudflared tunnel run hoard`, or `sudo cloudflared service install`.

With Docker and a config file instead of a token, replace the compose service's command with
`tunnel --no-autoupdate --config /etc/cloudflared/config.yml run` and mount the config and credentials file.

### Option B: dashboard (remotely managed, token)

1. Zero Trust dashboard → **Networks → Tunnels → Create a tunnel** → **Cloudflared**, name it `hoard` _(CF docs)_.
2. Copy the token from the install command (`cloudflared service install <TOKEN>`).
3. Run the connector:
   - **Docker compose:** put `TUNNEL_TOKEN=<TOKEN>` in `.env`, then `docker compose --profile tunnel up -d`.
   - **Binary on a VM:** install cloudflared from Cloudflare's package repo and run
     `sudo cloudflared service install <TOKEN>` (a systemd service) _(CF docs)_.
4. Add **published application routes** (older dashboards call them _public hostnames_):

   | Subdomain | Domain             | Service                 |
   | --------- | ------------------ | ----------------------- |
   | `hoard`   | `example.com`      | `HTTP` `localhost:3000` |
   | `*`       | `example-apps.com` | `HTTP` `localhost:3000` |

   The service is plain `HTTP`; no TLS options are needed. Don't set **HTTP Host Header** under the route's
   additional settings: hoard routes by the original `Host`, which cloudflared passes through unchanged.

5. The dashboard creates the proxied CNAME for normal routes _(CF docs)_. **Unverified:** whether it accepts `*` and
   creates the wildcard record; community reports say it accepts `*` but you add the record yourself (section 5).
   If it refuses `*`, use option A.

## 5. DNS

In the apps zone, one record:

| Type  | Name                                     | Target                         | Proxy   |
| ----- | ---------------------------------------- | ------------------------------ | ------- |
| CNAME | `*` (or `*.apps` for `apps.example.com`) | `<TUNNEL-ID>.cfargotunnel.com` | Proxied |

A wildcard record answers for names at any depth below it, as long as no more specific record exists _(CF docs)_, so
`todo.acme.example-apps.com` resolves through `*` with no per-org record. The control plane's `hoard` record comes
from `cloudflared tunnel route dns` (option A) or the dashboard route (option B).

## 6. Cloudflare settings

- **SSL/TLS → Edge Certificates → Always Use HTTPS: on.** hoard's cookies are `Secure`, so plain-HTTP visits can't
  sign in anyway. The SSL/TLS encryption mode doesn't apply to tunnel traffic.
- **Caching:** leave the defaults. hoard sends `Cache-Control: no-cache` for app files (revalidated with ETags),
  `private` for apps behind an access policy, `no-store` for API and auth responses, and long-lived immutable
  headers only for the panels' hashed assets. Don't add "Cache Everything" rules for app hosts: they would serve
  protected apps' files without asking hoard.
- **Don't** turn on Rocket Loader or HTML minification-style rewrites for the control plane: the panels run under a
  strict CSP (`script-src 'self'`).

## 7. Limits to know

| Limit              | Value                                                                                     | Effect on hoard                                                                                                                   |
| ------------------ | ----------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| Request body       | 100 MB on Free/Pro, 200 MB Business _(CF docs)_                                           | hoard accepts bundles up to 100 MiB (≈105 MB); between 100 MB and 100 MiB Cloudflare answers 413 first. Keep bundles under 100 MB |
| Proxy read timeout | 125 s, then 524 _(CF docs)_                                                               | `FN_WALL_TIMEOUT` (30 s) stays well under; don't raise it past ~120 s                                                             |
| Idle streams       | edge restarts drop long connections                                                       | Live updates are SSE with a 15 s heartbeat and `Cache-Control: no-store, no-transform`; clients reconnect and resume              |
| Large media        | tunnels on non-Enterprise plans aren't for serving lots of video/large files _(CF terms)_ | Fine for apps and sites; host big downloads elsewhere                                                                             |

## 8. Optional: Cloudflare Access in front of the control plane

You can add Cloudflare Access as an outer wall around `hoard.example.com`, so only your team even sees the sign-in
page. hoard's own Access (per-app policies) keeps working behind it. **Unverified end to end**; things to plan for:

1. Zero Trust → **Access → Applications → Add → Self-hosted**, domain `hoard.example.com`, policy _Allow_ your
   emails or IdP group _(CF docs)_.
2. **CLI and API keys** (`hoard deploy`, CI) call `https://hoard.example.com/_hoard/api/v1/...` without a browser
   and would be stopped by Access. Either add a second Access application for the path
   `hoard.example.com/_hoard/api` with a **Bypass** policy (hoard still authenticates every API call), or keep
   deploys on a machine where Access is satisfied. The CLI does not send Cloudflare service-token headers today.
3. **Visitors of protected apps** are sent to `hoard.example.com/_hoard/access/...` to sign in, so they must pass
   Cloudflare Access too. If you share apps with people outside your team, also bypass `/_hoard/access`, or don't
   put Access in front.
4. Don't put Cloudflare Access on app hosts: per-app policies are hoard's job, and an Access wildcard covers one
   level only (`*.example-apps.com` doesn't cover `todo.acme.example-apps.com`) _(CF docs)_.

## 9. Check it

```bash
curl -sI https://hoard.example.com/healthz              # 200, served by hoard
curl -s https://hoard.example.com/_hoard/api/v1/me      # {"user":null,...}: API reachable
curl -s https://nope--<org>.example-apps.com/           # flat: 404 "No app is deployed at this address."
curl -s https://nope.<org>.example-apps.com/            # nested: same, once the org's certificate is Active
```

Then sign in, create an app, `hoard deploy`, and open the URL it prints.

| Symptom                                             | Cause                                                                                                            |
| --------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `ERR_SSL_VERSION_OR_CIPHER_MISMATCH` on an app host | Nested: no Active certificate for `*.<org>.<APPS_DOMAIN>` yet; flat: `APPS_DOMAIN` isn't a zone apex (section 3) |
| Cloudflare error page instead of hoard's 404        | Wildcard DNS record or `*` route/ingress rule missing                                                            |
| `502` / `1033`                                      | cloudflared can't reach `localhost:3000` (`docker compose logs cloudflared`)                                     |
| One org's apps don't resolve, others do (nested)    | A DNS record exists at `<org>.<APPS_DOMAIN>` and hides the wildcard (section 2)                                  |
| hoard's "No site is configured for this hostname."  | The name doesn't fit `HOSTNAME_SCHEME` (other form, too deep) and isn't `CONTROL_HOST`                           |
