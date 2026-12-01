---
name: access-handshake
description: Agent decision 2026-12-02 — the Access gateway as built: per-host handshake (state cookie, authorize on control host, 60s in-memory code bound to app+state, DB app session), cookie names by effective scheme, 401 for non-navigation, routing of /_hoard/access/*.
---

# Access handshake (as built)

**Status:** agent decision 2026-12-02, built and verified (`go test ./internal/access`, `scripts/e2e-access.sh`,
one agent-browser pass: app → console sign-in → back to the original path; deny → "sign in as someone else"
→ in). **Code:** `server/internal/access/{apphost,control,codes,cache}.go`. User-facing: `docs/access.md`.

- Follows `research-domains-access.md` (Pomerium-style) with these concrete choices:
  - **State cookie per flow:** `hoard_state_<first 12 chars of state>` = `state.exp.b64(return).HMAC(app id,…)`,
    10 min. Per-flow names so parallel tabs don't clobber each other. The return path lives only in the cookie
    (the authorize URL carries `host` and `state`, not `return`), so nothing in a URL can redirect elsewhere.
  - **Codes are in memory** (SHA-256 keyed map, 60 s, deleted on any redeem attempt, bound to app id + state
    hash). Minted and redeemed by the same process; a restart only fails in-flight redirects. Capped at 100k.
  - **App sessions are DB rows** (`app_sessions`, token SHA-256, public `aps_` id), 24 h fixed (`SessionTTL`).
    Re-running the handshake is an invisible bounce while the console session lives.
  - **Per-request check** re-evaluates the current policy against cached identity facts (user, banned,
    role in the app's org). The cache entry dies at 30 s or at the **next committed store write**
    (`store.Changed()` captured before the reads), so sign-out, bans, member removal and policy edits apply on
    the very next request without a pub/sub. Metering flushes every 5 s, so in practice entries live ≤ 5 s.
- **Cookie names by effective scheme:** `__Host-hoard_app` / `__Host-hoard_state_*` when https, bare names on
  http dev hosts. Effective scheme = `X-Forwarded-Proto` from a `TRUSTED_PROXIES` peer, else TLS, else
  `BASE_URL`. Never a `Domain` attribute.
- **Non-navigation requests** (`Sec-Fetch-Mode` present and not `navigate`, or any non-GET/HEAD) get
  `401 access_required` JSON instead of a redirect.
- **Unauthenticated authorize** redirects to the console's `/sign-in?redirect=<authorize URL>`; the console
  treats `/_hoard/*` return paths as full page loads (`apps/console/src/lib/navigation.ts`).
- **Routing:** `dataplane.Handler` puts `/_hoard/access/*` in front of the control mux (no `main.go` edit); the
  pages set their own CSP (`default-src 'none'`, inline styles only, no scripts) and `X-Frame-Options: DENY`.
  POST forms are guarded by `http.CrossOriginProtection`.
- **Gateway hygiene:** client `X-Hoard-*` and `Hoard-Access-*` headers are stripped before the check; hoard
  cookies after it (the check reads the app cookie). Function responses can't `Set-Cookie` hoard cookie names
  (`cookieGuard`). `/.hoard/*` on app hosts never reaches tenant code.
- **Revocation hooks:** `api.Server.OnRevokeUser` runs inside the sign-out and ban writes; access registers
  `DELETE FROM app_sessions WHERE user_id = ?`. Member removal needs no hook: the next check sees no role.
