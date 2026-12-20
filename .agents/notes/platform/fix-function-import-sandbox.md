---
name: fix-function-import-sandbox
description: Verified 2026-12-02 against edge-runtime v1.80.0 — how a function is confined to its own deployment's files (per-entry import map, deploy-time import check, scrubbed errors) and why each layer is needed; also the api/-only strip fix.
---

# Functions load only their own deployment's files

**Status:** fixed and verified 2026-12-02 (`scripts/e2e-dataplane.sh` sandbox section, unit tests in
`internal/apps/imports_test.go` and `internal/edge/edge_test.go`). Closes `gotcha-cross-app-module-import.md`
and `gotcha-api-only-bundle-stripped.md`.

## How edge-runtime loads a worker's modules (root cause)

- `userWorkers.create` builds the worker's eszip **in the runtime process** with deno_graph: static imports, literal
  `import()` and `import()` with options. That process can read every app's files, and `allow_read` doesn't apply to
  graph building, so `../../../../<app>/deploys/<dep>/x.js`, absolute paths and `file:` URLs all loaded.
- While the worker runs, it sees only the eszip, mounted at `file:///var/tmp/sb-compile-edge-runtime/<app id>/...`
  (the app dir's name is kept). A computed `import()` or `Deno.readTextFile` of anything not in the eszip fails with
  `Module not found` / `path not found`, even inside the worker's own `allow_read`. So only the graph build matters.
- `importMapPath` in `userWorkers.create` had no effect. The `"imports"` of the `deno.json` next to the entry module
  **are** applied, both while building the graph (host paths) and while running (VFS paths).
- A `deno.json` or `package.json` inside the deployment is not consulted (not an ancestor of the entry).
- `%2F` in a specifier doesn't climb; `%2e%2e` does, but URL parsing normalizes it before the import map applies.

## Layers

1. **Import map (the boundary).** Go writes `entries/<dep>/deno.json` with `"file:///" -> "hoard-denied:/"`, plus
   identity entries for the deployment and entries dirs in host form and in VFS form. Longest prefix wins, so
   anything else becomes an unsupported scheme and is never read. This covers computed imports, `import()` with
   options and old deployments the deploy check never saw. Paths are symlink-resolved (`resolveDirs`), so a
   symlinked `DATA_DIR` still matches. Shims and the map are rewritten once per process (`prepareEntries`), so an
   upgrade replaces stale ones.
2. **Deploy-time check (early, clear error).** `apps.CheckDeployment` runs in `commit` for bundles, file puts and
   deletes. It follows imports from `api/**/*.js` (shared regex scanner `apps.ScanJS`) and refuses absolute paths,
   `file:` and relative paths that leave the app with `import_outside_app` (400). It also refuses any non-regular
   file in the tree. Bare, `npm:`, `node:` and missing imports are left alone: they only break the app's own
   function, and single-file puts must land in any order.
3. **`allow_read`** narrowed from the app dir to the deployment dir. It doesn't gate the graph, so it's tidy-up only.
4. **Error text.** One scrubber, `js/scrub.js`, makes the deployment's paths relative and turns map refusals into
   "Import refused: a function can only import files inside its own deployment." It also hides any other
   `file:///`, `DATA_DIR` (`HOARD_DATA_DIRS`, as given and symlink-resolved) or VFS path. The main service uses it
   for boot and worker errors, `runtime.js` (Go copies `scrub.js` into each entries dir) for `Uncaught exception:`,
   and the event worker for function-log console lines (`function-logs.md`). What user code returns itself is not
   scrubbed; it can only see VFS paths anyway.

Hardlinks: `cloneTree` only links files from the same app's previous deployment, and puts replace by rename, so no
link reaches another app. Bundles still refuse links outright.

## Not done

- Landlock filesystem rules for the runtime process. One process serves every app, so they can't separate apps.
  They'd need an allowlist of system paths (libs, certs) per distro.
- The VFS prefix is edge-runtime internals. If an upgrade moves it, every function fails closed with "Import
  refused". The e2e in-app import check catches that.

## api/-only bundles

`apps.ReservedTopDir` (`api`) is never stripped as a wrapper folder. A wrapper around it (`myapp/api/x.js`) is still
stripped once. The CLI validator and `validate.mjs` apply the same rule. `api_stripped` is gone, and the shared
fixtures cover both cases plus the new import escapes.
