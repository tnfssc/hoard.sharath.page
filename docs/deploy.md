# Deploying hoard

hoard is one binary. It serves the console, the admin panel, the core API, tenant apps and their functions, and it
keeps everything in one data directory. The Docker image only wraps that binary. hoard speaks plain HTTP, so put
something that terminates TLS in front of it. The recommended setup is a Cloudflare Tunnel
([cloudflare-tunnel.md](cloudflare-tunnel.md)); Caddy or another reverse proxy also works.

## What you need

| Host                              | Binary                                                                                                    | Docker image                        |
| --------------------------------- | --------------------------------------------------------------------------------------------------------- | ----------------------------------- |
| Linux x86_64 / arm64, glibc 2.34+ | `hoard-linux-amd64` / `hoard-linux-arm64` (functions included)                                            | `linux/amd64`, `linux/arm64`        |
| macOS arm64                       | `hoard-darwin-arm64`: panels and static apps only, functions answer 503 (no edge-runtime build for macOS) | Docker Desktop runs the Linux image |
| musl (Alpine)                     | not supported                                                                                             | use the image                       |

glibc 2.34+ means Debian 12, Ubuntu 22.04, RHEL 9 or newer.

**Functions need Landlock network rules: Linux 6.7 or newer** with Landlock enabled (the default on current
Debian, Ubuntu, Fedora and Arch kernels). hoard runs the function runtime so that it can only connect to hoard's
own egress proxy, which blocks private and metadata addresses. If the kernel can't do that, hoard refuses to run
functions and answers `503 functions_unavailable`, with the reason in the log. Debian 12 (6.1) and Ubuntu 22.04
(5.15) stock kernels are too old: use a backports/HWE kernel, or set `FN_SANDBOX=optional` to run functions
without the sandbox (fine for a single trusted user, not for strangers' code). Docker's default seccomp profile
allows Landlock (checked on Docker 29), and Docker uses the host kernel, so the same rule applies inside the
container.

## Binary on a VM (systemd)

Download the binary for your platform from the GitHub release and check it against `SHA256SUMS`:

```bash
curl -LO https://github.com/tnfssc/hoard.sharath.page/releases/latest/download/hoard-linux-amd64
curl -LO https://github.com/tnfssc/hoard.sharath.page/releases/latest/download/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
sudo install -m 0755 hoard-linux-amd64 /usr/local/bin/hoard
hoard version
```

Or build it yourself (needs Go, Node, pnpm from `mise.toml`, plus Docker and zstd to pull the function runtime):

```bash
scripts/build-binary.sh                                   # this machine's os/arch
scripts/build-binary.sh linux/amd64 linux/arm64 darwin/arm64
```

Configuration lives in an environment file, `/etc/hoard/hoard.env` (mode 0600, it may hold `HOARD_SECRET`):

```ini
BASE_URL=https://hoard.example.com
APPS_DOMAIN=example-apps.com
ADDR=127.0.0.1:3000
TRUSTED_PROXIES=127.0.0.1,::1
SIGNUP_MODE=invite
ADMIN_EMAILS=you@example.com
```

`/etc/systemd/system/hoard.service`:

```ini
[Unit]
Description=hoard
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/hoard serve
EnvironmentFile=/etc/hoard/hoard.env
Environment=DATA_DIR=/var/lib/hoard
# Creates /var/lib/hoard owned by a throwaway system user.
DynamicUser=yes
StateDirectory=hoard
StateDirectoryMode=0700
Restart=on-failure
# hoard drains requests and stops the function runtime on SIGTERM.
TimeoutStopSec=30
# Hardening. Don't add MemoryDenyWriteExecute: V8 (functions) needs JIT pages.
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
RestrictNamespaces=yes
LockPersonality=yes

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now hoard
journalctl -u hoard -f
```

Then open `BASE_URL` and sign up: **the first account becomes platform admin.** With `SIGNUP_MODE=open` anyone who
reaches the URL first gets that, so sign up before you publish the hostname, or use `SIGNUP_MODE=invite` (the first
account is still allowed) together with `ADMIN_EMAILS`.

The data directory must allow executing files: hoard unpacks the function runtime into `DATA_DIR/runtime/` on the
first function call. Don't put it on a `noexec` mount.

## Docker

```bash
docker run -d --name hoard --restart unless-stopped \
  -p 127.0.0.1:3000:3000 -v hoard-data:/data \
  -e BASE_URL=https://hoard.example.com -e APPS_DOMAIN=example-apps.com \
  ghcr.io/tnfssc/hoard.sharath.page:latest
```

Or with compose, from a checkout (`.env.example` lists the knobs; copy it to `.env`):

```bash
cp .env.example .env              # edit BASE_URL, APPS_DOMAIN, ...
docker compose up -d              # pulls the published image; `--build` builds from source
docker compose --profile tunnel up -d   # also runs cloudflared, see cloudflare-tunnel.md
```

- The image is `gcr.io/distroless/cc-debian13`, runs as uid 65532 (`nonroot`), and has `/data` as its volume.
  Multi-arch: `linux/amd64` and `linux/arm64`.
- The compose file publishes on `127.0.0.1` only. Set `HOARD_BIND=0.0.0.0` if clients connect to the port
  directly, but hoard has no TLS of its own.
- `docker build .` builds everything from source, including the panels and the function runtime (pulled from
  `ghcr.io/supabase/edge-runtime`). `docker buildx build --platform linux/amd64,linux/arm64 .` cross-compiles and
  needs no QEMU.
- Health: `hoard healthcheck` (the image's `HEALTHCHECK`) or `GET /healthz`.
- A bind-mounted data dir must be writable by uid 65532 (`chown -R 65532:65532 ./data`), or run with
  `--user` set to the directory's owner.

## Data directory and backups

Everything lives in `DATA_DIR` (`/data` in the image):

| Path                       | What                                                                                                                                              | Back up |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- | ------- |
| `hoard.db`, `-wal`, `-shm` | Users, orgs, apps, deployments metadata, KV, usage, sessions                                                                                      | yes     |
| `hoard.secret`             | Server secret (unless `HOARD_SECRET` is set). Seals connector credentials and signs Access tokens. Losing it breaks every stored connector secret | yes     |
| `apps/`                    | Deployed files of every app                                                                                                                       | yes     |
| `runtime/`                 | Unpacked function runtime (~130 MB) and its scratch files; recreated on demand                                                                    | no      |
| `.cache/`                  | Unpacked Turso engine library (`DB_DRIVER=turso` only); recreated on start                                                                        | no      |

The simplest consistent backup is to stop hoard, copy the directory, and start it again (a few seconds of
downtime):

```bash
sudo systemctl stop hoard
sudo tar -C /var/lib/private -czf hoard-$(date +%F).tar.gz --exclude=hoard/runtime --exclude=hoard/.cache hoard
sudo systemctl start hoard
```

(With `DynamicUser=yes` the state is under `/var/lib/private/hoard`; `/var/lib/hoard` is a symlink to it.) For
Docker, stop the container and archive the volume the same way, e.g.
`docker run --rm -v hoard-data:/data -v "$PWD":/out debian tar -C / -czf /out/hoard.tgz data`.

A filesystem snapshot (ZFS, btrfs, LVM) of the whole directory taken while hoard runs is also consistent: SQLite's
WAL replays on start. Don't copy `hoard.db` alone while hoard is running.

To restore, put the directory back (owned by the service user) and start hoard.

## Upgrading

hoard applies database migrations on start, in order, one transaction each. There is no downgrade path, so back up
first.

- **Binary:** replace `/usr/local/bin/hoard`, then `sudo systemctl restart hoard`.
- **Docker:** `docker compose pull && docker compose up -d` (or pull and recreate the container).

A new release may embed a newer function runtime; the old one under `DATA_DIR/runtime/` is removed after the new one
is unpacked. Release notes call out configuration changes.

## Configuration

Every setting is an environment variable, read once at start; invalid values stop hoard with a message naming the
variable. Source of truth: `server/internal/config/` plus the few read in `cmd/hoard/main.go`.

### Core

| Variable              | Default                     | Meaning                                                                                                     |
| --------------------- | --------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `BASE_URL`            | `http://localhost:$PORT`    | Public URL of the control plane. `https` turns on Secure / `__Host-` cookies and HSTS; invite links use it  |
| `PORT`                | `3000`                      | Listen port                                                                                                 |
| `ADDR`                | `:$PORT`                    | Listen address; `127.0.0.1:3000` keeps it off the network                                                   |
| `DATA_DIR`            | `./data` (`/data` in image) | Data directory, see above                                                                                   |
| `DATABASE_URL`        | `file:$DATA_DIR/hoard.db`   | Only local `file:` URLs work                                                                                |
| `DATABASE_AUTH_TOKEN` | –                           | Reserved for remote Turso; unused                                                                           |
| `DB_DRIVER`           | `sqlite`                    | `sqlite` (pure-Go modernc) or `turso` (tursogo). Same file format                                           |
| `HOARD_SECRET`        | generated `hoard.secret`    | Server secret, at least 32 characters (`openssl rand -hex 32`). Changing it breaks sealed connector secrets |
| `ADMIN_EMAILS`        | –                           | Comma-separated emails that are always platform admins                                                      |
| `SIGNUP_MODE`         | `open`                      | `open` or `invite`. The first account is always allowed and becomes admin                                   |
| `SESSION_TTL`         | `720h`                      | Console session lifetime (Go duration, at least `1h`)                                                       |
| `TRUSTED_PROXIES`     | –                           | IPs/CIDRs whose `X-Forwarded-Proto` and `CF-Connecting-IP` / `X-Forwarded-For` are believed                 |

### Apps and functions

| Variable                   | Default                                                | Meaning                                                                                                        |
| -------------------------- | ------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------- |
| `APPS_DOMAIN`              | `hoard.localhost` for a localhost `BASE_URL`, else off | Apps are served at `<label>.<APPS_DOMAIN>`. Empty turns app hosting off                                        |
| `CONTROL_HOST`             | `BASE_URL`'s hostname                                  | Hostname of the console and API. Other hosts that aren't apps get 404 (bare IPs reach the console)             |
| `FN_SANDBOX`               | `required`                                             | `required`: no functions without the Landlock network sandbox. `optional`: run them without it, with a warning |
| `FN_MEMORY_MB`             | `128`                                                  | Heap cap per function isolate (16–4096)                                                                        |
| `FN_WALL_TIMEOUT`          | `30s`                                                  | Wall-clock limit per invocation (1s–15m)                                                                       |
| `EDGE_RUNTIME_BIN`         | embedded                                               | Path to an edge-runtime v1.80 binary, for builds without one embedded                                          |
| `CONNECTORS_ALLOW_PRIVATE` | –                                                      | `1` lets connectors reach private addresses and plain http. Dev and tests only                                 |

### Email (optional)

Set both or neither; both are checked at startup. See [Email](#email).

| Variable    | Default | Meaning                                                                                                                |
| ----------- | ------- | ---------------------------------------------------------------------------------------------------------------------- |
| `SMTP_URL`  | –       | `smtp://user:pass@host:587` (STARTTLS, required for non-loopback hosts) or `smtps://user:pass@host:465` (implicit TLS) |
| `MAIL_FROM` | –       | Sender address, `addr@example.com` or `Name <addr@example.com>`                                                        |

### Default org quotas

New orgs get these; admins change them per org in the admin panel.

| Variable                            | Default              |
| ----------------------------------- | -------------------- |
| `DEFAULT_QUOTA_STORAGE_BYTES`       | `1073741824` (1 GiB) |
| `DEFAULT_QUOTA_MAX_APPS`            | `10`                 |
| `DEFAULT_QUOTA_FN_REQUESTS_PER_DAY` | `100000`             |
| `DEFAULT_QUOTA_CPU_MS_PER_REQUEST`  | `50`                 |

### Development only

`HOARD_DEV_CONSOLE_URL` and `HOARD_DEV_ADMIN_URL` proxy the panels to Vite dev servers (`pnpm dev` sets them).
`TURSO_GO_CACHE_DIR` moves the unpacked Turso library (default `DATA_DIR/.cache/turso`, `DB_DRIVER=turso` only).

## Email

Email is optional. Without `SMTP_URL` hoard works as before: invite links are shown to the admin to share, and
there is no "Forgot password" link. Admins can still create a password reset link for any user in the admin
panel's Users list and hand it over.

With `SMTP_URL` and `MAIL_FROM` set, hoard also:

- emails password reset links (sign-in → Forgot password). They expire in 30 minutes and work once. Resetting a
  password signs the user out everywhere.
- emails org invites when they are created. The link still appears in the console.
- offers "Email reset link" in the admin panel.

Any SMTP server works (a hosted relay, Postfix, or Mailpit on the same host). Hoard sends plain text only. Example for a
relay that takes STARTTLS on 587:

```ini
SMTP_URL=smtp://hoard:app-password@smtp.example.com:587
MAIL_FROM=Hoard <no-reply@example.com>
```

Check the sender's SPF and DKIM for your domain, or reset mail may land in spam. Hoard logs send failures without
the message body or the link.

## Limits worth knowing

- Bundle uploads are capped at 100 MiB per request (256 MiB unpacked). Behind Cloudflare the plan's body limit
  applies too (100 MB on Free and Pro).
- Live updates in the panels use one long-lived SSE stream per tab with a heartbeat every 15 s. Proxies must not
  buffer `text/event-stream` responses.
