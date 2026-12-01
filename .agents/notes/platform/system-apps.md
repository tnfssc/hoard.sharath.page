---
name: system-apps
description: How the panels are served today (2026-12-02) — embedded console at / and admin at /admin, api/ reserved, SPA fallback, cache and CSP rules, dev proxy to Vite via HOARD_DEV_*_URL, base paths baked at build time.
---

# Panels as system apps

**Status:** built 2026-12-02 per `decision-go-core-dogfood-panels.md`.
**Code:** `server/internal/sysapps`, `server/cmd/hoard/main.go`, `apps/*/vite.config.ts`

- Console mounted at `/`, admin at `/admin/` on the control-plane host. Core API at `/_hoard/api/v1`, health at
  `/healthz` and `/_hoard/healthz`. `/_hoard/*` is reserved for the platform.
- Each app dir follows the tenant-app shape: static files + `api/`. `api/*` returns `501 no_runtime` until the
  functions runtime exists; nothing under `api/` is ever served statically.
- Static rules: GET/HEAD only; `assets/*` → `immutable, 1y`; everything else `no-cache`; unknown extension-less
  paths → `index.html` (SPA routes); unknown files → 404.
- CSP on HTML: `script-src 'self'` (no inline scripts, hence `public/theme-init.js`), `connect-src 'self'`,
  `frame-ancestors 'none'`. Global headers: nosniff, COOP/CORP same-origin, X-Frame-Options DENY, HSTS on https.
- Base paths are baked at build (`base: "/admin/"` + router `basepath`). Moving a panel to its own hostname
  means rebuilding with a new base and `VITE_HOARD_API_URL` (and solving cross-origin auth; open question).
- Cross-panel links (console ↔ admin, sign-in redirect to `/admin`) are full page loads.
- **Dev:** `pnpm dev` runs both Vite servers (5173, 5174) and the Go server with `HOARD_DEV_CONSOLE_URL` /
  `HOARD_DEV_ADMIN_URL`, which reverse-proxies (incl. HMR websockets) so everything is on :3000 like prod.
  CSP isn't applied to proxied dev responses.
