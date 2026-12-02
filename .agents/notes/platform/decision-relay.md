---
name: decision-relay
description: Decision for `hoard relay` — a public VPS passes TLS through (SNI routing, no termination) to a hoard behind NAT over one token-authenticated yamux control link. Why passthrough, the wire format, limits and the token model.
---

# Relay: TLS passthrough over a yamux control link

**Code:** `server/internal/relay` (`clienthello.go`, `proxyproto.go`, `registry.go`, `server.go`, `agent.go`,
`splice.go`, `run.go`), `server/internal/config/relay.go`, `cmd/hoard/main.go` (`relay` command),
`cmd/hoard/listen.go` (home side). Docs: `docs/relay.md`.

## Decisions

- **Passthrough, not termination.** The relay reads only the ClientHello, takes the SNI, and copies bytes. Home
  terminates TLS, so certificates and plaintext stay at home, and the relay holds no keys for routed names.
  Cost: the relay sees the SNI, client IP and traffic volume.
- **One binary.** `hoard relay` shares the code. It needs no DB, only config and a cert cache in `DATA_DIR/certs`.
- **Control link: one TLS connection per home hoard, streams multiplexed with yamux.** Home dials out, so home
  needs no open ports. The handshake is one line, `hoard-relay/1 <token>`, answered `ok` or `err <reason>`; yamux
  starts only after `ok`.
- **yamux is a new dependency:** `github.com/hashicorp/yamux` v0.1.2 (MPL-2.0). Chosen over a hand-rolled mux
  because it has keepalive, flow control and stream limits. MPL-2.0 is file-level copyleft: our code stays MIT,
  and only yamux's own files carry MPL.
- **PROXY protocol v2 on each stream** (hand-written, ~100 lines, no dependency) carries the client's address.
  Home trusts it only on relay streams; direct connections never parse it.
- **Tokens:** `RELAY_TOKENS` maps each token to hostname suffixes. Only SHA-256 hashes are kept; lookups compare
  every entry in constant time. A name routes to the connected agent with the longest matching suffix. A name no
  agent claims is closed without a reply.
- **One token, one agent.** A newer connection with the same token replaces the older one. Two live hoards with one
  token flap each other (open question 85).
- **Limits:** per-agent cap on proxied connections (`RELAY_MAX_STREAMS`, 256), idle timeout per direction
  (5 min), ClientHello deadline (5 s) and size cap (64 KiB). Agents may not open streams toward the relay; any
  that try are closed.
- **Reconnect:** jittered exponential backoff from 1 s to 1 min, reset after a successful handshake. Liveness is
  yamux keepalive (15 s); a dead link is dropped by the relay on missed pings.
- **Relay control cert:** autocert for `RELAY_HOSTNAME`, or a static cert (`RELAY_TLS_CERT`/`KEY`) for tests.

## Not built

- HTTP-01 forwarding to home (TLS-ALPN-01 covers apps; see `direct-tls.md`).
- Multiple relays, failover, or a relay per region.
- Paid relay on hosted hoard (question 82).
