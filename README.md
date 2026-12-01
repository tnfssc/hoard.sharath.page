# Hoard

A self-hostable little cloud — think a mini Cloudflare Workers + Pages + Access — shipped as **one binary**.
Users belong to organizations; a console lets members manage their org, members, invitations and API keys, and
an admin panel lets platform admins manage users, organizations and per-org quotas.

> **Status:** platform foundation. Accounts, orgs, invitations, API keys, quotas, the console and admin panel
> work. Deploying sites/apps, the functions runtime, custom domains, access policies and live sync are next.
> The previous file host lives in [`legacy/go/`](legacy/go/).

## Run it

### Docker

```sh
cp .env.example .env        # optional: BASE_URL, ADMIN_EMAILS, SIGNUP_MODE
docker compose up -d --build
```

Open http://localhost:3000 and create an account. **The first account becomes the platform admin.** Data lives in
the `data` volume (`/data/hoard.db`).

### Binary

```sh
pnpm install && pnpm build   # needs mise (or Go 1.27 + Node 24 + pnpm)
./dist/hoard                 # serves on :3000, data in ./data
```

The binary embeds both panels and applies database migrations on start. On Linux it needs glibc (the default
Turso engine is loaded at runtime); `DB_DRIVER=sqlite` uses a pure-Go SQLite instead.

Put a TLS proxy (Caddy, Traefik, cloudflared) in front for the internet and set `BASE_URL` to the public
`https://` URL; that turns on secure host-only cookies and HSTS.

## Configuration

| Variable                                     | Default                     | Meaning                                                     |
| -------------------------------------------- | --------------------------- | ----------------------------------------------------------- |
| `PORT` / `ADDR`                              | `3000` / `:$PORT`           | Listen address                                              |
| `BASE_URL`                                   | `http://localhost:$PORT`    | Public URL; invite links, cookie security                   |
| `DATA_DIR`                                   | `./data` (`/data` in Docker)| Database and runtime cache                                  |
| `DATABASE_URL`                               | `file:$DATA_DIR/hoard.db`   | Local database file                                         |
| `DB_DRIVER`                                  | `turso`                     | `turso` (Turso engine) or `sqlite` (modernc, pure Go)       |
| `ADMIN_EMAILS`                               | —                           | Comma-separated emails that are always platform admins      |
| `SIGNUP_MODE`                                | `open`                      | `open`, or `invite` (only with an invitation link)          |
| `SESSION_TTL`                                | `720h`                      | Session lifetime (sliding)                                  |
| `HOARD_SECRET`                               | `$DATA_DIR/hoard.secret`    | ≥32 chars; signs Access state cookies and identity JWTs     |
| `TRUSTED_PROXIES`                            | —                           | IPs/CIDRs whose `X-Forwarded-Proto` / client IP are trusted |
| `DEFAULT_QUOTA_STORAGE_BYTES`                | `1073741824`                | Per-org default storage                                     |
| `DEFAULT_QUOTA_MAX_APPS`                     | `10`                        | Per-org default app count                                   |
| `DEFAULT_QUOTA_FN_REQUESTS_PER_DAY`          | `100000`                    | Per-org default function requests per day                   |
| `DEFAULT_QUOTA_CPU_MS_PER_REQUEST`           | `10`                        | Per-request CPU limit                                       |

Admins can override any quota per organization in the admin panel.

## API

Everything the panels do goes through the core API at `/_hoard/api/v1`, usable from scripts with an API key:

```sh
curl -H "Authorization: Bearer hrd_…" https://hoard.example.com/_hoard/api/v1/org/usage
```

Reference: [docs/core-api.md](docs/core-api.md). TypeScript client: [`packages/sdk`](packages/sdk).

## Develop

```sh
mise install && pnpm install
pnpm dev        # http://localhost:3000 — Go server proxying both Vite dev servers with HMR
pnpm typecheck && pnpm lint && pnpm test && pnpm build
```

Layout, conventions and agent notes: [AGENTS.md](AGENTS.md).

## License

[MIT](LICENSE)
