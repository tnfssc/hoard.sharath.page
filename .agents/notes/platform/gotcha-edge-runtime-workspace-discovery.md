---
name: gotcha-edge-runtime-workspace-discovery
description: Verified 2026-12-02 — edge-runtime walks up from a module to the nearest package.json and bundles that project's node_modules into the worker; hoard writes empty deno.json/package.json stop markers.
---

# edge-runtime slurps ancestor projects

**Status:** verified 2026-12-02 with edge-runtime v1.80.0 `-v` logs.

- To build a worker's eszip, Deno config discovery walks up from the module directory.
  - Above a test `DATA_DIR` it found `/home/.../host.sharath.page/package.json` and added that project's
    `node_modules` (workerd binaries included) to the VFS.
  - Main service boot took 1.7–5 s instead of 34 ms.
- Besides the slowness, ancestor files end up inside tenant isolates' VFS.
- Fix in hoard: `writeStopMarkers` puts `{}` `deno.json` and `package.json` files in the runtime JS dir, in each
  app dir and in each entries dir. Keep them if the layout changes.
- Related: `maybeModuleCode` (inline entry) can't import files by absolute URL. It fails with "Module not found"
  because the synthetic `/src/index.ts` root breaks the VFS keys. Use `maybeEntrypoint` with a file on disk.
- Related: user modules importing `node:*` fail to boot.
  - The runtime fetches `@types/node` from npm through the egress proxy, which refuses unattributed traffic.
  - Functions are standalone modules anyway (hoard-app skill).
