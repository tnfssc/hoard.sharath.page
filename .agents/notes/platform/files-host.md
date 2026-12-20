---
name: files-host
description: Zero-dependency standalone file/media host (2026-12-20 user decision); flat Go 1.27 stdlib package + atomic state.json + zero-build embedded web UI (~2,000 LOC total, ~6 MB static binary). Full platform prototype remains archived on sharath/platform.
---

# Files host (2026-12-20 user decision)

User decided on 2026-12-20 to replace `hoard.sharath.page` with a focused, minimal file/media host and aggressively
delete every unnecessary layer (`sharath/platform` retains the full platform prototype if ever resumed).

## Zero-Dependency Architecture (~2,000 LOC, 0 Go deps, 0 npm deps)

- **Flat root Go 1.27 package (`main.go`, `store.go`, `api.go`, `cli.go`, `hoard_test.go`):**
  - **0 external Go dependencies** (`go.mod` has no `require` lines): `crypto/pbkdf2` (PBKDF2-HMAC-SHA256, 210k
    iterations), `net/http` + `CrossOriginProtection`, `embed`. Static `CGO_ENABLED=0` binary ~6 MB, wrapped in
    `distroless/static`.
  - **Atomic JSON store (`DATA_DIR/state.json`):** mutex-protected in-memory maps (`users`, `sessions`, `apiKeys`,
    `files`) persisted atomically via temp file + `Sync` + `os.Rename` (`0600`). No SQLite, no migrations.
  - First account bootstraps; `SIGNUP_MODE=closed` by default; optional `MAX_STORAGE_BYTES`; background sweeper
    removes expired files, expired sessions, and stale chunked upload directories.
  - Direct (`PUT /files/upload/{filename}`) and chunked (`POST /files/uploads` → `PUT .../chunks/{i}` →
    `POST .../complete`, `DELETE ...`) uploads, plus `PATCH /files/{id}` (expiry) and `DELETE /files/{id}`.
  - Public `/f/{id}/{filename}` serving with full HTTP `Range` seeking, `Cross-Origin-Resource-Policy: cross-origin`,
    `?download=1`, and same-origin `Content-Security-Policy: sandbox` for HTML/SVG (or `302` redirect to `FILES_DOMAIN`).
  - Built-in CLI (`hoard login`, `logout`, `whoami`, `upload`, `files [list|delete]`, `--json`, `HOARD_URL`/`HOARD_TOKEN`).
- **Zero-build embedded web UI (`web/index.html`, `theme.js`, `style.css`, `app.js`, `logo.svg`):**
  - Zero Node/pnpm/Vite/React/Tailwind — ~5 KB gzipped total, served via `//go:embed web` with CSP `script-src 'self'`.
  - Obsidian-black + butter-gold yellow theme, sticky top header with gliding `nav-pill`, watchdog-hardened
    directional native View Transitions (`withVT`), adaptive hero↔compact dropzone dock, clipboard paste (`Cmd/Ctrl+V`),
    in-grid uploading cards with progress & chunk counter, shared-element Card ↔ Cinema Preview Stage (`←`/`→`/`Esc`),
    gliding filter pills, inline expiry `<select>`, inline two-step delete, API keys, and Settings.
