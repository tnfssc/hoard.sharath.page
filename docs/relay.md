# Relay: reach a home hoard without Cloudflare

hoard can serve HTTPS itself (`TLS_MODE=acme`, see [deploy.md](deploy.md#direct-https-tls_modeacme)). A home
machine behind NAT can still be reached through a cheap public server running the same binary as `hoard relay`.
The relay forwards TLS without ever terminating it: it reads the server name (SNI) from the first packet, picks the
home hoard that owns that name, and copies bytes both ways. Certificates are issued and kept at home.

```
browser ──TLS──▶ relay :443 (reads SNI, copies bytes) ──stream──▶ hoard at home (terminates TLS, serves)
                       ▲
home hoard ──TLS──▶ relay :7443 (control link, token-authenticated, multiplexed streams)
```

## What the relay sees

- Everything the public internet sends it in the clear: the client IP, the server name (SNI), timing and volume.
- It never sees request or response bodies, cookies or certificates' private keys. Only the first TLS record
  (the ClientHello) is parsed.
- Home hoard sees the real client IP (from a PROXY protocol v2 header the relay writes). That header is trusted
  only on relay streams.

## VPS setup

Any Linux box with a public IPv4 address works. Oracle Cloud Always Free (an Ampere A1 or AMD micro instance) is a
free option that stays free as long as you keep to its limits.

1. **Firewall / security list:** open TCP **80** (redirect and HTTP-01 for the relay's own certificate), **443**
   (public traffic) and **7443** (home agents). Nothing else is needed. Keep SSH to your own IP if you can.
   Oracle: add ingress rules in the VCN security list _and_ disable or open the instance's `iptables` rules
   (Oracle's Ubuntu images ship with restrictive ones).
2. **DNS** (at your registrar or DNS host):

   | Name                | Type | Value           | Why                                         |
   | ------------------- | ---- | --------------- | ------------------------------------------- |
   | `relay.example.com` | A    | VPS public IPv4 | control link and the relay's own cert       |
   | `hoard.example.com` | A    | VPS public IPv4 | the console (points at the relay, not home) |
   | `*.example.com`     | A    | VPS public IPv4 | flat app hosts (`<app>--<org>.example.com`) |

   For nested app hosts (`<app>.<org>.<domain>`, the default) you need a record per org level, e.g.
   `*.acme.example.com`, or a multi-level wildcard if your DNS provider has one. One `*.example.com` record does not
   cover two labels. This is untested here; check it with `dig` before relying on it.
   Use DNS-only records. A proxied (orange-cloud) record would put Cloudflare back in front. Any name the relay
   should accept must match a token suffix (below).

3. **Install the binary** the same way as on any host ([deploy.md](deploy.md#binary-on-a-vm-systemd)); the relay
   needs no data directory beyond the certificate cache.

### Relay configuration

`/etc/hoard/relay.env` (mode 0600):

```ini
RELAY_HOSTNAME=relay.example.com
RELAY_TOKENS=<token>=hoard.example.com,example.com
ACME_EMAIL=you@example.com
DATA_DIR=/var/lib/hoard-relay
```

| Variable                            | Default      | Meaning                                                                             |
| ----------------------------------- | ------------ | ----------------------------------------------------------------------------------- |
| `RELAY_HOSTNAME`                    | –            | Name of the control certificate (required unless `RELAY_TLS_CERT` is set)           |
| `RELAY_TOKENS`                      | –            | `token=suffix1,suffix2` entries, separated by `;` or newlines. `#` starts a comment |
| `RELAY_TOKENS_FILE`                 | –            | Same syntax, one entry per line, read at start (keep tokens out of the environment) |
| `RELAY_LISTEN`                      | `:443`       | Public TLS                                                                          |
| `RELAY_CONTROL_LISTEN`              | `:7443`      | Home agents dial this (TLS)                                                         |
| `RELAY_HTTP_LISTEN`                 | `:80`        | Redirect to https, and the control cert's HTTP-01 challenge. `off` disables         |
| `RELAY_TLS_CERT` / `RELAY_TLS_KEY`  | –            | Static control certificate instead of ACME (tests, private CAs)                     |
| `RELAY_MAX_STREAMS`                 | `256`        | Concurrent proxied connections per home agent                                       |
| `RELAY_IDLE_TIMEOUT`                | `5m`         | Close a proxied connection after this long without bytes                            |
| `RELAY_HELLO_TIMEOUT`               | `5s`         | Time allowed to send the TLS ClientHello                                            |
| `RELAY_HELLO_MAX`                   | `65536`      | Byte cap while looking for SNI                                                      |
| `ACME_EMAIL`, `ACME_CA`, `DATA_DIR` | as deploy.md | Certificate cache is `DATA_DIR/certs`                                               |

Run it with systemd (same shape as the hoard unit in [deploy.md](deploy.md#binary-on-a-vm-systemd)), with
`ExecStart=/usr/local/bin/hoard relay`, `EnvironmentFile=/etc/hoard/relay.env`, and `AmbientCapabilities=CAP_NET_BIND_SERVICE`
if the relay runs as a non-root user.

### Tokens

A token is a shared secret between one relay grant and one home hoard. Generate one per home hoard:

```bash
openssl rand -hex 16    # 32 characters, the minimum length
```

The suffixes say which names that home hoard may receive. A home hoard with `hoard.example.com` only gets
connections whose SNI ends in `.hoard.example.com` or is exactly that name. A name no connected agent claims is
closed without a reply. Only the hash of each token is kept in memory.

**One token, one agent.** If a second hoard connects with the same token, it replaces the first. Two live hoards
with one token will keep displacing each other, so give each hoard its own token.

## Home hoard configuration

Add to `/etc/hoard/hoard.env`:

```ini
BASE_URL=https://hoard.example.com
TLS_MODE=acme
ACME_EMAIL=you@example.com
HTTPS_ADDR=off                      # nothing listens on :443 at home; only the relay reaches it
HTTP_ADDR=127.0.0.1:8080            # loopback only: health checks, never public
RELAY_URL=relay.example.com:7443
RELAY_TOKEN=<the same token as this hoard's entry in RELAY_TOKENS>
```

Keep `DATA_DIR` on disk at home: it holds the issued certificates and the ACME account key.

`RELAY_URL` must be host:port of the relay's control listener; its host name must match the relay's certificate.
`RELAY_CA_FILE` (a PEM bundle) is only needed for a private CA or the tests. Home only dials out, so nothing at
home needs to accept inbound connections.

## How certificates work

- Each hostname gets its own certificate, issued on first use by the ACME CA (default Let's Encrypt production;
  `ACME_CA=staging` for testing, or a directory URL).
- The validation runs TLS-ALPN-01 on the public port 443. The CA connects, the relay passes the handshake to home
  unchanged, and home answers the challenge with its own certificate. The relay never holds a key for a name it
  routes.
- Hoard only issues for names it serves: the control host and existing apps. Anything else is refused before the
  CA is contacted, so random SNI values cannot use up rate limits.
- The relay's own control certificate (`RELAY_HOSTNAME`) is issued on port 80 (HTTP-01), because TLS-ALPN-01 runs on
  port 443, which carries other names.
- Let's Encrypt limits apply: 50 new certificates per registered domain per week. Renewals are not counted. See
  open question 80 in [open-questions](../.agents/notes/platform/open-questions.md).

## Checking it

```bash
curl -I https://hoard.example.com/healthz     # through the relay, from anywhere
systemctl status hoard-relay hoard            # both running
journalctl -u hoard | grep 'connected to relay'
```

Relay logs show `agent connected` and `agent disconnected` per token id. A home hoard that loses the link retries
with jittered exponential backoff (1 s up to 1 min).

## Limits and what isn't built

- The relay is a single process; it does not share state between instances.
- No HTTP-01 forwarding for app names. TLS-ALPN-01 covers them, and it is the default.
- Per-organization wildcard certificates (DNS-01) are not built. Each name gets its own certificate.
- A VPS in a region with poor connectivity to the home network adds latency to every request; the relay adds one
  hop and no buffering.
- Real Let's Encrypt and a real VPS are not exercised by the test suite. `scripts/e2e-relay.sh` uses Pebble, the
  Let's Encrypt test CA, locally.
