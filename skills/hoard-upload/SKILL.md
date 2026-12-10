---
name: hoard-upload
description: Upload files to hoard.sharath.page, a private authenticated file host with expiring links (TTL up to 7 days) and native previews for video/reports. Use when the user wants to share a recording, report, log, or other artifact via a temporary authenticated link, and a HOARD_TOKEN is available.
---

# hoard.sharath.page

Private, invite-only file host. Uploads require a bearer token; shared links are public-by-link but expire automatically. Do not upload secrets.

## Upload (files <= 90 MiB)

```bash
curl -T <file> \
  -H "Authorization: Bearer $HOARD_TOKEN" \
  "https://hoard.sharath.page/t/$HOARD_TENANT/upload/<filename>?ttl=<duration>"
```

- The service is multitenant: `$HOARD_TENANT` selects the tenant namespace (e.g. `https://hoard.sharath.page/t/myteam/upload/...`). If `$HOARD_TENANT` is unset and the server runs legacy mode, use the unprefixed `/upload/<filename>` path instead.
- `-T` streams the file directly to storage (not a multipart POST).
- `<filename>` in the URL path sets the stored/displayed name — doesn't need to match the local path.
- `ttl` sets link expiry, up to 7 days (e.g. `ttl=3d`, `ttl=12h`).
- `$HOARD_TOKEN` must be set in the environment; there's no anonymous upload. Tokens only work for the tenant they were minted for.

## Large files (> 90 MiB, up to 5 GiB)

`hoard.sharath.page` sits behind Cloudflare Tunnel, which caps single HTTP requests at 100 MB. For files over 90 MiB (including 1 GB+ APKs, videos, or archives), use the chunked upload endpoints in 50 MiB chunks (or `cli/hoard-upload`, which chunks automatically):

```bash
BASE="https://hoard.sharath.page/t/$HOARD_TENANT"
FILE="<path>"
NAME="<filename>"
SIZE=$(wc -c < "$FILE" | tr -d '[:space:]')
CHUNK_MIB=50
CHUNK_BYTES=$((CHUNK_MIB * 1048576))

UPLOAD_ID=$(curl -fsS -X POST \
  -H "Authorization: Bearer $HOARD_TOKEN" \
  "$BASE/uploads?filename=$NAME&size=$SIZE&ttl=7d" \
  | sed -n 's/.*"upload_id"[[:space:]]*:[[:space:]]*"\([0-9a-f]*\)".*/\1/p')

OFFSET=0; INDEX=0
while [ "$OFFSET" -lt "$SIZE" ]; do
  REM=$((SIZE - OFFSET))
  LEN=$CHUNK_BYTES; [ "$REM" -lt "$LEN" ] && LEN=$REM
  dd if="$FILE" bs=1048576 skip=$((INDEX * CHUNK_MIB)) count=$CHUNK_MIB status=none \
    | curl -fsS -T - -H "Content-Length: $LEN" \
      -H "Authorization: Bearer $HOARD_TOKEN" \
      "$BASE/uploads/$UPLOAD_ID/chunks/$INDEX" >/dev/null
  OFFSET=$((OFFSET + LEN)); INDEX=$((INDEX + 1))
done

curl -fsS -X POST \
  -H "Authorization: Bearer $HOARD_TOKEN" \
  -H "Content-Type: application/json" \
  -d "{\"chunks\":$INDEX}" \
  "$BASE/uploads/$UPLOAD_ID/complete?format=text"
```

- `PUT .../uploads/<id>/chunks/<index>` is idempotent: retrying a failed chunk safely overwrites it.
- `DELETE .../uploads/<id>` aborts an in-progress upload and cleans up its chunks (abandoned uploads also expire after 1 hour).

## Auth failures

No/invalid token returns `401` with a JSON body:

```json
{"error":"missing bearer token"}
```

If this happens, ask the user for a valid `HOARD_TOKEN` rather than retrying — there's no fallback anonymous path.

## Notes

- Access is invite-only; the service itself may be offline/online depending on Sharath's infra.
- Native previews exist for video (seekable) and reports (inline HTML) — no special upload flag needed, previews are automatic based on content type.
- Links are public to anyone with the URL — treat uploads as shareable, not private, and never upload credentials/secrets.
