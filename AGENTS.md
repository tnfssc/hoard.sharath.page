# AGENTS.md — Hoard

## What Hoard is

A self-hostable file and media host in **one binary**. Users belong to orgs. A client console at `/` lets org
members upload, preview, share, and manage files/media, members, invitations, and API keys; a platform admin
panel at `/admin` manages users, orgs, and per-org storage quotas. The same binary also runs the CLI
(`hoard upload`, `hoard files`, `hoard login`).

**Agent memory: [`.agents/notes/`](.agents/notes/README.md) — read its README, then the feature folder you are
touching, before building anything.** Start with `platform/files-host.md`.

## Status

Files host (2026-12-20, user decision): standalone per-org file/media hosting (`server/internal/files`,
`livesync` `files` shape, direct + chunked >50 MiB uploads, configurable TTL + optional never-expire,
safe `/f/{id}/{filename}` serving with Range seeking and same-origin XSS sandboxing or `FILES_DOMAIN`,
`hoard upload` / `hoard files` CLI, obsidian-black console gallery with View Transitions).

Archived platform prototype (apps, V8 edge functions, Access gateway, connectors, function logs, relay, ACME)
lives untouched on branch `sharath/platform` if ever resumed; this branch keeps only the core + files host.

When a note and the code disagree, the code wins — fix the note in the same change.

## Stack

- **Core:** Go 1.27, stdlib-first (`net/http` mux, `CrossOriginProtection`), one `CGO_ENABLED=0` binary.
  DB via `database/sql`: `modernc.org/sqlite` (default, `DB_DRIVER=sqlite`) or `tursogo` (`DB_DRIVER=turso`),
  same SQL, same file. Hand-written queries, embedded migrations, trigger-fed `changes` log. argon2id
  (`golang.org/x/crypto`).
- **Panels:** React 19 SPAs, Vite, TanStack Router (file routes), TanStack DB live collections for lists
  (`@hoard/sync`) + TanStack Query for the rest, shadcn/ui stock new-york/neutral, Tailwind v4, native View
  Transitions. Built, then embedded via `go:embed`.
- **Workspace:** pnpm + Turborepo, Node 24, TypeScript strict, oxlint, prettier, vitest. Tools pinned in
  `mise.toml`.

```
server/            Go module: cmd/hoard, internal/{api,auth,cli,config,db,files,livesync,mail,quota,slug,store,sysapps}
apps/console/      System app at "/": landing, auth, invites, files gallery & org console
apps/admin/        System app at "/admin": platform admin
packages/sdk/      @hoard/sdk: core API client + wire types (+ slug rules shared with Go)
packages/sync/     @hoard/sync: TanStack DB collections over the live sync feed
packages/ui/       @hoard/ui: shadcn components, theme, styles, view-transition helper
docs/core-api.md   Core API reference
skills/hoard-upload/ Agent skill for uploading via API key / CLI
```

## Rules

### Product rules

- One binary is the product. Docker only wraps it. Nothing may require a sidecar service to run.
- Tenant comes from the session's active org (or the API key's org), never from a URL or body.
- Panels are system apps: they talk to the core API over HTTP with no private endpoints and no shared Go/TS
  code paths.
- Self-host first: no required email provider, no required external services. Show links instead of mailing.

### Code rules

- Go: stdlib first; a new dependency needs a reason in the commit. Small files per concern. `gofmt`.
- SQL stays portable SQLite (both drivers run every test). All writes go through `store.Write` (single writer,
  returns `txid`). Synced tables have triggers listing columns explicitly; never log secrets.
- Validate at the boundary (`decode` rejects unknown fields). Errors to users are `apiError` codes with
  human messages; everything else maps to `internal` and is logged, never shown.
- TypeScript strict; no `any` without a comment. Server data access lives in `src/lib/hoard.ts`: lists are
  live collections (`live`, one set per principal), everything else query options.
- Prefer deleting dead code over commenting it out. No backwards-compat shims unless asked.

### UI rules

- Stock shadcn components, unmodified, in `packages/ui`. Semantic tokens only (`bg-primary`,
  `text-muted-foreground`); raw Tailwind colors are a review reject.
- Motion tokens live in `packages/ui/src/styles.css` (`--ease`, `--dur-*`); respect `prefers-reduced-motion`.
- Loading = layout-stable skeletons; use `isPending`. Mutations: `.mutate()` in handlers.
- No form library: controlled state + `humanError()`.
- CSP is `script-src 'self'`: no inline scripts in `index.html`.

## Development

```bash
mise install          # go, node, pnpm
pnpm install
pnpm dev              # Go on :3000 proxying both Vite dev servers (HMR); data in ./.data
pnpm build            # panels → embedded → dist/hoard
pnpm run ci           # format:check, typecheck, lint, test, build
pnpm format
```

- Open http://localhost:3000. The first account becomes platform admin.
- Go only: `cd server && go test ./...`. Driver matrix runs in `internal/db` and `internal/api` tests.
- Scratch files go in `.tmp/` (gitignored).
- E2E: run the binary from an empty dir and drive it with `agent-browser` (see `platform/verification.md`).

## Keeping agent memory current

- Notes live in `.agents/notes/<feature>/<slug>.md`, one fact per file, `name`/`description` frontmatter.
  Conventions: [.agents/notes/README.md](.agents/notes/README.md).
- Changed behavior → update the owning note in the same change. User decision → a decision note.
- Questions for the user → append to `.agents/notes/platform/open-questions.md` with the default you took.
- Never put secrets, tokens or personal data in notes.

## Commits

- Conventional Commits with a scope (`feat(server): …`, `feat(console): …`, `build(docker): …`).
- Merge commits, no history rewrites. Don't push unless asked.
