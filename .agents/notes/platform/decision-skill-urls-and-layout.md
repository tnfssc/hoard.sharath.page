---
name: decision-skill-urls-and-layout
description: Agent decision 2026-12-02 — with one hostname per app, the hoard-app skill no longer requires relative URLs; it states the real routing rules (no path params, no SPA fallback, 404.html, api/ never static).
---

# What the hoard-app skill tells agents about URLs and routing

**Status:** agent decision 2026-12-02, checked against `server/internal/gateway/gateway.go`.

- Each app is the whole origin of its host (`<label>.<org>.<APPS_DOMAIN>`, or `<label>--<org>` flat;
  `decision-nested-org-hostnames.md`), so `/api/todos` and `api/todos` both work. The old
  skill's "relative URLs only" rule (apps under `/t/<tenant>/a/<id>/`) and the validator's root-absolute-URL
  warning are gone. The worked example uses `/api/todos`.
- Routing facts the skill states:
  - `/api/<p>` → `api/<p>.js` or `api/<p>/index.js`; no path params; any method.
  - Nothing under `api/` is served statically; only `.js` runs.
  - Static: GET/HEAD only (405 otherwise), `Cache-Control: no-cache` + ETag, directory → trailing-slash redirect
    + `index.html`, custom `404.html`, **no SPA fallback**.
  - Dotfiles never deploy; the control session cookie never reaches the app.
- Missing `index.html` is a warning, not an error: API-only apps are valid (they need one root file, see
  `gotcha-api-only-bundle-stripped.md`).
