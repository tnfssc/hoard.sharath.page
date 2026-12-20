---
name: dataplane-egress
description: Verified 2026-12-02 — egress proxy design: HTTP_PROXY for all function fetches, per-app HMAC projectRef in the User-Agent for attribution, Go-side DNS + private-range refusal, internal host for KV/events, and the bypasses that had to be closed.
---

# Egress proxy and SSRF

**Status:** built and verified 2026-12-02 (`server/internal/egress`, e2e SSRF probes).

- edge-runtime's fetch honours process-wide `HTTP_PROXY`/`HTTPS_PROXY`: absolute-form for `http://`, CONNECT for
  `https://` (tested with a logging proxy). The proxy listens on `127.0.0.1:<random>`.
- **Attribution:**
  - `context.projectRef` is stamped into the User-Agent as `(variant; SupabaseEdgeRuntime/1.80.0; ref=<ref>)`.
    It comes *after* any user-set User-Agent and is also sent on CONNECT.
  - hoard's ref is `<appId>-<24 hex HMAC>`. The proxy trusts the last `ref=` only if the HMAC verifies, and
    refuses requests without one (403).
  - The runtime silently drops refs over 64 chars or with characters outside `[A-Za-z0-9_-]`. A `.` separator
    broke attribution at first.
- **SSRF:** the proxy resolves names itself and refuses if *any* resolved address is in a blocked range, then
  dials the checked IP. Blocked:
  - loopback and private ranges
  - link-local, incl. 169.254.169.254
  - CGNAT
  - ULA, incl. fd00:ec2::254
  - multicast, reserved, documentation and benchmark ranges
  - IPv6 forms that embed IPv4: mapped, NAT64, 6to4, Teredo

  Literal loopback and metadata names are also in the worker's `deny_net`.
- **Bypasses found by experiment and closed:**
  - `Deno.createHttpClient({proxy:{url}})` lets code pick its own proxy; a name resolving to 127.0.0.1 reached
    local services.
  - `Deno.connect` to a name resolving to loopback passes `deny_net`.

  The prelude removes both. Landlock limits the whole runtime process to connecting to the proxy port, which
  also covers `node:net` and anything the prelude misses.
- **Internal host:** plain-http requests for `hoard.internal` are handled in-process instead of dialed, so the
  runtime never needs any destination but the proxy.
  - `/kv/{app}/{op}`: per-app HMAC token (legacy pattern)
  - `POST /events`: per-process secret
  - `/connectors/{binding}`: per-deployment HMAC token, served by `internal/connectors` (`connectors-runtime-proxy.md`)
- **Counting:** one subrequest per HTTP request or per CONNECT tunnel, so a kept-alive HTTPS tunnel carrying
  several requests counts once. Bytes are counted in both directions. Blocked attempts count as subrequests
  with 0 bytes.
- **Not done:**
  - per-invocation subrequest cap (Cloudflare free: 50)
  - UDP: Landlock UDP rules need a newer ABI; the prelude removes `Deno.listenDatagram`
