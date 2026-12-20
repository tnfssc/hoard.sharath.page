---
name: files-host
description: Low-maintenance lean standalone file/media host (2026-12-20 user decision); flat Go 1.27 SQLite server (1 Go dep) + strict TypeScript React 19/Tailwind v4 SPA (4 runtime deps, direct Vite->server/dist embed). Full platform prototype remains archived on sharath/platform.
---

# Files host (2026-12-20 user decision)

User decided on 2026-12-20 to replace `hoard.sharath.page` with a focused, low-maintenance file/media host
("low maintenance first, low code 2nd"; `sharath/platform` retains the full platform prototype if ever resumed).

## Architecture

- **Flat Go 1.27 server (`server/`, `package main`, ~2,700 LOC incl. tests):**
  - Only **1 direct Go dependency** (`modernc.org/sqlite` — pure Go, static `CGO_ENABLED=0` binary ~12 MB,
    `distroless/static` Docker image). Password hashing uses Go 1.27 stdlib `crypto/pbkdf2` (SHA-256, 210k iters).
  - 4 SQLite tables (`server/schema.sql`): `users`, `sessions`, `api_keys`, `files`. No orgs, members, invitations,
    admin panel, password resets, or separate quota tables. First account bootstraps; `SIGNUP_MODE=closed` default;
    optional `MAX_STORAGE_BYTES`; background sweeper cleans expired files and stale uploads.
  - Direct (`PUT /files/upload/{filename}`) and chunked (`POST /files/uploads` → `PUT .../chunks/{i}` →
    `POST .../complete`, `DELETE ...`) uploads, plus `PATCH /files/{id}` (expiry) and `DELETE /files/{id}`.
  - Public `/f/{id}/{filename}` serving with full HTTP `Range` seeking, `Cross-Origin-Resource-Policy: cross-origin`,
    `?download=1`, and same-origin `Content-Security-Policy: sandbox` for HTML/SVG (or `302` redirect to `FILES_DOMAIN`).
  - Built-in CLI (`hoard login`, `logout`, `whoami`, `upload`, `files [list|delete]`, `--json`, `HOARD_URL`/`HOARD_TOKEN`).
- **Typed React 19 + Tailwind v4 SPA (`apps/console/src/`, 10 focused files, ~2,700 LOC incl. CSS & tests):**
  - Only **4 runtime dependencies** (`react`, `react-dom`, `lucide-react`, `sonner` — no TanStack Router,
    TanStack Query, Radix UI, CVA, or `tw-animate-css`). Strict TypeScript, `oxlint`, `prettier`, and `vitest`.
  - Vite builds directly into `server/dist/` (embedded via `//go:embed all:dist` — no copy script).
  - Obsidian-black playful theme with butter-gold yellow (`--primary`), sticky top header with gliding `nav-pill`,
    watchdog-guarded directional View Transitions (`withViewTransition`), adaptive hero↔compact dropzone dock,
    clipboard paste, in-grid uploading cards, shared-element Card ↔ Cinema Preview Stage (`PreviewStage.tsx`,
    `←`/`→`/`Esc`), gliding filter pills, inline expiry `<select>`, inline two-step delete, API keys, and Settings.
