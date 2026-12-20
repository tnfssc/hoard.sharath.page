---
name: gotcha-cross-app-module-import
description: Verified 2026-12-02, fixed the same day (fix-function-import-sandbox.md) — a function's relative import could climb out of its deployment and load another app's modules or JSON files on the host; boot errors leaked absolute host paths.
---

# Relative imports escaped the app (security, fixed)

**Status:** found 2026-12-02 while probing imports for the hoard-app skill. **Fixed 2026-12-02**: per-entry
import map, deploy-time check and scrubbed errors (`fix-function-import-sandbox.md`). Kept as the record of the
hole.

- The worker's `servicePath` is `DATA_DIR/apps/<app_id>` and `allow_read` lists it, but module graph loading
  ignores `allow_read`. From `api/x.js`, `../../../../<other_app_id>/deploys/<dep_id>/lib/shared.js` **loaded
  and ran another app's module** (app ids appear in nothing public, but they are not secrets either).
- `with { type: "json" }` makes any `.json` file the hoard process can read importable the same way.
  `type: "text"` / `"bytes"` are unsupported, which is what stopped `hoard.db` and the log from being read.
  `Deno.readTextFile` is blocked (`path not found`), so only the import path is open.
- Boot errors print absolute specifiers (`file:///home/.../data/hoard.db`); main/index.ts only strips the
  service path, so host layout leaks to tenants.
- Client-side mitigation only: `hoard validate` / `validate.mjs` reject relative imports that leave the app
  (`import_outside_app`), but a direct API upload skips that and computed `import()` can't be checked.
- Fix ideas: Landlock read rules for the runtime process limited to app dirs (one process serves all apps, so
  that alone doesn't isolate apps from each other); rewrite/verify every static specifier at entry-generation time
  and refuse escapes; per-app VFS roots if edge-runtime exposes one; scrub any `file://` path from boot errors.
