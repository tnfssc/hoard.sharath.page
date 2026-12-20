---
name: files-host
description: Radical lean standalone file/media host (2026-12-20 user decision); collapsed into one Go package (server/internal/hoard) and a tiny zero-bloat React 19 SPA (apps/console). Full platform prototype remains archived on sharath/platform.
---

# Files host (2026-12-20 user decision)

User decided on 2026-12-20 to replace `hoard.sharath.page` with a focused, minimal file/media host and aggressively
delete all unnecessary code (`sharath/platform` retains the full platform prototype if ever resumed).

## Architecture (Radical Lean Pass)

- **One Go package (`server/internal/hoard` + `server/cmd/hoard/main.go`, ~1,500 LOC including tests):**
  - Pure-Go `modernc.org/sqlite` + `golang.org/x/crypto` (2 direct Go deps; static `CGO_ENABLED=0` binary ~13 MB;
    `distroless/static` Docker image).
  - 4 SQLite tables (`schema.sql`): `users`, `sessions`, `api_keys`, `files`. No orgs, members, invitations,
    admin panel, password resets, or separate quota tables. First account bootstraps; `SIGNUP_MODE=closed` default.
  - Blobs stored at `DATA_DIR/files/blobs/<id>`; staged uploads at `DATA_DIR/files/uploads/<upload_id>/`; optional
    per-user storage cap via `MAX_STORAGE_BYTES`; background sweeper removes expired files and stale uploads.
  - Direct (`PUT /files/upload/{filename}`) and chunked (`POST /files/uploads` → `PUT .../chunks/{i}` →
    `POST .../complete`, `DELETE ...`) uploads, plus `PATCH /files/{id}` (expiry) and `DELETE /files/{id}`.
  - Public `/f/{id}/{filename}` serving with full HTTP `Range` seeking, `Cross-Origin-Resource-Policy: cross-origin`,
    `?download=1`, and same-origin `Content-Security-Policy: sandbox` for HTML/SVG (or `302` redirect to `FILES_DOMAIN`).
  - Built-in CLI (`hoard login`, `logout`, `whoami`, `upload`, `files [list|delete]`, `--json`, `HOARD_URL`/`HOARD_TOKEN`).
- **One tiny React 19 SPA (`apps/console/src/`, 8 source files + unit tests):**
  - Only 4 runtime dependencies (`react`, `react-dom`, `lucide-react`, `sonner` — no TanStack Router, TanStack Query,
    Radix UI, CVA, or `tw-animate-css`).
  - Obsidian-black playful theme with Hoard butter-gold yellow (`--primary: oklch(0.88 0.175 95)`), sticky top header
    with gliding active pill, and watchdog-hardened native View Transitions (`withViewTransition` with `data-vt-dir`,
    adaptive hero↔compact dropzone dock, in-grid uploading cards, shared-element Card ↔ Cinema Preview Stage morph
    with `←`/`→`/`Esc` stepping, gliding filter pills, styled native `<select>` expiry pickers, inline two-step delete).
