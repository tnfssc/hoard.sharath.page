---
name: server-secret-and-proxies
description: Agent decision 2026-12-02 — HOARD_SECRET (else DATA_DIR/hoard.secret, 0600) for signed things, and TRUSTED_PROXIES gating X-Forwarded-Proto / CF-Connecting-IP (open-questions #17, #18).
---

# Server secret and trusted proxies

**Status:** agent decision 2026-12-02, following the defaults in open-questions #17/#18.
**Code:** `server/internal/access/secret.go`, `server/internal/config/dataplane.go` (`TrustedPeer`).

- **Secret:** `HOARD_SECRET` env (≥ 32 chars) else `DATA_DIR/hoard.secret`, created with `O_EXCL` and mode
  0600 on first start (hex of 32 random bytes). Used only through HKDF with a purpose string; sessions and API
  keys still need no secret (256-bit tokens, stored hashed). The egress signer keeps its per-boot random key.
- **Proxies:** `TRUSTED_PROXIES` = comma-separated IPs/CIDRs. Only when the TCP peer matches are
  `X-Forwarded-Proto` (first value) and `CF-Connecting-IP` / last `X-Forwarded-For` hop believed. Without it
  the effective scheme comes from TLS or `BASE_URL`. Used by Access for cookie names and session IPs.
  Not yet used by the sign-in rate limiter (still keys on the peer IP; see open-questions #18).
- Typical: cloudflared on the same host → `TRUSTED_PROXIES=127.0.0.1,::1`; in Docker → the compose network CIDR.
