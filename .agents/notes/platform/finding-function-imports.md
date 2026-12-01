---
name: finding-function-imports
description: Verified 2026-12-02 against edge-runtime v1.80.0 — which imports a hoard function can use (relative files yes; bare, npm:, jsr:, node:, https: no) and the exact boot errors; supersedes the old skill's "no imports at all".
---

# What a function can import

**Status:** verified 2026-12-02 by deploying probe apps to a `-tags edgeruntime` build.

| Import in `api/x.js`                                        | Result                                                                                       |
| ----------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| `./_lib.js`, `../lib/shared.js` (in the deployment)         | loads                                                                                        |
| `await import("./_lib.js")` (literal)                        | loads                                                                                        |
| `import cfg from "./cfg.json" with { type: "json" }`         | loads                                                                                        |
| top-level `await`                                           | works                                                                                        |
| `lodash` (bare)                                             | 500 `boot_error`: `Relative import path "lodash" not prefixed with / or ./ or ../`             |
| `npm:lodash`                                                | 500 `boot_error`: fetching registry.npmjs.org fails (`unsuccessful tunnel`, egress refuses)   |
| `node:buffer`                                               | 500 `boot_error`: tries to fetch `@types/node` from npm, refused the same way                 |
| `https://esm.sh/...`                                        | 500 `boot_error`: `Requires import access to "esm.sh:443"`                                    |
| `with { type: "text" \| "bytes" }`                          | unsupported                                                                                   |
| no default export / CommonJS                                | 500 `boot_error`: `does not provide an export named 'default'`                                |
| `.ts` under `api/`                                          | never routed (gateway only maps `api/<p>.js`, `api/<p>/index.js`)                             |

- Runtime globals seen: `Deno` (env access throws `NotCapable`), `process` (reading `process.env` throws), `caches`,
  `navigator`, `structuredClone`, `atob`; no `Buffer`.
- So the validator allows relative imports that resolve to a file inside the app and errors on everything else
  (`server/internal/cli/validate.go`). Helpers under `api/` stay private (not served statically); helpers
  elsewhere load but are public, so the validator warns (`helper_public`).
- Relative imports used to leave the app directory (`gotcha-cross-app-module-import.md`). Since 2026-12-02 a
  function loads only files from its own deployment. The server refuses such deploys with `import_outside_app`;
  at run time they fail with "Import refused" (`fix-function-import-sandbox.md`). An absolute path into the
  function's own deployment still loads at run time, but deploys refuse it.
