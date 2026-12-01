---
name: dataplane-host-routing
description: Agent decision 2026-12-02 — how the Go binary splits requests between control plane and tenant apps (APPS_DOMAIN, CONTROL_HOST, flat global labels, IP hosts, unknown hosts 404).
---

# Host routing

**Status:** agent decision 2026-12-02, built in `server/internal/gateway`.

- App host = `<label>.<APPS_DOMAIN>`; the gateway looks up the whole first label and never parses it
  (open-questions #4, "flat"). Deeper names (`a.b.<APPS_DOMAIN>`) get 404.
- Labels are **global**, unique in `apps.label`, and validated with the org-slug rules (`internal/slug`:
  3–40 chars, lowercase, no `--`, reserved words). An empty label at create time means a random 10-char label
  starting with a letter. There is no automatic `-<org>` suffix: the user picks the whole label. A label whose
  host equals `CONTROL_HOST` is refused.
- `APPS_DOMAIN` defaults to `hoard.localhost` when `BASE_URL` is localhost or loopback; otherwise it is empty and
  app hosting stays off until it is set. `CONTROL_HOST` defaults to `BASE_URL`'s hostname.
- Router order:
  1. control host
  2. app host
  3. **bare IP literal → control** (self-hosters often browse by IP)
  4. `/healthz` on any host
  5. anything else: 404 "No site is configured for this hostname".
- Before files or functions see an app request, client `X-Hoard-*` / `Hoard-Access-*` headers and every hoard
  cookie (`hoard_session`, `hoard_app`, `hoard_state_*`, any prefix) are stripped; the access check runs in
  between (`access-handshake.md`). `/_hoard/access/*` on the control host is the Access gateway.
- App responses don't get the control plane's security headers (X-Frame-Options and so on). Static files get
  `nosniff`.
- App URLs in API responses use `BASE_URL`'s scheme and port, e.g. `http://todo.hoard.localhost:3000/`.
