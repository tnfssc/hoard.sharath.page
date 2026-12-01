---
name: access-identity-jwt
description: Agent decision 2026-12-02 — how functions learn who is visiting: Hoard-Access-* headers plus a per-request Ed25519 JWT (claims, JWKS locations, key derivation from the server secret).
---

# Identity for functions

**Status:** agent decision 2026-12-02. **Code:** `server/internal/access/jwt.go`, `apphost.go` (`attach`).
User-facing: `docs/access.md` (written so the skill can copy it).

- Protected apps only (public apps never sign anyone in): `Hoard-Access-Authenticated-User-Email`,
  `Hoard-Access-Authenticated-User-Id`, `Hoard-Access-Jwt-Assertion`. Client-sent `Hoard-Access-*` are stripped
  first, so functions may trust the headers directly; the JWT is for forwarding to third parties.
- **EdDSA/Ed25519** rather than HS256: verifiers need only the public key. JWKS at
  `/_hoard/access/certs` (control host) and `/.hoard/certs` (every app host), `kid` = first 8 bytes of
  SHA-256(pubkey).
- Claims: `iss` BASE_URL, `aud` = `app` = app id, `sub`, `email`, `org` (app's org), `role` (omitted for
  non-members), `host`, `iat`, `exp` (+5 min). Minted per request (~50 µs).
- Key = Ed25519 seed from HKDF-SHA256(server secret, "hoard access jwt ed25519 v1"); the state-cookie HMAC key
  uses a separate HKDF info. Rotating `HOARD_SECRET` rotates both (in-flight sign-ins fail once; app
  sessions are DB rows and survive).
- No `env`-level helper: header-based only, matching Cloudflare Access.
