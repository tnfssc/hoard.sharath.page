# Hoard

A self-hostable file and media host in **one static binary**. Drop, paste, or upload videos, images, and artifacts from the web UI or CLI, and get instant unguessable share links with configurable expiry (including optional never-expire).

- **Low-maintenance stack:** one flat Go 1.27 package with pure-Go SQLite (`modernc.org/sqlite`, 1 direct Go dep) + a strict-TypeScript React 19 + Tailwind v4 SPA (`react`, `react-dom`, `lucide-react`, `sonner` — 4 runtime deps, no router/query/Radix bloat).
- **Obsidian-black web UI:** drag-and-drop, file picker, clipboard paste (`Cmd/Ctrl+V`), media gallery, shared-element Cinema Preview Stage (`←`/`→`/`Esc`), one-click Copy Link, inline expiry updates, and native View Transitions.
- **Large video support:** files >50 MiB automatically stream in resumable chunks so multi-gigabyte videos upload cleanly behind Cloudflare Tunnel's 100 MB request cap.
- **Safe public serving (`/f/{id}/{filename}`):** full HTTP `Range` seeking for video/audio, `Cross-Origin-Resource-Policy: cross-origin`, same-origin CSP sandboxing for HTML/SVG (or serve on a dedicated `FILES_DOMAIN`).
- **Built-in CLI:** `hrd_…` API keys and `hoard login`, `hoard upload`, `hoard files` in the same static binary.

## Quick start

### Binary

```sh
mise install && pnpm install
pnpm build           # Vite -> server/dist -> dist/hoard
./dist/hoard         # serves on :3000, data in ./data
```

Open http://localhost:3000 and create your account (first account bootstraps; `SIGNUP_MODE=closed` by default so strangers cannot register).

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

| Variable                   | Default                   | Meaning                                                             |
| -------------------------- | ------------------------- | ------------------------------------------------------------------- |
| `PORT` / `ADDR`            | `3000` / `:$PORT`         | Listen address                                                      |
| `BASE_URL`                 | `http://localhost:$PORT`  | Public URL: links, cookie security (`https` → `Secure` + `__Host-`) |
| `DATA_DIR`                 | `./data` (`/data` Docker) | SQLite database and uploaded blobs                                  |
| `DATABASE_URL`             | `file:$DATA_DIR/hoard.db` | Local SQLite database file                                          |
| `FILES_DEFAULT_TTL`        | `3d`                      | Default file lifetime (`24h`, `3d`, `7d`, `30d`, `never`)           |
| `FILES_MAX_TTL`            | —                         | Optional cap on file lifetime                                       |
| `FILES_ALLOW_NEVER_EXPIRE` | `true`                    | Allow uploads with no expiry                                        |
| `FILES_MAX_UPLOAD_BYTES`   | `5368709120` (5 GiB)      | Maximum size per file                                               |
| `FILES_DOMAIN`             | —                         | Optional separate hostname for `/f/...` public file links           |
| `MAX_STORAGE_BYTES`        | `0` (unlimited)           | Optional per-user storage cap in bytes                              |
| `SIGNUP_MODE`              | `closed`                  | `closed` (bootstrap first account only) or `open`                   |
| `GOOGLE_CLIENT_ID`         | —                         | Optional Google OAuth 2.0 client ID (enables "Continue with Google")|
| `GOOGLE_CLIENT_SECRET`     | —                         | Optional Google OAuth 2.0 client secret                             |
| `ALLOWED_EMAILS`           | —                         | Optional comma-separated emails allowed for Google sign-in          |
| `TRUSTED_PROXIES`          | —                         | IPs/CIDRs whose `X-Forwarded-Proto` / client IP are trusted         |
| `SESSION_TTL`              | `720h`                    | Sliding browser session lifetime (minimum `1h`)                     |

## Develop

```sh
mise install && pnpm install
pnpm dev       # http://localhost:3000 — Go server proxying Vite HMR
pnpm run ci    # format:check, typecheck, lint, test (Vitest + Go -race), build
```

Layout and conventions: [AGENTS.md](AGENTS.md). Core API: [docs/core-api.md](docs/core-api.md).

## License

[MIT](LICENSE)
