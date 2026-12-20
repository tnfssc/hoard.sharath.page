# AGENTS.md — Hoard

## What Hoard is

A self-hostable file and media host in **one static binary** (~12 MB). The embedded React SPA at `/` lets you
upload, preview, share, and manage files/media, API keys, and default expiry. The same binary also runs the CLI
(`hoard login`, `hoard upload`, `hoard files`).

**Agent memory: [`.agents/notes/`](.agents/notes/README.md) — read its README, then `platform/files-host.md`,
before building anything.**

## Status

Low-maintenance lean files host (2026-12-20, user decision): one flat Go 1.27 `package main` (`server/`) with pure-Go
SQLite (`modernc.org/sqlite`, 1 direct Go dep) + one strict-TypeScript React 19 + Tailwind v4 SPA (`apps/console/`,
4 runtime deps, Vite builds straight into `server/dist/` for `//go:embed all:dist`).

Archived platform prototype (apps, V8 edge functions, Access gateway, connectors, logs, relay, ACME, multi-org,
admin panel) lives untouched on branch `sharath/platform` if ever resumed.

When a note and the code disagree, the code wins — fix the note in the same change.

## Layout

```
server/               Flat Go 1.27 package main (1 direct dep: modernc.org/sqlite)
  main.go             Entrypoint (serve, healthcheck, version, CLI dispatch)
  config.go           Env parsing, TTL parsing/formatting, URL helpers
  db.go + schema.sql  SQLite WAL connection + serialized DB.Write + 4 tables
  auth.go             Go stdlib crypto/pbkdf2-SHA256, tokens, rate limiter
  files.go            Blob staging, chunked sessions, quota check, sweeper
  serve.go            /f/ Range + CSP sandbox + FILES_DOMAIN, //go:embed all:dist
  api.go              /_hoard/api/v1 HTTP handlers, CSRF & sliding cookie middleware
  cli.go              CLI subcommands (login, logout, whoami, upload, files, --json)
  hoard_test.go       Unit, HTTP, chunked, Range, CSP sandbox, FILES_DOMAIN, CLI tests
apps/console/src/     Strict TypeScript React 19 + Tailwind v4 SPA (4 runtime deps)
  main.tsx, App.tsx, FilesView.tsx, PreviewStage.tsx, Panels.tsx, api.ts, ui.tsx, util.ts, util.test.ts, styles.css
docs/core-api.md      HTTP API reference
skills/hoard-upload/  Agent skill for uploading via API key / CLI
```

## Rules

- **Low maintenance first, low code second:** keep strong typing (`tsc`, `oxlint`, `go vet`, `go test -race`),
  real ACID SQLite, and small single-concern files — avoid both framework bloat and brittle hand-rolled JS/JSON storage.
- **Minimal dependencies:** Go stdlib + `modernc.org/sqlite` only (`crypto/pbkdf2`, `net/http` + `CrossOriginProtection`,
  `embed`). Web runtime deps: `react`, `react-dom`, `lucide-react`, `sonner` only.
- **One binary is the product.** Docker only wraps it (`distroless/static`). No sidecar services.
- **Owner comes from the authenticated session or API key**, never from a URL or body.
- **All DB writes go through `DB.Write`** (single serialized writer).
- **Validate at the boundary:** `decodeJSON` rejects unknown fields. User-facing errors use `apiError`; unexpected
  errors log server-side and return `internal`.
- **UI craft:** semantic CSS tokens only (`bg-primary`, `text-muted-foreground`), native View Transitions
  (`withViewTransition` with 450ms watchdog), respect `prefers-reduced-motion`, CSP `script-src 'self'`.

## Development

```bash
mise install && pnpm install
pnpm dev              # Go on :3000 proxying Vite HMR; data in ./.data
pnpm build            # Vite -> server/dist -> dist/hoard
pnpm run ci           # format:check, typecheck, lint, test (Vitest + Go -race), build
pnpm format
```

- Open http://localhost:3000. First account bootstraps (`SIGNUP_MODE=closed` default).
- Scratch files go in `.tmp/` (gitignored).

## Commits

- Conventional Commits (`feat: …`, `fix: …`, `refactor: …`).
- Merge commits, no history rewrites. Don't push unless asked.
