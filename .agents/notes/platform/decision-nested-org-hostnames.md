---
name: decision-nested-org-hostnames
description: User decision 2026-12-02 — apps are served at <app>.<org>.<APPS_DOMAIN> by default (each org owns a DNS level), with HOSTNAME_SCHEME=flat (<app>--<org>) kept for free-plan Cloudflare; why both exist and what each costs.
---

# App hostnames: nested per org by default, flat as an option

**Status:** decided by user 2026-12-02 (resolves open-questions #4 and #20). Two steps the same day: first "flat
rejected, switch to per-org subdomains, no backwards compatibility", then "keep flat as a config option, default
nested". Same-registrable-domain panel + apps is acceptable; a separate apps domain stays supported.
**Code:** `server/internal/config/apphosts.go`, `server/internal/gateway`, `server/internal/access/control.go`,
`server/internal/apps/{store,directory,service}.go`, migration `0010_org_app_hosts.sql`.

## What

| `HOSTNAME_SCHEME`  | App host                       | Org owns                  | Certificate                                         |
| ------------------ | ------------------------------ | ------------------------- | --------------------------------------------------- |
| `nested` (default) | `todo.acme.<APPS_DOMAIN>`      | `*.acme.<APPS_DOMAIN>`    | one wildcard per org (or per host via on-demand TLS) |
| `flat`             | `todo--acme.<APPS_DOMAIN>`     | nothing at the DNS level  | one `*.<APPS_DOMAIN>` for all                       |

- Labels are unique **per org**; both schemes put the org slug in the host, so two orgs can each have `todo`.
- The previous build (global labels, no org in the host, user picks the whole label) is gone, not kept as a mode.
- Flat separator is `--`, not the `-` the user wrote: both label and slug may contain single hyphens
  (`todo-acme-labs` has two readings), while slug rules forbid `--`, so `<label>--<org>` parses without a lookup.
  `--` sits at position ≥4 (labels are ≥3 chars), clear of the IDNA `xn--` positions 3–4.
- Flat needs `<label>--<org>` ≤ 63 chars; the app create error states the per-org maximum.
- Nested reserves org slugs whose `<org>.<APPS_DOMAIN>` is the control host or above it (shared-domain setups:
  `hoard.example.com` + `APPS_DOMAIN=example.com` → slug `hoard` refused). App labels skip the reserved word list.

## Why

- **Nested** is what the brief asked for ("wildcard per org"): readable URLs and a DNS name per org that later
  features (org landing page, per-org custom domain, per-org certs) can hang off.
- **Flat** exists for one reason: Cloudflare's free Universal SSL covers exactly one level below the zone apex, and
  Total TLS doesn't issue for Tunnel hostnames, so nested behind a free-plan tunnel has no certificate. Flat keeps
  the zero-cost tunnel setup working (`research-cloudflare-nested-tls.md`).
- Cookie isolation: nested gives an org's apps a shared parent (`acme.<APPS_DOMAIN>`) they can set cookies on,
  readable by sibling apps of the same org only. hoard's own cookies are host-only / `__Host-`, so this only
  affects tenants' own cookies; the skill tells apps to leave `Domain=` off.

## Consequences

- Operators of `nested` behind Cloudflare pay for Advanced Certificate Manager ($10/month per zone) and order a
  `*.<org>.<APPS_DOMAIN>` certificate for each new org; until it is Active that org's apps fail TLS. hoard doesn't
  call Cloudflare (docs/cloudflare-tunnel.md §3 has dashboard and API steps).
- Direct TLS: Caddy `on_demand_tls` against `GET /_hoard/tls/ask` issues per-host certs at any depth with no DNS
  API (tested with Caddy 2.11 `local_certs`, nested host). Let's Encrypt's 50 new certs per registered domain per
  week caps app creation at about 7/day per apps domain. hoard has no built-in TLS listener or ACME; the separate
  `hoard relay` work owns the "hoard terminates TLS itself" path.
- Switching scheme changes every app URL; there are no redirects between forms.
- Follow-ups for the lead (not added to open-questions.md by instruction):
  - Automate the per-org ACM order through the Cloudflare API (token: Zone → SSL and Certificates → Edit) on org
    create, with a "TLS provisioning" state in the console? Default taken: manual, documented.
  - Built-in ACME (certmagic) in the binary instead of Caddy in front? Default taken: Caddy, documented; only the
    ask check is in hoard.
  - Org slug collisions with existing DNS names in a shared zone (`www`, `mail` beyond the reserved list) are the
    operator's to avoid. Default taken: documented only.
