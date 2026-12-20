---
name: zevium-reuse
description: What to copy from ~/Code/zevium for the platform rewrite (structure, shell, guards, notes) and where its legacy Better Auth + Drizzle + Turso code lives.
---

# Reusing zevium

Surveyed 2026-12-01. Zevium = pnpm + Turborepo, TanStack Start web app, Convex, Clerk, CF Worker gateway.

## Key find

Zevium's **pre-rebuild stack was Better Auth + Drizzle + Turso**, deleted in commit `90a349dd`. Read it with
`git -C ~/Code/zevium show '90a349dd^:<path>'`:
`src/lib/server/auth.tsx` (betterAuth + drizzle sqlite adapter, organization, apiKey, twoFactor,
tanstackStartCookies), `src/lib/server/organization-access.ts`, `src/lib/auth/index.ts`,
`src/routes/api/auth/$.ts`, `src/db/index.ts` (`@libsql/client` + `drizzle-orm/libsql`), `src/db/schema.ts`,
`drizzle.config.ts` (dialect `turso`), `src/env/server.ts`, `src/routes/auth/*`, `src/lib/email/templates/*`.

## Copy (current tree)

- Root: `package.json` script layering (`ci:static`, `ci:pr`, `routes:check`), `turbo.json`,
  `pnpm-workspace.yaml`, `mise.toml`, `.editorconfig`, `.oxlintrc.json`, `.github/workflows/ci.yml`,
  `.github/actions/setup/action.yml`, `t3.json`, `scripts/copy-worktree-env.mjs`.
- Web: `apps/web/{components.json,tsconfig.json,vitest.config.ts}`, `src/router.tsx` (minus Convex),
  `src/start.ts` (keep CSRF), `src/routes/__root.tsx`, `src/routes/{app,admin}.tsx` guard+layout shape,
  `src/lib/{principal-cache,ssr-query,return-path,auth-redirect,human-error,security-headers,motion}.ts`,
  `src/styles.css`, `src/components/{app-sidebar,app-header,admin-header,theme-*,route-error}.tsx`,
  `src/components/ui/*` (stock shadcn new-york/neutral), `components/motion/*`.
- Patterns: tenant from session never from URL (`convex/lib/auth.ts` guard chain → Drizzle helpers on Better
  Auth `activeOrganizationId`); platform admin via `ADMIN_USER_IDS` env allowlist; two org roles
  admin/member; principal-keyed cache isolation; no form library (controlled state + human-error map);
  co-located vitest; e2e as bash + agent-browser.
- Notes: `.agents/notes/README.md`, `features/_template.md`, `decisions/README.md` format, AGENTS.md sections
  (minus the persona block).

## Replace

All Convex (realtime → TanStack DB collections), all Clerk (UI, middleware, org switcher, API keys → Better
Auth plugins), all Cloudflare build bits (vite plugin, wrangler, ASSETS) → Nitro node-server target in Docker.
