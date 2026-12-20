# Core API (`/_hoard/api/v1`)

All endpoints live under `/_hoard/api/v1`. Non-GET requests from a browser require the `X-Hoard-CSRF: 1` header
(skipped for `Authorization: Bearer hrd_…` requests). Error responses have the shape
`{"error":{"code":"...","message":"..."}}`.

## Auth & account

| Method & Path               | Body                           | Response                                                                |
| --------------------------- | ------------------------------ | ----------------------------------------------------------------------- |
| `GET /config`               | —                              | Server config (`signupMode`, `needsBootstrap`, `googleEnabled`, limits) |
| `GET /auth/google/start`    | —                              | `302` redirect to Google OAuth 2.0 + PKCE                               |
| `GET /auth/google/callback` | `?code=&state=`                | Exchanges code, sets session cookie, `302` redirect to `/`              |
| `POST /auth/sign-up`        | `{ name, email, password }`    | `201 { user }` + session cookie                                         |
| `POST /auth/sign-in`        | `{ email, password }`          | `200 { user }` + session cookie                                         |
| `POST /auth/sign-out`       | —                              | `200 { ok: true }`                                                      |
| `GET /me`                   | —                              | `200 { user, via?, storageBytes?, limitBytes? }`                        |
| `PATCH /me/settings`        | `{ defaultFileTtl }`           | `200 { defaultFileTtl }`                                                |
| `GET /api-keys`             | —                              | `200 { apiKeys: [...] }`                                                |
| `POST /api-keys`            | `{ name }` (session auth only) | `201 { apiKey, key }` (`key` shown once)                                |
| `DELETE /api-keys/{id}`     | —                              | `200 { ok: true }`                                                      |

## Files

| Method & Path                            | Body / Query                             | Response                                  |
| ---------------------------------------- | ---------------------------------------- | ----------------------------------------- |
| `GET /files`                             | —                                        | `200 { files, storageBytes, limitBytes }` |
| `PUT /files/upload/{filename}`           | Raw bytes; `?ttl=7d&format=text`         | `201 { file }` (or plain URL with `text`) |
| `POST /files/uploads`                    | `{ filename, size, contentType?, ttl? }` | `201 { uploadId, chunkSize, expiresAt }`  |
| `PUT /files/uploads/{id}/chunks/{index}` | Raw chunk bytes (0-based, idempotent)    | `200 { index, bytes }`                    |
| `POST /files/uploads/{id}/complete`      | `{ chunks }`; optional `?format=text`    | `201 { file }` (or plain URL with `text`) |
| `DELETE /files/uploads/{id}`             | —                                        | `200 { ok: true }`                        |
| `PATCH /files/{id}`                      | `{ ttl }` (e.g. `24h`, `7d`, `never`)    | `200 { file }`                            |
| `DELETE /files/{id}`                     | —                                        | `200 { ok: true }`                        |

## Public serving & health

- `GET /f/{id}/{filename}` — serves the file with HTTP `Range` support, `Cross-Origin-Resource-Policy: cross-origin`,
  `?download=1` attachment option, and same-origin `Content-Security-Policy: sandbox` on scriptable types
  (or `302` redirect to `FILES_DOMAIN` when configured).
- `GET /healthz` / `GET /_hoard/healthz` — SQLite ping health check (`200 { ok: true }`).
