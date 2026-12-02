---
name: direct-tls
description: How hoard terminates TLS itself (TLS_MODE=acme): autocert with a served-host HostPolicy, the port-80 handler, and the gotchas found building and testing it with Pebble.
---

# Direct TLS (TLS_MODE=acme)

**Code:** `server/internal/tlsserve` (autocert manager), `server/cmd/hoard/listen.go` (listeners),
`server/internal/gateway` (`ServesHost`, `TLSAsk`), `server/internal/config/tls.go`.

- Certificates come from `golang.org/x/crypto/acme/autocert`, one per name, issued on the first handshake.
  Cache: `DATA_DIR/certs`. Account key lives there too.
- **HostPolicy is `gateway.ServesHost`**, the same check behind `GET /_hoard/tls/ask`. Only the control host and
  existing apps get certificates. Anything else fails the handshake before the CA is contacted.
- **Port 80** (`HTTP_ADDR`): answers ACME HTTP-01 and `/healthz`, redirects the rest to https. It is the only
  place HTTP-01 is served.
- **Port 443** (`HTTPS_ADDR`) serves TLS-ALPN-01 through the autocert `TLSConfig`, so challenges need no HTTP.
- `ADDR` is not bound in this mode. `hoard healthcheck` probes `HTTP_ADDR` instead.
- `BASE_URL` must be https in this mode (cookies, HSTS and invite links follow it).
- The ACME terms of service are accepted automatically (`autocert.AcceptTOS`); the operator runs the box.

## Gotchas

- **autocert keeps challenge state across retries.** If the first TLS-ALPN-01 attempt fails, the next attempt for
  the same name skips straight to HTTP-01 and then reports `no viable challenge type found`. The cause is the
  first failure, so read the first error.
- **HTTP-01 is only tried when the HTTP handler is mounted**, which `plainHandler` does. Pebble and Let's Encrypt
  pick whichever type they accept first; TLS-ALPN-01 is preferred by autocert.
- **Pebble tests**: `pebble-challtestsrv` answers AAAA with `::1` by default. Pebble prefers IPv6 and dials
  `[::1]:<tlsPort>`, which hoard does not listen on, so validation fails instantly. Start challtestsrv with
  `-defaultIPv6 ""`. The e2e script does this.
- **Relay control cert cannot use TLS-ALPN-01**: its challenge would have to reach port 443, which carries the
  public names. The relay's control cert is therefore validated over HTTP-01 on port 80 (see `docs/relay.md`).
  Autocert still tries TLS-ALPN-01 first, so the first order fails and retries. Known wart, see open question 83.

## Verified

- `scripts/e2e-relay.sh`: Pebble (real ACME protocol, test CA) issues `hoard.test` and `todo.acme.hoard.test`
  through the relay; `curl --cacert <pebble root>` verifies them.
- Not verified: Let's Encrypt itself, port 80 reachable from the internet, rate-limit behaviour.
