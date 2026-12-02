---
name: dataplane-host-routing
description: How the Go binary splits requests between control plane and tenant apps — APPS_DOMAIN, HOSTNAME_SCHEME (nested <app>.<org> / flat <app>--<org>), CONTROL_HOST, per-org labels, IP hosts, unknown hosts 404, TLS ask.
---

# Host routing

**Status:** agent decision 2026-12-02, reshaped by the user's hostname decision the same day
(`decision-nested-org-hostnames.md`). Built in `server/internal/config/apphosts.go` and `server/internal/gateway`.

- App hosts carry the app label and the org slug. `HOSTNAME_SCHEME`:
  - `nested` (default): `<label>.<org>.<APPS_DOMAIN>`;
  - `flat`: `<label>--<org>.<APPS_DOMAIN>`.
- `config.AppHost` / `ParseAppHost` are the only code that builds or parses hosts; gateway, access handshake, TLS
  ask, REST and sync URLs and `/config` `appUrlTemplate` all go through them. A name in the other scheme's form,
  an org's own `<org>.<APPS_DOMAIN>`, `APPS_DOMAIN` itself and deeper names are not app hosts → 404.
- Lookup is `apps.label` + `orgs.slug` (`apps.SiteByHost`, cached 5 s, misses cached too). Labels are unique per
  org (`UNIQUE(org_id, label)`, migration 0010). Org slugs never change and orgs are never deleted, so hosts are
  stable.
- Label rules: slug syntax (`internal/slug.ValidateLabel`: 3–40, lowercase, no `--`), **no reserved list** (that
  guards names directly under `APPS_DOMAIN`, which only org slugs occupy). `config.AppHostProblem` refuses a host
  that is the control host or above it, and in `flat` a label whose `<label>--<org>` exceeds 63 chars. Empty label
  at create = random 10-char label (always fits).
- Org slugs: `slug.Validate` (reserved list) plus, in `nested`, `config.ReservedOrg`: refused when
  `<org>.<APPS_DOMAIN>` is the control host or a parent of it (panel and apps may share a domain).
- `APPS_DOMAIN` defaults to `hoard.localhost` when `BASE_URL` is localhost or loopback; otherwise it is empty and
  app hosting stays off until it is set. Checked as DNS labels, at most 171 chars (two 40-char labels must fit in
  253). `CONTROL_HOST` defaults to `BASE_URL`'s hostname.
- Router order:
  1. control host
  2. app host
  3. **bare IP literal → control** (self-hosters often browse by IP)
  4. `/healthz` on any host
  5. anything else: 404 "No site is configured for this hostname".
- `GET /_hoard/tls/ask?domain=<host>` (control host or bare IP): 200 for the control host and existing app hosts,
  404 otherwise. For on-demand TLS terminators (Caddy `on_demand_tls ask`).
- Before files or functions see an app request, client `X-Hoard-*` / `Hoard-Access-*` headers and every hoard
  cookie (`hoard_session`, `hoard_app`, `hoard_state_*`, any prefix) are stripped; the access check runs in
  between (`access-handshake.md`). `/_hoard/access/*` on the control host is the Access gateway.
- App responses don't get the control plane's security headers (X-Frame-Options and so on). Static files get
  `nosniff`.
- App URLs in API responses use `BASE_URL`'s scheme and port, e.g. `http://todo.acme.hoard.localhost:3000/`.
