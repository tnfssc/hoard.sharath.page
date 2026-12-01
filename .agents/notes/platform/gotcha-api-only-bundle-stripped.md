---
name: gotcha-api-only-bundle-stripped
description: Verified 2026-12-02 — the server strips a single shared top-level directory from every bundle, so an app whose only content is api/ deploys with its functions moved to the root and none work.
---

# A bundle that is only `api/` loses its functions

**Status:** verified 2026-12-02 against `apps.stripTopDir` (`server/internal/apps/bundle.go`).

- `stripTopDir` removes one shared top directory so a zip of `myapp/` deploys as its contents (legacy rule). It
  can't tell a wrapper folder from a real one: `api/ping.js` alone becomes `ping.js`, served as a static file, and
  `/api/ping` is 404.
- Same for any app whose files all sit in one real directory (`assets/` only).
- `hoard validate` and `validate.mjs` mirror the strip and report `api_stripped` (error) when the stripped
  directory is `api`; the skill says to keep `index.html` (or any file) at the root.
- Server-side options: strip only when the top dir isn't `api`, or stop stripping for CLI uploads (the CLI packs
  paths relative to the app dir, so it never needs the strip). Open-questions #47.
