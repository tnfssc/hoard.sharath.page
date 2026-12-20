# Hoard

A self-hostable file and media host in **one binary**. Drop, paste, or upload videos, images, and artifacts from the web console or CLI, and get instant unguessable share links with configurable expiry (including optional never-expire).

- **Web console:** drag-and-drop, file picker, and clipboard paste (`Cmd/Ctrl+V`), live-synced media gallery, in-app video/image/audio preview, one-click Copy Link, inline expiry updates, and per-org storage quotas.
- **Large video support:** files >50 MiB automatically stream in resumable chunks so multi-gigabyte videos upload cleanly behind Cloudflare Tunnel's 100 MB request cap.
- **Safe public serving (`/f/{id}/{filename}`):** full HTTP `Range` seeking for video/audio, `Cross-Origin-Resource-Policy: cross-origin`, same-origin CSP sandboxing for HTML/SVG (or serve on a dedicated `FILES_DOMAIN`).
- **Orgs, API keys, and CLI:** multi-org accounts, invitations, scoped `hrd_…` API keys, platform admin panel at `/admin`, and the same binary doubles as the CLI (`hoard upload`, `hoard files`).

## Quick start

### Binary

```sh
mise install && pnpm install
pnpm build           # panels -> embedded -> dist/hoard
./dist/hoard         # serves on :3000, data in ./data
```

Open http://localhost:3000 and create an account: **the first account becomes the platform admin.**

### Docker

```sh
cp .env.example .env
docker compose up -d --build
```

Use `docker compose --profile tunnel up -d` to run alongside `cloudflared`.

## CLI

```sh
printf '%s\n' "$KEY" | hoard login --url https://hoard.example.com
hoard upload ./demo.mp4 --ttl 7d
hoard upload ./release.zip --ttl never
hoard files
```

The CLI reads `~/.config/hoard/config.json` (`HOARD_CONFIG` moves it), or `HOARD_URL` / `HOARD_TOKEN` from the environment. See [`skills/hoard-upload/SKILL.md`](skills/hoard-upload/SKILL.md) for agent integration.

## Configuration

| Variable                      | Default                   | Meaning                                                             |
| ----------------------------- | ------------------------- | ------------------------------------------------------------------- |
| `PORT` / `ADDR`               | `3000` / `:$PORT`         | Listen address                                                      |
| `BASE_URL`                    | `http://localhost:$PORT`  | Public URL: links, cookie security (`https` → `Secure` + `__Host-`) |
| `DATA_DIR`                    | `./data` (`/data` Docker) | Database and uploaded blobs                                         |
| `DATABASE_URL`                | `file:$DATA_DIR/hoard.db` | Local SQLite database file                                          |
| `DB_DRIVER`                   | `sqlite`                  | `sqlite` (pure-Go modernc) or `turso` (tursogo); same file format   |
| `FILES_DEFAULT_TTL`           | `3d`                      | Default file lifetime (`24h`, `3d`, `7d`, `30d`, `never`)           |
| `FILES_MAX_TTL`               | —                         | Optional cap on file lifetime                                       |
| `FILES_ALLOW_NEVER_EXPIRE`    | `true`                    | Allow uploads with no expiry                                        |
| `FILES_MAX_UPLOAD_BYTES`      | `5368709120` (5 GiB)      | Maximum size per file                                               |
| `FILES_DOMAIN`                | —                         | Optional separate hostname for `/f/...` public file links           |
| `DEFAULT_QUOTA_STORAGE_BYTES` | `1073741824` (1 GiB)      | Default per-org storage quota (overridable in `/admin`)             |
| `ADMIN_EMAILS`                | —                         | Comma-separated emails that are always platform admins              |
| `SIGNUP_MODE`                 | `open`                    | `open` or `invite` (first account is always allowed)                |
| `TRUSTED_PROXIES`             | —                         | IPs/CIDRs whose `X-Forwarded-Proto` / client IP are trusted         |
| `SMTP_URL` / `MAIL_FROM`      | —                         | Optional SMTP for password resets and invites                       |
| `SESSION_TTL`                 | `720h`                    | Sliding browser session lifetime (minimum `1h`)                     |

## Develop

```sh
mise install && pnpm install
pnpm dev       # http://localhost:3000 — Go server proxying both Vite dev servers (HMR)
pnpm run ci    # format:check, typecheck, lint, test (Go sqlite+turso + Vitest), build
```

Layout and conventions: [AGENTS.md](AGENTS.md). Core API: [docs/core-api.md](docs/core-api.md).

## License

[MIT](LICENSE)
