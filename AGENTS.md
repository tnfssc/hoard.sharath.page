# AGENTS.md — Hoard

## What Hoard is

A self-hostable "mini Cloudflare Workers + Pages + Access" in **one binary**. Users belong to orgs. A platform
admin panel manages users, orgs and per-org quotas; a client console lets org members manage their sites, apps,
files and API keys. Apps (static files + small functions), the functions runtime, domains/TLS, the live sync
engine and connectors are being designed in parallel; this tree is the foundation they plug into.

**Agent memory: [`.agents/notes/`](.agents/notes/README.md) — read its README, then the feature folder you are
touching, before building anything.** Start with `platform/brief.md` (what the user asked for),
`platform/decision-go-core-dogfood-panels.md` (the shape) and `platform/open-questions.md`.

## Status

Foundation built (2026-12-02): Go core (auth, sessions, orgs, members, invitations, API keys, quotas, admin
API), console + admin panels, Docker image. Live sync built (2026-12-02): scoped SSE feed (`livesync`),
`@hoard/sync` TanStack DB collections, live panel lists. Not built: apps/deploys, functions runtime, host
routing/domains, Access, connectors, metering. The old Go file host lives in `legacy/go/` for reference only.

Access gateway built (2026-12-02): per-app policies, control-host handshake, revocable app sessions, identity
JWT for functions (`server/internal/access`, `docs/access.md`, notes `platform/access-*.md`).

Apps UI built (2026-12-02): live apps/deployments/usage shapes, console app list, create, upload with local
bundle checks, rollback, access policy, usage charts; admin apps list (`platform/apps-console.md`).

Connectors + Access console built (2026-12-02): live `connections` shape, Connectors page,
Account (my connections, signed-in apps), org Settings (default access policy), app binding status, grouped
navigation (`platform/{connectors-console,access-console,decision-console-ia}.md`).

Composio connectors (2026-12-02, user decision): OAuth APIs go through an org's Composio key (`composio`
connections, `"as": "app" | "viewer"`); hoard's own OAuth2 broker was removed
(`platform/decision-composio-connectors.md`, `docs/connectors.md#composio`).

Function logs built (2026-12-02): opt-in per app, console lines + per-request records, SSE tail, `hoard logs`,
console Logs tab (`server/internal/fnlogs`, `docs/logs.md`, notes `platform/function-logs.md`).

App hostnames (2026-12-02): `<app>.<org>.<APPS_DOMAIN>` by default, `HOSTNAME_SCHEME=flat` for `<app>--<org>`
(free-plan Cloudflare); labels unique per org; `/_hoard/tls/ask` for on-demand TLS
(`server/internal/config/apphosts.go`, `docs/cloudflare-tunnel.md`, `docs/deploy.md#tls`, notes
`platform/decision-nested-org-hostnames.md`).

Files host (2026-12-20, user decision): standalone per-org file/media hosting (`server/internal/files`,
`livesync` `files` shape, direct + chunked >50 MiB uploads, configurable TTL + optional never-expire,
safe `/f/{id}/{filename}` serving with same-origin XSS sandboxing or `FILES_DOMAIN`, `hoard upload` CLI,
dropzone + live media gallery in console); apps, functions and connectors parked behind `ENABLE_APPS=false`
(`platform/files-host.md`).

When a note and the code disagree, the code wins — fix the note in the same change.

## Stack

- **Core:** Go 1.27, stdlib-first (`net/http` mux, `CrossOriginProtection`), one `CGO_ENABLED=0` binary.
  DB via `database/sql`: `modernc.org/sqlite` (default, `DB_DRIVER=sqlite`) or `tursogo` (`DB_DRIVER=turso`), same SQL, same file.
  Hand-written queries, embedded migrations, trigger-fed `changes` log. argon2id (`golang.org/x/crypto`).
- **Panels:** React 19 SPAs, Vite, TanStack Router (file routes), TanStack DB live collections for lists
  (`@hoard/sync`) + TanStack Query for the rest,
  shadcn/ui stock new-york/neutral, Tailwind v4, motion tokens from zevium. Built, then embedded via `go:embed`.
- **Workspace:** pnpm + Turborepo, Node 24, TypeScript strict, oxlint, prettier, vitest. Tools pinned in
  `mise.toml`.

```
server/            Go module: cmd/hoard, internal/{api,auth,config,db,livesync,quota,slug,store,sysapps}
apps/console/      System app at "/": landing, auth, invites, org console
apps/admin/        System app at "/admin": platform admin
packages/sdk/      @hoard/sdk: core API client + wire types (+ slug rules shared with Go)
packages/sync/     @hoard/sync: TanStack DB collections over the live sync feed
packages/ui/       @hoard/ui: shadcn components, theme, styles, motion tokens, helpers
docs/core-api.md   Core API reference
docs/access.md     Access gateway: policies, identity headers for functions
docs/logs.md       Function logs: opt-in, what is recorded, limits, hoard logs
legacy/go/         Previous file-host prototype (not built or shipped)
skills/, wisdom/   Agent skills and project lore (kept from the prototype)
```

## Rules

### Product rules

- One binary is the product. Docker only wraps it. Nothing may require a sidecar service to run.
- Tenant comes from the session's active org (or the API key's org), never from a URL or body.
- Panels are system apps: they talk to the core API over HTTP like any tenant app. No private endpoints, no
  shared Go/TS code paths. Server-side glue a panel needs goes into the core API for now (candidate to move to
  the panel's `api/` once the runtime exists).
- Self-host first: no required email provider, no required external services. Show links instead of mailing.

### Code rules

- Go: stdlib first; a new dependency needs a reason in the commit. Small files per concern. `gofmt`.
- SQL stays portable SQLite (both drivers run every test). All writes go through `store.Write` (single writer,
  returns `txid`). New synced tables get triggers listing columns explicitly; never log secrets.
- Validate at the boundary (`decode` rejects unknown fields). Errors to users are `apiError` codes with
  human messages; everything else maps to `internal` and is logged, never shown.
- TypeScript strict; no `any` without a comment. Server data access lives in `src/lib/hoard.ts`: lists are
  live collections (`live`, one set per principal), everything else query options. A new list = a sync shape
  plus a collection, not a query (`platform/sync-feed.md`, `platform/sync-client.md`).
- Prefer deleting dead code over commenting it out. No backwards-compat shims unless asked.

### UI rules (from zevium)

- Stock shadcn components, unmodified, in `packages/ui`. Semantic tokens only (`bg-primary`,
  `text-muted-foreground`); raw Tailwind colors are a review reject.
- Animation values from `packages/ui/src/lib/motion.ts` / CSS vars (`--ease`, `--dur-*`); respect
  `prefers-reduced-motion`.
- Loading = layout-stable skeletons; use `isPending`. Mutations: `.mutate()` in handlers.
- No form library: controlled state + `humanError()`.
- CSP is `script-src 'self'`: no inline scripts in `index.html`.

## Development

```bash
mise install          # go, node, pnpm
pnpm install
pnpm dev              # Go on :3000 proxying both Vite dev servers (HMR); data in ./.data
pnpm build            # panels → embedded → dist/hoard
pnpm typecheck && pnpm lint && pnpm test && pnpm build   # must all pass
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
