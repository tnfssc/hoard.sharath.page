# AGENTS.md — Hoard

## What Hoard is

A self-hostable file and media host in **one static binary**. The web SPA at `/` lets you upload, preview, share,
and manage files/media, API keys, and default expiry. The same binary also runs the CLI (`hoard login`,
`hoard upload`, `hoard files`).

**Agent memory: [`.agents/notes/`](.agents/notes/README.md) — read its README, then `platform/files-host.md`,
before building anything.**

## Status

Radical lean files host (2026-12-20, user decision): one Go package (`server/internal/hoard`) + one tiny React 19
SPA (`apps/console`), direct + chunked >50 MiB uploads, configurable TTL + optional never-expire, safe
`/f/{id}/{filename}` serving with Range seeking and same-origin XSS sandboxing or `FILES_DOMAIN`, built-in CLI,
and obsidian-black web UI with native View Transitions.

Archived platform prototype (apps, V8 edge functions, Access gateway, connectors, logs, relay, ACME, multi-org,
admin panel) lives untouched on branch `sharath/platform` if ever resumed.

When a note and the code disagree, the code wins — fix the note in the same change.

## Stack

- **Server + CLI (`server/`):** Go 1.27, stdlib-first (`net/http` mux, `CrossOriginProtection`), one `CGO_ENABLED=0`
  static binary (`~13 MB`). Only 2 direct Go dependencies: `modernc.org/sqlite` (pure Go) and `golang.org/x/crypto`
  (argon2id). Embedded migrations (`schema.sql`) and embedded SPA (`//go:embed all:dist`).
- **Web (`apps/console/`):** Tiny React 19 + Tailwind v4 SPA (`react`, `react-dom`, `lucide-react`, `sonner` — no
  router/query/Radix bloat), obsidian-black + butter-gold yellow (`--primary`), native View Transitions with
  watchdog protection.
- **Tooling:** pnpm, Node 24, TypeScript strict, oxlint, prettier, vitest. Tools pinned in `mise.toml`.

```
server/cmd/hoard/main.go   Binary entrypoint (server + CLI + healthcheck)
server/internal/hoard/     Single cohesive Go package: config, db, schema.sql, auth, files, serve, api, cli, dist/
apps/console/src/          Tiny React SPA: main, App, FilesView, Panels, api, ui, util, styles.css
docs/core-api.md           HTTP API reference
skills/hoard-upload/       Agent skill for uploading via API key / CLI
```

## Rules

### Product rules

- One binary is the product. Docker only wraps it (`distroless/static`). Nothing may require a sidecar service.
- Owner comes from the authenticated session or API key, never from a URL or body.
- Web UI talks only to `/_hoard/api/v1` over HTTP with no private endpoints.
- Self-host first: no email provider, no external services.

### Code rules

- Go: stdlib first; a new dependency needs a reason in the commit. Small files per concern. `gofmt`.
- All writes go through `DB.Write` (single serialized writer).
- Validate at the boundary (`decodeJSON` rejects unknown fields). Errors to users are `apiError` codes with human
  messages; everything else maps to `internal` and is logged, never shown.
- TypeScript strict; no `any` without a comment.
- Prefer deleting dead code over commenting it out. No backwards-compat shims unless asked.

### UI rules

- Semantic tokens only (`bg-primary`, `text-muted-foreground`); raw Tailwind colors are a review reject.
- Motion tokens live in `apps/console/src/styles.css` (`--ease`, `--dur-*`); respect `prefers-reduced-motion`.
- Loading = layout-stable skeletons.
- No form library: controlled state + `humanError()`.
- CSP is `script-src 'self'`: no inline scripts in `index.html`.

## Development

```bash
mise install          # go, node, pnpm
pnpm install
pnpm dev              # Go on :3000 proxying Vite HMR; data in ./.data
pnpm build            # console SPA -> embedded -> dist/hoard
pnpm run ci           # format:check, typecheck, lint, test, build
pnpm format
```

- Open http://localhost:3000. First account bootstraps (`SIGNUP_MODE=closed` default).
- Go only: `cd server && go test ./...`.
- Scratch files go in `.tmp/` (gitignored).

## Keeping agent memory current

- Notes live in `.agents/notes/<feature>/<slug>.md`, one fact per file, `name`/`description` frontmatter.
- Changed behavior → update the owning note in the same change.
- Never put secrets, tokens or personal data in notes.

## Commits

- Conventional Commits with a scope (`feat(server): …`, `feat(console): …`, `refactor: …`).
- Merge commits, no history rewrites. Don't push unless asked.
