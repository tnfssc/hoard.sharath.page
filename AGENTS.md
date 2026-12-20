# AGENTS.md — Hoard

## What Hoard is

A self-hostable file and media host in **one zero-dependency Go binary** (~6 MB). The embedded web UI at `/` lets
you upload, preview, share, and manage files/media, API keys, and default expiry. The same binary also runs the CLI
(`hoard login`, `hoard upload`, `hoard files`).

**Agent memory: [`.agents/notes/`](.agents/notes/README.md) — read its README, then `platform/files-host.md`,
before building anything.**

## Status

Zero-dependency lean files host (2026-12-20, user decision): one flat Go 1.27 stdlib package (`main.go`, `store.go`,
`api.go`, `cli.go`, `hoard_test.go`) + embedded zero-build web UI (`web/index.html`, `theme.js`, `style.css`,
`app.js`, `logo.svg`). Zero Go dependencies, zero npm/Node/Vite/React/SQLite.

Archived platform prototype (apps, V8 edge functions, Access gateway, connectors, logs, relay, ACME, multi-org,
admin panel) lives untouched on branch `sharath/platform` if ever resumed.

When a note and the code disagree, the code wins — fix the note in the same change.

## Layout

```
go.mod            Zero external Go dependencies (Go 1.27 stdlib only)
main.go           Binary entrypoint (server + CLI + healthcheck + sweeper)
store.go          Config, TTL parsing, PBKDF2-SHA256 auth, rate limiter, atomic state.json store
api.go            HTTP API (/_hoard/api/v1), direct + chunked uploads, /f/ Range/CSP serving, //go:embed web
cli.go            CLI subcommands (login, logout, whoami, upload, files, --json)
hoard_test.go     Unit, HTTP, chunked upload, Range, CSP sandbox, FILES_DOMAIN, and CLI tests
web/              Zero-build obsidian-black UI: index.html, theme.js, style.css, app.js, logo.svg
docs/core-api.md  HTTP API reference
skills/hoard-upload/ Agent skill for uploading via API key / CLI
```

## Rules

- **Zero dependencies by default:** Go stdlib only (`crypto/pbkdf2`, `net/http` + `CrossOriginProtection`, `embed`).
  A new dependency needs an explicit reason.
- **One binary is the product.** Docker only wraps it (`distroless/static`). No Node, no sidecar services.
- **Owner comes from the authenticated session or API key**, never from a URL or body.
- **Atomic writes:** all metadata writes go through `store.write` (mutex + atomic temp-file rename to `state.json`).
- **Validate at the boundary:** `decodeJSON` rejects unknown fields. User-facing errors use `apiError`; unexpected
  errors log server-side and return `internal`.
- **UI craft:** semantic CSS custom properties only, native View Transitions (`withVT` with 450ms watchdog),
  respect `prefers-reduced-motion`, CSP `script-src 'self'` (no inline scripts, no unescaped `innerHTML`).

## Development

```bash
gofmt -w .
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/hoard .
```

- Open http://localhost:3000. First account bootstraps (`SIGNUP_MODE=closed` default).
- Scratch files go in `.tmp/` (gitignored).

## Commits

- Conventional Commits (`feat: …`, `fix: …`, `refactor: …`).
- Merge commits, no history rewrites. Don't push unless asked.
