---
name: hoard-upload
description: Upload videos, photos, reports, logs, or other files to a Hoard server with optional TTL expiry (or never expire) and instant shareable links. Use when the user wants to share a recording, image, report, or artifact via a link and a Hoard API key (`hrd_...`) is available.
---

# Hoard file upload

Upload files to Hoard via the `hoard` CLI or `curl` using an API key (`hrd_...` created on the **API keys** page).

## Upload with the CLI (recommended — auto-chunks >50 MiB)

```bash
hoard upload recording.mp4               # uses user/server default expiry
hoard upload recording.mp4 --ttl 7d      # custom expiry (1h, 24h, 3d, 7d, 30d)
hoard upload photo.png --ttl never       # never expires
```

## Upload with `curl` (files ≤ 95 MiB)

```bash
curl -fsS -T recording.mp4 \
  -H "Authorization: Bearer $HOARD_TOKEN" \
  "${HOARD_URL}/_hoard/api/v1/files/upload/recording.mp4?format=text&ttl=3d"
```

- `ttl` is optional; omit it to use your account/server default, or pass a duration (`24h`, `3d`, `7d`, `30d`) or `never`.
- `format=text` returns only the public URL (`/f/<id>/<filename>`).

## Large files (> 95 MiB behind Cloudflare)

Use `hoard upload` (chunks automatically in 50 MiB parts) or the chunked API:
1. `POST /_hoard/api/v1/files/uploads` with JSON `{"filename":"video.mp4","size":123456789,"ttl":"7d"}` → `{"uploadId","chunkSize"}`
2. `PUT /_hoard/api/v1/files/uploads/<uploadId>/chunks/<0-based-index>` (idempotent)
3. `POST /_hoard/api/v1/files/uploads/<uploadId>/complete?format=text` with JSON `{"chunks":N}`

## Notes

- Links (`/f/<id>/<filename>`) are public to anyone with the unguessable URL — never upload secrets or credentials.
- Videos and audio stream with full HTTP Range seeking; images render inline.
