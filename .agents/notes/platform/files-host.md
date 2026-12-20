---
name: files-host
description: Standalone per-org file/media hosting built on the Hoard core (2026-12-20 user decision); parked platform features removed on this branch (archived on sharath/platform).
---

# Files host (2026-12-20 user decision)

User decided on 2026-12-20 to replace `hoard.sharath.page` with a focused file/media host built on the Hoard
core (accounts, sessions, orgs, API keys, storage quotas, live sync, shadcn console/admin) and delete all
parked platform code (apps, edge functions, Access gateway, connectors, function logs, relay, ACME) from this
branch (`sharath/platform` retains the full platform prototype if ever resumed).

## What is built

- **Storage and schema (`server/internal/db/migrations/0001_init.sql`, `server/internal/files`):**
  - `files` table (10-char base62 unguessable IDs, org-scoped, `expires_at` NULL for never-expire) with
    change-log triggers feeding the `files` live sync shape (`server/internal/livesync/shapes_files.go`).
  - `orgs.default_file_ttl` per-org default TTL override (`""` inherits `FILES_DEFAULT_TTL`).
  - Blobs stored at `DATA_DIR/files/blobs/<id>`; in-progress chunks at `DATA_DIR/files/uploads/<upload_id>/`.
  - Storage quota (`org_usage.storage_bytes`) is the sole quota; `store.RecomputeOrgUsage` sums unexpired
    `files.size`, and expired files are swept by `files.Service.Run`.
- **Uploads (`/_hoard/api/v1/files...`):**
  - Direct upload: `PUT /files/upload/{filename}` (≤ `FILES_CHUNK_MAX_BYTES`, default 95 MiB).
  - Chunked upload for large videos behind Cloudflare Tunnel (100 MB cap): `POST /files/uploads` →
    `PUT /files/uploads/{id}/chunks/{index}` (idempotent) → `POST /files/uploads/{id}/complete` (and `DELETE` abort).
  - `@hoard/sdk` (`hoard.files.upload`) and `hoard upload` CLI both auto-chunk files > 50 MiB with progress and retries.
  - Expiry update (`PATCH /files/{id}` with `{"ttl": ...}`) and delete (`DELETE /files/{id}`).
- **Public serving (`/f/{id}/{filename}`):**
  - Full HTTP `Range` seeking via `http.ServeContent`, `Cross-Origin-Resource-Policy: cross-origin`, `?download=1`
    for attachment download.
  - Same-origin cookie protection: when `FILES_DOMAIN` is unset, safe media (`video/*`, `audio/*`, raster `image/*`,
    PDF, plain text/JSON/CSV/Markdown) serves inline with non-script CSP; scriptable types (`text/html`,
    `image/svg+xml`, XML, JS) get `Content-Security-Policy: sandbox` (opaque origin, no scripts, no cookie/API access).
  - When `FILES_DOMAIN` is set (e.g. `f.sharath.page`), `/f/...` on `CONTROL_HOST` redirects (`302`) to
    `FILES_DOMAIN`, and `FILES_DOMAIN` serves `/f/...` exclusively off the console cookie origin.
- **Console UI (`apps/console/src/components/files/files-workspace.tsx`):**
  - Obsidian-black playful theme with butter-gold yellow (`--primary`) accent and native View Transitions.
  - Adaptive dropzone dock (hero when empty, compact bar once files exist), multi-file picker, clipboard paste
    (`Cmd/Ctrl+V`), in-grid uploading cards, shared-element Card ↔ Cinema Preview Stage morph (`←`/`→` stepping),
    gliding filter/sidebar pills, inline expiry menu, inline two-step delete, and org default expiry in `/app/settings`.
