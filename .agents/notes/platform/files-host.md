---
name: files-host
description: Lean standalone per-org file/media hosting built on Hoard core (2026-12-20 user decision); parked platform features, livesync, SMTP and tursogo removed on this branch (archived on sharath/platform).
---

# Files host (2026-12-20 user decision)

User decided on 2026-12-20 to replace `hoard.sharath.page` with a focused, minimal file/media host built on the
Hoard core (accounts, sessions, orgs, API keys, storage quotas, shadcn console/admin) and aggressively delete
unnecessary subsystems on this branch (`sharath/platform` retains the full platform prototype if ever resumed).

## What is built

- **Storage and schema (`server/internal/db/migrations/0001_init.sql`, `server/internal/files`):**
  - Pure-Go `modernc.org/sqlite` (static `CGO_ENABLED=0` binary, `distroless/static` Docker image).
  - `files` table (10-char base62 unguessable IDs, org-scoped, `expires_at` NULL for never-expire).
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
- **Console & admin UI (`apps/console`, `apps/admin`):**
  - Plain TanStack Query data layer (no custom SSE sync engine or TanStack DB).
  - Link-based invites and admin password resets (no SMTP stack).
  - Full-width obsidian-black playful theme with butter-gold yellow (`--primary`) accent, sticky top header nav
    with gliding active pill, and native View Transitions (hero→compact dropzone dock, in-grid uploading cards,
    shared-element Card ↔ Cinema Preview Stage morph with `←`/`→` stepping, gliding filter pills, inline expiry
    and inline two-step delete).
