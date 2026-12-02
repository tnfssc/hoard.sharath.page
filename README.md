# Hoard

A self-hostable little cloud, like a mini Cloudflare **Workers + Pages + Access**, shipped as **one binary**.

- **Apps:** a directory of static files plus JavaScript functions in `api/`, deployed with `hoard deploy`, served at
  `https://<app>.<your-apps-domain>/`. Every deploy is kept; rollback is instant.
- **Functions:** Workers-style `export default (req, env) => Response`, run in V8 isolates (Supabase edge-runtime,
  embedded) with a per-app key-value store (`env.KV`), per-org CPU and request quotas, and outbound `fetch` limited to
  the public internet.
- **Access:** per-app policies (public, org members, email allowlist); signed-in visitors' identity reaches your code
  as a signed header. See [docs/access.md](docs/access.md).
- **Connectors:** functions call third-party APIs through `env.CONNECTORS` with credentials hoard holds; the token
  never enters the isolate. See [docs/connectors.md](docs/connectors.md).
- **Orgs and quotas:** users belong to organizations; a console manages apps, members, invitations and API keys; an
  admin panel manages users, orgs and quotas.
- **Built for coding agents:** the [`hoard-app` skill](skills/hoard-app/SKILL.md) teaches an agent to write an app,
  validate it locally and deploy it in one shot.

> **Status:** core, apps, functions, KV, deployments, metering, Access, connectors (API keys and Composio), live sync
> for the panels and the CLI work. Custom domains and MCP connectors are next. The previous file host lives in
> [`legacy/go/`](legacy/go/).

## Quick start

### Binary

Release binaries (`hoard-linux-amd64`, `hoard-linux-arm64` with functions; `hoard-darwin-arm64` without) are on the
GitHub releases page. To build one with the function runtime embedded: `scripts/build-binary.sh [os/arch ...]`
(writes `dist/hoard-<os>-<arch>`). Running it as a service, backups, upgrades: [docs/deploy.md](docs/deploy.md).

```sh
mise install && pnpm install
scripts/fetch-edge-runtime.sh            # function runtime blob (needs docker + zstd); skip for static-only
pnpm build                               # panels -> embedded -> dist/hoard
(cd server && go build -tags edgeruntime -trimpath -ldflags "-s -w" -o ../dist/hoard ./cmd/hoard)
./dist/hoard                             # serves on :3000, data in ./data
```

Open http://localhost:3000 and create an account: **the first account becomes the platform admin.** Apps are served
at `http://<label>.<org>.hoard.localhost:3000/` (browsers and curl resolve `*.localhost` to your machine).

Without `-tags edgeruntime` the binary still serves the panels and static apps, but functions answer
`503 functions_unavailable` (or set `EDGE_RUNTIME_BIN` to an edge-runtime v1.80.0 binary). Functions need Linux
with glibc 2.34+; on macOS the binary runs everything else.

### Docker

```sh
cp .env.example .env        # optional: BASE_URL, APPS_DOMAIN, ADMIN_EMAILS, SIGNUP_MODE
docker compose up -d --build
```

Data lives in the `data` volume (`/data/hoard.db`, app files, runtime cache). The image embeds the function runtime.
`docker compose --profile tunnel up -d` also starts cloudflared. More in [docs/deploy.md](docs/deploy.md).

### Behind a Cloudflare Tunnel

Step by step (dashboard or config file, DNS, Access, limits): [docs/cloudflare-tunnel.md](docs/cloudflare-tunnel.md).

### Without Cloudflare

hoard can serve HTTPS itself (`TLS_MODE=acme`, certificates from Let's Encrypt): [docs/deploy.md](docs/deploy.md#direct-https-tls_modeacme).
A home machine without open ports can be reached through `hoard relay` on a cheap public VPS, which passes TLS
through without reading it: [docs/relay.md](docs/relay.md).

Hoard needs two kinds of hostnames: the control plane (console, admin, API) and a wildcard for apps.

```sh
BASE_URL=https://hoard.example.com      # control plane
APPS_DOMAIN=example-apps.com            # apps at https://<label>.<org>.example-apps.com/
HOSTNAME_SCHEME=flat                    # free plan: https://<label>--<org>.example-apps.com/
```

`~/.cloudflared/config.yml`:

```yaml
tunnel: <tunnel-id>
credentials-file: /home/you/.cloudflared/<tunnel-id>.json
ingress:
  - hostname: hoard.example.com
    service: http://localhost:3000
  - hostname: "*.example-apps.com"
    service: http://localhost:3000
  - service: http_status:404
```

DNS: proxied CNAMEs `hoard` and `*` pointing at `<tunnel-id>.cfargotunnel.com` (`cloudflared tunnel route dns
<tunnel> hoard.example.com`, and the wildcard in the dashboard). Things to know:

- **Free plan: set `HOSTNAME_SCHEME=flat`.** Apps then live one level below the zone (`todo--acme.example-apps.com`),
  which Cloudflare's free certificate covers; nothing to do per org.
- **Default nested hosts** (`todo.acme.example-apps.com`) are two levels deep: they need Advanced Certificate Manager
  ($10/month per zone) and one certificate order per org (`*.<org>.example-apps.com`). Steps:
  [docs/cloudflare-tunnel.md](docs/cloudflare-tunnel.md#3-certificates-for-org-hostnames).
- Without Cloudflare, put Caddy with on-demand TLS in front (either scheme, no per-org work):
  [docs/deploy.md](docs/deploy.md#tls).
- Console and apps may share a domain (`hoard.example.com` + `*.acme.example.com`); a separate apps domain keeps
  tenant apps from sharing a site with the console.
- Cloudflare limits request bodies to 100 MB on Free/Pro; hoard's upload limit matches.

## Deploy an app

```sh
printf '%s\n' "$KEY" | hoard login --url https://hoard.example.com   # API key from the console's API keys page
hoard deploy ./todo --app todo --create                              # validate, upload, activate; prints the URL
hoard put todo index.html ./todo/index.html                          # one-file hot update
hoard rollback todo                                                  # previous deployment
hoard help                                                           # everything else
```

The same binary is server and CLI. Release builds for Linux and macOS work as the CLI on any machine. The full
guide (layout, function contract, KV, limits, access, troubleshooting) is the
[`hoard-app` skill](skills/hoard-app/SKILL.md).

### Paste this into your coding agent

> Set up deploys to my hoard server at `https://hoard.example.com`.
>
> 1. Install the `hoard-app` skill: download
>    `https://raw.githubusercontent.com/tnfssc/hoard.sharath.page/develop/skills/hoard-app/SKILL.md` and `validate.mjs`
>    from the same folder into your skills directory (for Claude Code: `~/.claude/skills/hoard-app/`). If you can't
>    install skills, read SKILL.md now and follow it for the rest of this session.
> 2. Get the `hoard` CLI as the skill's Setup section says, and check `hoard version`.
> 3. Ask me for an API key (I create it in the console under **API keys**), then log in with
>    `printf '%s\n' "<key>" | hoard login --url https://hoard.example.com`. Never print the key again.
> 4. Confirm with `hoard whoami`, then tell me you're ready. From now on, when I ask for an app: write it as the skill
>    describes, run `hoard validate`, `hoard deploy`, check the live URL with curl, and give me the link.

## Configuration

Server settings are environment variables:

| Variable                            | Default                                      | Meaning                                                                    |
| ----------------------------------- | -------------------------------------------- | -------------------------------------------------------------------------- |
| `PORT` / `ADDR`                     | `3000` / `:$PORT`                            | Listen address                                                             |
| `BASE_URL`                          | `http://localhost:$PORT`                     | Public URL of the control plane: links, cookie security (https → Secure)   |
| `CONTROL_HOST`                      | `BASE_URL`'s host                            | Hostname that serves console, admin and API                                |
| `APPS_DOMAIN`                       | `hoard.localhost` for a localhost `BASE_URL` | Apps are served at `<label>.<org>.<APPS_DOMAIN>`; empty turns hosting off |
| `HOSTNAME_SCHEME` | `nested` | `nested` or `flat` (`<label>--<org>.<APPS_DOMAIN>`, one level: free Cloudflare certificate) |
| `DATA_DIR`                          | `./data` (`/data` in Docker)                 | Database, app files, runtime cache                                         |
| `DATABASE_URL`                      | `file:$DATA_DIR/hoard.db`                    | Local database file                                                        |
| `DB_DRIVER`                         | `sqlite`                                     | `sqlite` (modernc, pure Go) or `turso` (Turso engine); same file format    |
| `ADMIN_EMAILS`                      | —                                            | Comma-separated emails that are always platform admins                     |
| `SIGNUP_MODE`                       | `open`                                       | `open`, or `invite` (only with an invitation link; first account allowed)  |
| `SMTP_URL`                          | —                                            | Optional. `smtp://user:pass@host:587` or `smtps://…:465`; enables reset and invite email |
| `MAIL_FROM`                         | —                                            | Sender for `SMTP_URL`, e.g. `Hoard <no-reply@example.com>` (set both or neither)          |
| `SESSION_TTL`                       | `720h`                                       | Console session lifetime (sliding), at least `1h`                          |
| `HOARD_SECRET`                      | generated into `$DATA_DIR/hoard.secret`      | ≥ 32 chars; signs Access state cookies and identity JWTs                   |
| `TRUSTED_PROXIES`                   | —                                            | IPs/CIDRs whose `X-Forwarded-Proto` / client IP are trusted (tunnels)      |
| `CONNECTORS_ALLOW_PRIVATE`          | —                                            | `1` lets connectors reach private addresses; dev and tests only            |
| `COMPOSIO_BASE_URL`                 | `https://backend.composio.dev`               | Composio API origin for `composio` connections; tests and relays only      |
| `DEFAULT_QUOTA_STORAGE_BYTES`       | `1073741824`                                 | Per-org storage (active deployments + KV)                                  |
| `DEFAULT_QUOTA_MAX_APPS`            | `10`                                         | Per-org app count                                                          |
| `DEFAULT_QUOTA_FN_REQUESTS_PER_DAY` | `100000`                                     | Per-org function requests per UTC day                                      |
| `DEFAULT_QUOTA_CPU_MS_PER_REQUEST`  | `50`                                         | Per-request CPU limit for functions                                        |
| `FN_MEMORY_MB`                      | `128`                                        | Memory per function isolate (16–4096)                                      |
| `FN_WALL_TIMEOUT`                   | `30s`                                        | Wall-clock limit per function request (1s–15m)                             |
| `EDGE_RUNTIME_BIN`                  | embedded copy                                | Path to an edge-runtime binary to use instead                              |
| `FN_SANDBOX`                        | `required`                                   | `optional` runs functions without the Landlock sandbox (kernels < 6.7)     |

Full reference: [docs/deploy.md](docs/deploy.md#configuration). Admins can override any quota per organization in the admin panel. Access-related settings are in
[docs/access.md](docs/access.md).

The CLI reads `~/.config/hoard/config.json` (written by `hoard login`; `HOARD_CONFIG` moves it), and `HOARD_URL` /
`HOARD_TOKEN` override it.

## API

Everything the panels and the CLI do goes through the core API at `/_hoard/api/v1`, usable from scripts with an API
key:

```sh
curl -H "Authorization: Bearer hrd_…" https://hoard.example.com/_hoard/api/v1/apps
```

Reference: [docs/core-api.md](docs/core-api.md). Access: [docs/access.md](docs/access.md). TypeScript client:
[`packages/sdk`](packages/sdk).

## Develop

```sh
mise install && pnpm install
pnpm dev        # http://localhost:3000 — Go server proxying both Vite dev servers with HMR
pnpm typecheck && pnpm lint && pnpm test && pnpm build
scripts/e2e-dataplane.sh   # end-to-end: real binary, functions, KV, limits, SSRF, quotas
```

Layout, conventions and agent notes: [AGENTS.md](AGENTS.md).

## License

[MIT](LICENSE)
