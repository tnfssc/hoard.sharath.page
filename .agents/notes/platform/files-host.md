---
name: files-host
description: Standalone file/media hosting built on the platform core (2026-12-20 user decision); apps, functions and connectors parked behind ENABLE_APPS=false.
---

# Files host (2026-12-20 user decision)

User decided on 2026-12-20 to replace the legacy `hoard.sharath.page` file host using the platform core
(accounts, sessions, orgs, API keys, quotas, live sync, shadcn console/admin) and park apps, edge functions
and connectors for now.

## What is built

- **Parking flag:** `ENABLE_APPS` defaults to `false`. When off, `cmd/hoard` skips `dataplane.Setup`
  (no edge-runtime, egress proxy, apps, connectors, fnlogs or Access gateway), `/app` opens directly into
  the Files workspace, and console/admin hide Apps, Connectors and function-quota UI. Set `ENABLE_APPS=true`
  to restore them.
- **Storage and schema (`0013_files.sql`, `server/internal/files`):**
  - `files` table (10-char base62 unguessable IDs, org-scoped, `expires_at` NULL for never-expire) with
    change-log triggers feeding the `files` live sync shape (`server/internal/livesync/shapes_files.go`).
  - `orgs.default_file_ttl` per-org default TTL override (`""` inherits `FILES_DEFAULT_TTL`).
  - Blobs stored at `DATA_DIR/files/blobs/<id>`; in-progress chunks at `DATA_DIR/files/uploads/<upload_id>/`.
  - Storage quota (`org_usage.storage_bytes`) is recomputed by `store.RecomputeOrgUsage` across active
    app deployments + KV + unexpired files; expired files are swept by `files.Service.Run`.
- **Uploads (`/_hoard/api/v1/files...`):**
  - Direct upload: `POST /files` (multipart or raw) and `PUT /files/upload/{filename}` (≤ `FILES_CHUNK_MAX_BYTES`,
    default 95 MiB).
  - Chunked upload for large videos behind Cloudflare Tunnel (100 MB cap): `POST /files/uploads` →
    `PUT /files/uploads/{id}/chunks/{index}` (idempotent) → `POST /files/uploads/{id}/complete` (and `DELETE` abort).
  - `@hoard/sdk` (`hoard.files.upload`) and `hoard upload` CLI both auto-chunk files > 50 MiB with progress and retries.
- **Public serving (`/f/{id}/{filename}`):**
  - Full HTTP `Range` seeking via `http.ServeContent`, `Cross-Origin-Resource-Policy: cross-origin`, `?download=1`
    for attachment download.
  - Same-origin cookie protection: when `FILES_DOMAIN` is unset, safe media (`video/*`, `audio/*`, raster `image/*`,
    PDF, plain text/JSON/CSV/Markdown) serves inline with non-script CSP; scriptable types (`text/html`,
    `image/svg+xml`, XML, JS) get `Content-Security-Policy: sandbox` (opaque origin, no scripts, no cookie/API access).
  - When `FILES_DOMAIN` is set (e.g. `f.sharath.page`), `/f/...` on `CONTROL_HOST` redirects (`302`) to
    `FILES_DOMAIN`, and `FILES_DOMAIN` serves `/f/...` exclusively off the console cookie origin.
- **Console UI (`apps/console/src/components/files/files-workspace.tsx`):**
  - Drag-and-drop, multi-file picker, clipboard paste (`Cmd/Ctrl+V`), expiry picker (default + presets + optional
    Never expire), live chunked progress queue with cancel, search + media filter, live-synced media cards with
    inline image/video previews, preview modal with playback/download/expiry-edit, one-click Copy Link, delete.
  - Org default file expiry configurable in `/app/settings`.
