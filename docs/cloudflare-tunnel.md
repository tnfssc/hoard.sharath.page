# hoard behind a Cloudflare Tunnel

A tunnel is the easiest way to put hoard on the internet: no open ports, no certificates to manage. cloudflared
connects out to Cloudflare, Cloudflare terminates TLS, and hoard gets plain HTTP on localhost.

> **Verification status.** The hoard side of this guide (configuration, compose profile, headers, limits) was tested
> locally on 2026-12-02 by simulating tunnel requests. Nothing here was run against a real Cloudflare account. Steps
> taken from Cloudflare's documentation are marked _(CF docs)_; steps marked **unverified** are reports or inference
> that you should check on your own account.

## 1. Pick two hostnames

hoard serves two kinds of hosts:

- the **control plane** (console, admin, API, sign-in), e.g. `hoard.example.com`;
- **apps**, one hostname each: `<label>.<APPS_DOMAIN>`, e.g. `todo.example-apps.com`.

| Layout                                | `BASE_URL`                  | `APPS_DOMAIN`      | DNS records in Cloudflare                           |
| ------------------------------------- | --------------------------- | ------------------ | --------------------------------------------------- |
| **Recommended:** separate apps domain | `https://hoard.example.com` | `example-apps.com` | `hoard` in `example.com`, `*` in `example-apps.com` |
| Same zone                             | `https://hoard.example.com` | `example.com`      | `hoard` and `*`, both in `example.com`              |

Why a separate registrable domain: tenant apps run other people's JavaScript. Under the same domain they are
_same-site_ with the console, so cookies set by an app on `.example.com` reach the console and SameSite gives no
protection between them. hoard's own cookies are host-only and its API checks Origin on every write, so the
same-zone layout is safe to run, but a separate domain is a second wall for free. The domain only needs to be a zone
on your Cloudflare account (the Free plan is enough).

In the same-zone layout, existing explicit DNS records (`www`, `mail`, ...) keep working: an explicit record wins
over the wildcard _(CF docs)_. hoard refuses an app label equal to the control-plane host.

### Why apps are flat (`todo.example-apps.com`, not `todo.acme.example.com`)

Cloudflare's free Universal SSL certificate covers the apex and **one** level of subdomain: `*.example-apps.com`,
not `*.apps.example.com` or `*.acme.example.com` _(CF docs)_. Total TLS doesn't issue for tunnel hostnames, so
deeper names need Advanced Certificate Manager ($10/month) plus a certificate per level. That is why `APPS_DOMAIN`
should be a zone apex and why app labels are a single DNS label (`todo-acme`, not `todo.acme`). hoard answers 404
for deeper names. The same goes for the control plane: `hoard.example.com` is covered, `hoard.infra.example.com` is
not.

## 2. Configure hoard

```ini
BASE_URL=https://hoard.example.com
APPS_DOMAIN=example-apps.com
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

## 3. Create the tunnel

### Option A: dashboard (remotely managed, token)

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

5. Check **DNS** for both zones. The dashboard creates a proxied CNAME `hoard` → `<TUNNEL-ID>.cfargotunnel.com` for
   normal routes _(CF docs)_. **Unverified:** whether the dashboard accepts `*` as a subdomain and creates the
   wildcard record. Third-party guides say it accepts `*` but that you must add the DNS record yourself: create a
   **proxied** `CNAME` named `*` with target `<TUNNEL-ID>.cfargotunnel.com` in the apps zone. If the dashboard
   refuses `*`, use option B.

### Option B: config file (locally managed)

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
  - hostname: "*.example-apps.com"
    service: http://localhost:3000
  - service: http_status:404
```

Wildcard ingress rules are documented for config files _(CF docs)_. Create the wildcard DNS record in the dashboard
(proxied `CNAME` `*` → `<TUNNEL-ID>.cfargotunnel.com` in `example-apps.com`); `cloudflared tunnel route dns` with a
`*.` name is **unverified**. Run with `cloudflared tunnel run hoard`, or `sudo cloudflared service install`.

With Docker and a config file instead of a token, replace the compose service's command with
`tunnel --no-autoupdate --config /etc/cloudflared/config.yml run` and mount the config and credentials file.

## 4. Cloudflare settings

- **SSL/TLS → Edge Certificates → Always Use HTTPS: on.** hoard's cookies are `Secure`, so plain-HTTP visits can't
  sign in anyway. The SSL/TLS encryption mode doesn't apply to tunnel traffic.
- **Caching:** leave the defaults. hoard sends `Cache-Control: no-cache` for app files (revalidated with ETags),
  `private` for apps behind an access policy, `no-store` for API and auth responses, and long-lived immutable
  headers only for the panels' hashed assets. Don't add "Cache Everything" rules for app hosts: they would serve
  protected apps' files without asking hoard.
- **Don't** turn on Rocket Loader or HTML minification-style rewrites for the control plane: the panels run under a
  strict CSP (`script-src 'self'`).

## 5. Limits to know

| Limit              | Value                                                                                     | Effect on hoard                                                                                                                   |
| ------------------ | ----------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| Request body       | 100 MB on Free/Pro, 200 MB Business _(CF docs)_                                           | hoard accepts bundles up to 100 MiB (≈105 MB); between 100 MB and 100 MiB Cloudflare answers 413 first. Keep bundles under 100 MB |
| Proxy read timeout | 125 s, then 524 _(CF docs)_                                                               | `FN_WALL_TIMEOUT` (30 s) stays well under; don't raise it past ~120 s                                                             |
| Idle streams       | edge restarts drop long connections                                                       | Live updates are SSE with a 15 s heartbeat and `Cache-Control: no-store, no-transform`; clients reconnect and resume              |
| Large media        | tunnels on non-Enterprise plans aren't for serving lots of video/large files _(CF terms)_ | Fine for apps and sites; host big downloads elsewhere                                                                             |

## 6. Optional: Cloudflare Access in front of the control plane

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
4. Don't put Cloudflare Access on `*.example-apps.com`: per-app policies are hoard's job, and Access wildcards cover
   one level only.

## 7. Check it

```bash
curl -sI https://hoard.example.com/healthz          # 200, served by hoard
curl -s https://hoard.example.com/_hoard/api/v1/me  # {"user":null,...}: API reachable
curl -s https://nope.example-apps.com/               # 404 "No app is deployed at this address.": wildcard reaches hoard
```

Then sign in, create an app, `hoard deploy`, and open `https://<label>.example-apps.com/`.

If an app host gives a Cloudflare error page instead of hoard's 404, the wildcard DNS record or the `*` route is
missing. A `502`/`1033` means cloudflared can't reach `localhost:3000` (check `docker compose logs cloudflared`).
