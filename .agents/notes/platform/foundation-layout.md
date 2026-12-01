---
name: foundation-layout
description: Agent decision 2026-12-02 — repo layout of the platform rewrite (server/ Go module, apps/console + apps/admin, packages/sdk + packages/ui, legacy/go) and how pnpm build turns it into one dist/hoard binary.
---

# Foundation layout and build

**Status:** agent decision 2026-12-02, following `decision-go-core-dogfood-panels.md`.

## What

| Path             | Role                                                                                     |
| ---------------- | ---------------------------------------------------------------------------------------- |
| `server/`        | Go module `hoard.sharath.page/server`. `cmd/hoard` + `internal/*`. Also a pnpm workspace package (`@hoard/server`) so turbo orders it after the panels |
| `apps/console/`  | System app at `/`: landing, sign-in/up, invite accept, org console                       |
| `apps/admin/`    | System app at `/admin`: platform admin                                                    |
| `packages/sdk/`  | `@hoard/sdk`: core API client + wire types + slug rules. Consumed as TS source, no build |
| `packages/ui/`   | `@hoard/ui`: stock shadcn, styles, theme, motion tokens, helpers. Relative imports only  |
| `legacy/go/`     | Old file host (own `go.mod`, not built by CI/Docker). Reference for the data plane style |

`pnpm build` → turbo builds both panels (Vite) → `@hoard/server` build runs `scripts/embed-panels.mjs` (copies
`apps/*/dist` into `server/internal/sysapps/dist/<name>/`, gitignored except `.gitkeep`) → `go build` with
`CGO_ENABLED=0` → `dist/hoard`. `go build` without panels still works and serves a "panel not built" page.

## Why

- Go module in `server/` keeps the root a normal JS monorepo and the Go code self-contained.
- Two SPAs rather than one: each panel is a separate system app, matching how tenant apps will be deployed,
  and lets them move to their own hostnames independently. Cost: duplicated Vite/router setup (small).
- No `packages/db`: data access is Go. The zod/roles package from the original brief became `@hoard/sdk`
  (types + client) since there is no TS server.
- `@hoard/ui` uses relative imports internally because tsconfig `paths` are global per program and would
  collide with each app's own `@/` alias.
