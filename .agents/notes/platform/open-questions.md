---
name: platform-open-questions
description: Questions for the user collected while building the platform prototype overnight (2026-12-01/02); answer when back.
---

# Open questions for the user

Each has the default the agent went with, so work could continue.

1. **Product name / repo.** Still "hoard", in this repo? Default: same repo, new branch, monorepo replaces Go code.
2. **Connector identity in v1.** Claude Artifacts default to the *viewer's* connectors; internal-tool builders
   default to *owner/org* credentials. Default taken: v1 ships `org` + `owner` connectors only (API keys,
   generic OAuth2, remote MCP) through a token-hiding proxy (`env.CONNECTORS`); `viewer` connectors come after
   per-app hostnames + Access identity exist. Deploying a public app that uses connectors needs an explicit
   acknowledgement. See `research-connectors.md`.
3. **Hosted for others?** Nango self-host (ELv2) is fine for running it yourself, grey if hoard becomes a hosted
   service. Default: don't depend on Nango; build a small OAuth2 broker in Go.
   **Resolved 2026-12-02:** both: paid hosted SaaS run by the user AND self-hostable. Avoid FSL/ELv2 deps in the core. Connectors move to Composio (hosted dep accepted; `decision-composio-connectors.md`).
4. **Hostname scheme (contradicts the brief).** You asked for a wildcard per org (`todo.acme.base`). Behind a
   Cloudflare Tunnel on the free plan, Universal SSL covers only one level, Total TLS doesn't apply to tunnel
   hostnames, so nested names need Advanced Certificate Manager ($10/mo) + a cert ordered per org. Default
   taken: **flat** `<app>-<org>.<apps-domain>` (one wildcard `*.apps-domain`), org parsed from the label.
   Nested stays possible later as a config option for self-hosters with DNS-01. Confirm?
   **Resolved 2026-12-02:** flat rejected. Nested per-org `<app>.<org>.<apps-domain>` (`decision-nested-org-hostnames.md`).
5. **Separate apps domain.** Tenant apps on a different registrable domain than the control plane (e.g.
   `hoardapps.dev` vs `hoard.example.com`) is much safer (separate site for cookies/CSRF). Default: support
   both; recommend a separate domain in docs; same-domain fallback `*.example.com` + `hoard.example.com`.
   **Resolved 2026-12-02:** same domain is fine; separate stays supported, not required.
6. **Direct TLS.** Research suggested Caddy on-demand TLS in the image; for a single binary the default taken is
   in-process **certmagic** on-demand TLS with an `ask` check (same behaviour, no Caddy). Off when behind a
   tunnel.
   **Resolved 2026-12-02:** support both paths: Cloudflare Tunnel (+ Advanced Certificate Manager for nested names) and direct TLS.
7. **Upload size behind the tunnel.** Cloudflare caps request bodies at 100 MB (Free/Pro). Default: bundle
   uploads ≤ 100 MB per request; chunked upload later if needed.
8. **Turso driver.** `tursogo` (Turso engine, pre-1.0, dynamically linked, unpacks a native lib) vs
   `modernc.org/sqlite` (pure Go, fully static, mature). Same file format. Default: tursogo, per your ask,
   behind `db.Open` with modernc selectable; Turso's own sync isn't usable for multi-tenant browsers anyway
   (no row filtering), so the main Turso-specific win is future features. Switch default to modernc?
9. **macOS.** edge-runtime has no macOS binary since v1.74.3. Default: functions are linux-only; the binary
   still runs on macOS for static sites + panels, functions return 503 unless `EDGE_RUNTIME_BIN` is set.
10. **Base image / host OS.** Embedded edge-runtime needs glibc ≥ 2.34 (Debian 12+, Ubuntu 22.04+, RHEL 9+).
    Docker wrapper uses `distroless/cc-debian13`.
11. **Foreign keys.** Turso's FK enforcement wasn't verified, so the schema has none and cascades live in Go
    (ban → sessions deleted, member removal → active org cleared). Default: no FKs until confirmed on both
    drivers. See `db-drivers.md`.
12. **Remote Turso.** Only local `file:` databases work; `libsql://` would need tursogo's sync/embedded-replica
    mode or another driver. Default: local file on the volume. Needed?
13. **API key powers.** Keys are org-bound and act with the creator's current role, but can't create keys or
    orgs, switch org, accept invites or use `/admin`. Default as described (`csrf-and-api-keys.md`). Want
    scoped keys (read-only, deploy-only) later?
14. **Open sign-up by default.** `SIGNUP_MODE=open`, first account becomes platform admin. A self-hoster who
    exposes the URL before signing up loses that race to anyone. Default: open; switch the default to `invite`?
    **Resolved 2026-12-02:** keep `open` default; `SIGNUP_MODE=invite` (already built) is the single-tenant path.
15. **No email.** Invites are links shown in the console; no verification or password-reset emails. Default:
    no mail. Add optional SMTP (password reset is what users will miss first)?
   **Resolved 2026-12-02:** optional SMTP (`SMTP_URL`): password reset, invite emails; admin reset links without mail.
16. **Panels on their own hostnames.** Panels call `/_hoard/api/v1` same-origin. On separate hostnames they'd
    need CORS plus a cross-origin auth handoff (the cookie is host-only on purpose). Default: panels stay on the
    control-plane host until host routing exists; `VITE_HOARD_API_URL` is the seam.
17. **Server secret.** None needed yet (tokens are 256-bit random, stored hashed). Access JWTs and signed URLs
    will need one. Default when that lands: `HOARD_SECRET` env, else auto-generated into `DATA_DIR` (0600).
    **Built 2026-12-02** with Access (`server-secret-and-proxies.md`).
18. **Rate limiting behind a proxy.** Limits key on the TCP peer IP; behind a tunnel all clients share it
    (sign-in is limited per IP+email, so no global lockout, but weaker). Default: no `X-Forwarded-For` trust
    until a `TRUSTED_PROXIES` setting exists. `TRUSTED_PROXIES` now exists (Access uses it); the limiter
    doesn't yet.
19. **Landing copy** mentions per-org subdomains and access allowlists, which aren't built yet. Default: keep it
    as product direction. Tone it down until shipped?
20. **App labels are global, no org suffix.** Any free label or a random one, unique per instance. Enforce
    `-<org-slug>` to stop orgs squatting names? Default: no suffix.
21. **Per-org memory and wall limits.** Only CPU ms is per org; memory (128 MB) and wall time (30 s) are
    platform-wide env. Add quota columns + admin UI? Default: platform-wide.
22. **Storage quota counts active deployment + KV**, not the 10 kept rollback deployments. Default as built.
23. **Bare IP hosts reach the control plane; unknown hostnames 404.** Make IP access opt-in? Default as built.
24. **No `node:*` / npm imports in functions** (runtime tries to fetch types through the blocked egress).
    Default: standalone modules, matching the skill. Vetted npm path later?
25. **Per-invocation subrequest cap** (CF free: 50) not enforced, only counted daily. Add a cap? Default: count.
26. **Roles.** Members create/deploy/edit/rollback; admins delete apps and set access policies. Restrict
    deploys to admins? Default as built.
27. **Plain `go build` has no runtime** (static sites only, functions 503). Docker and linux release binaries
    (`scripts/build-binary.sh`) embed it since 2026-12-02; `pnpm build` doesn't (#53,
    `finding-runtime-missing-from-builds.md`).
28. **Sync: rows re-read, not shipped from triggers.** The feed treats `changes` as row pointers and re-reads
    each row with the shape's scoped query (`decision-sync-row-pointers.md`). Default: as built. Costs one keyed
    query per batch per stream; fine for the control plane.
29. **Sync: one stream per tab.** A stream per collection stalled requests on HTTP/1.1 (6 connections per host);
    now one multiplexed stream per tab (`decision-sync-one-stream.md`). Many tabs on a plain-HTTP host can
    still starve. Default: accept; a SharedWorker hub is the fix if it bites. Worth it?
30. **Sync retention.** 7 days or 100k changes, then `must-refetch` (`decision-sync-retention.md`). Default:
    fixed constants. Want env knobs?
31. **Live usage counters.** `fn_requests_today` and API keys' `last_used_at` aren't logged (they change per
    request and would wake every stream). Default: they refresh only with another change or a reload. Want a
    throttled live counter (e.g. log at most once a minute per org)?
32. **Admin user list now live.** Added triggers on `users` (platform-scoped, `org_id = ''`, no secrets) so
    `admin_users` is live; `sync-seams` previously said users stay off the log by design. Default: logged.
33. **Access discloses identity to app owners without a consent screen.** Any signed-in hoard user who opens
    an app whose allowlist matches them (an org can list `@gmail.com`) is signed in silently, and the app's
    functions learn their email. Cloudflare Access behaves the same. Default: no consent screen. Add one for
    non-members (remembered per app)?
34. **Signing out of hoard ends the user's app sessions on every device**, not just this browser's. Other
    devices that still hold a console session re-enter apps with an invisible redirect, so the cost is a bounce.
    Default as built (matches "logout revokes every app"). Scope it to the signing-out session instead?
35. **App logout (`/.hoard/logout`) ends only that app's session**, then shows a page with a "Sign out of
    hoard" button (POST, CSRF-guarded). Cloudflare's app logout signs out of everything via GET. Default:
    two steps, so a sibling app can't force a full sign-out with an `<img>`. Make app logout global?
36. **App session lifetime is fixed at 24 h** (`access.SessionTTL`), not per policy. Default as built; add a
    per-policy `sessionHours` if needed.
37. **Access UI and SDK types aren't built** (another agent owns the panels and `packages/sdk`): no console
    screens for policies or "my app sessions" yet; the API is in `docs/core-api.md`. Update 2026-12-02: the
    per-app policy editor is built (`apps-console.md`); org default policy and "my app sessions" are not.
38. **Owner connections follow each deployment's deployer.** If member Y edits one file in X's app, the new
    deployment uses Y's `owner:*` connections (or fails to deploy when Y has none). Alternative: pin the owner
    at first deploy and let only that member redeploy. Default: deployer per deployment
    (`connectors-ownership.md`).
39. **Org connections are usable by every org app that declares them**, so any member who can deploy can read
    what `org:linear-main` can. Add a per-connection app allowlist, or require an admin to approve new
    bindings? Default: no restriction.
40. **Public apps with connectors only need `"publicData": true`.** Research suggested forcing them read-only
    too. Default: the acknowledgement only.
41. **`readOnly` is method + path only.** `"POST /graphql"` with `readOnly` still allows GraphQL mutations.
    Parse GraphQL operation types for Linear/GitHub? Default: no.
42. **Admins see members' owner-connection metadata** (name, base URL, status, never secrets) and can delete
    them. Default as built.
43. **Connector metering** reuses `usage_daily.subrequests`/`egress_bytes`. There is no dedicated counter,
    per-invocation call cap or per-connection rate limit. Default as built.
44. **OAuth callbacks require the same signed-in user who started the flow**, so a CLI-started flow must be
    finished in a browser signed in as that user. Default as built.
45. **Live usage is throttled to once a minute per app/day** (`decision-live-usage-throttle.md`): the first
    change shows within ~5 s, then at most one log row per app per minute (≤ 1440/app/day). Default: 60 s. Faster
    (more log rows, earlier retention refetches) or an env knob?
46. **Apps empty state links the agent skill on GitHub** (`SKILL_URL` in `apps/console/src/lib/apps.ts`,
    `develop` branch) and shows `hoard deploy ./my-app --app my-app --create`. A self-hosted instance may not want
    to point at GitHub. Default: GitHub link. Serve the skill from the binary instead?
47. **Usage chart "Requests" = function + static requests**; the quota meter counts function requests only.
    Default as built (the tooltip and table split them). Chart function requests only?
48. **Deployments shape hides pruned deployments** (they have no files and can't be activated), so the UI shows
    at most the active one plus 10 kept. Default as built. Want a full history view (REST)?
49. **Default DB driver.** The "turso segfault on shutdown" was purego < v0.11 under tursogo. It is fixed by
    pinning purego v0.11.3 (`db-shutdown-crash.md`). It still shows turso's risk as a default: a native `.so`
    extracted at runtime, an old purego, and a pre-1.0 driver. Recommendation: default `DB_DRIVER=sqlite`
    (modernc) and keep `turso` opt-in until tursogo 1.0. Default as built: still `turso` (not switched).
    **Resolved 2026-12-02:** default is now `sqlite` (modernc); `DB_DRIVER=turso` stays opt-in and in the
    test matrix (`decision-sqlite-default.md`).
50. **Relative imports escape the app** (security): a function can import another app's modules and any readable
    `.json` on the host via `../` paths, and boot errors leak host paths. The CLI/validator refuse escaping imports,
    but the server doesn't. **Fixed 2026-12-02**: per-entry import map plus a deploy-time check, and errors
    are scrubbed (`fix-function-import-sandbox.md`).
51. **Functions may import relative files** (the brief said "no imports"). The runtime loads them, so the skill
    and validators allow in-app relative imports (helpers in `api/_lib/`) and reject packages. Default: allow.
    `finding-function-imports.md`.
52. **An app that is only `api/` gets its functions stripped** by the server's top-dir rule. **Fixed
    2026-12-02**: `api` is never stripped; the server and both validators agree (`fix-function-import-sandbox.md`).
53. **Release binaries and `pnpm build` lack the function runtime.** **Resolved 2026-12-02:** linux release
    binaries embed it via `scripts/build-binary.sh` (e2e-tested on amd64 in release.yml); `pnpm build` stays
    runtime-free (dev build, no Docker needed). arm64 is built, never run.
54. **Where agents get the skill.** README's paste-in prompt downloads `SKILL.md` + `validate.mjs` from
    raw.githubusercontent.com (needs the repo public). Default: that. Alternative: the server serves a
    version-matched copy (e.g. `/_hoard/skill/`) and `hoard skill install` writes it locally.
55. **CLI env names collide with the old file host** (`HOARD_URL`/`HOARD_TOKEN`, still exported in your shell with
    a JWT). Default: keep the names, detect non-`hrd_` tokens and explain (`gotcha-legacy-hoard-env.md`).
    Rename (e.g. `HOARD_API_KEY`)?
56. **`hoard deploy` writes `<dir>/.hoard.json`** (`{"app","url"}`, never deployed) so redeploys need no flags.
    Default: yes. Fine to write into the user's app directory?
57. **Connector tables now feed the change log** (pointers, owner id only, never secrets), reversing the earlier
    "keep them off the org-wide log" call (`decision-connectors-live-shapes.md`). Members' streams skip other
    members' owner connections. Default as built.
58. **Signed-in apps is a plain REST query**, not a sync shape (`access-console.md`): no write marks expiry and
    sign-ins happen on app hosts; it refetches on focus. Add a `my_app_sessions` shape (trigger on
    `app_sessions`, one log row per app sign-in)? Default: REST.
59. **Console IA** (`decision-console-ia.md`): Account lives in the user menu, Usage stays on Overview (no
    page of its own), breadcrumbs start at the org name. Default as built. Want Account in the sidebar or a
    Usage page?
60. **Docs links point at GitHub `develop`** (`docs/access.md`, `docs/connectors.md`), like the skill link
    (46). Default: GitHub. Serve docs from the binary?
61. **App binding status for non-admins** can lag for owner connections of another deployer (not visible to
    them, so not on their feed); it refreshes on focus. Default as built.
62. **Functions fail closed without Landlock.** Default: `FN_SANDBOX=required`; on kernels < 6.7 (Debian 12,
    Ubuntu 22.04 stock) functions answer 503 until the operator sets `FN_SANDBOX=optional`
    (`decision-fn-sandbox-fail-closed.md`). Keep fail-closed, or default to optional for single-user installs?
    **Resolved 2026-12-02:** keep fail-closed; kernel requirement is fine.
63. **Compose publishes hoard on 127.0.0.1 only** (`HOARD_BIND`), and the tunnel profile runs cloudflared in hoard's
    network namespace so `TRUSTED_PROXIES=127.0.0.1,::1` is exact. Default as built. Want 0.0.0.0 for LAN trials?
64. **Compose `image:` is `ghcr.io/tnfssc/hoard.sharath.page`**, so `docker compose up` pulls the release image
    (needs a public package or `docker login`) and `--build` builds from source. Default as built. Rename the
    image (e.g. `ghcr.io/tnfssc/hoard`) before the first release?
65. **Cloudflare setup unverified.** The tunnel guide (`docs/cloudflare-tunnel.md`) is from Cloudflare docs and
    a local simulation; no real account was used. Wildcard published-application routes in the dashboard are
    reported to work by third parties, not by Cloudflare docs. Default: document both dashboard and config-file
    paths; verify on your account.
66. **Function logs are opt-in per app, all-or-nothing** (`decision-function-logs-opt-in.md`): off by default,
    one toggle for console lines and request records. Default: as built. Want failed-request records always on
    (useful for boot errors, but stores visitor paths without anyone opting in)?
67. **Log retention: newest 10k entries and 3 days per app, not charged to storage.** Worst case ~40 MB per app
    (4 KB lines). Default: fixed constants. Env knobs, or count against the org's storage quota?
68. **Query strings are dropped from request records** (tokens live there). Default: drop. Keep them, or keep
    them with known-secret parameters redacted?
69. **Any org member can turn logs on, read and delete them** (same as deploy). Default: members. Restrict
    toggling or deleting to admins?
70. **Visitors get a `Hoard-Request-Id` response header** on function responses while logs are on (to look a
    failing request up). Default: yes. Fine to expose, or keep it function-side only?
71. **Default CPU per request is 10 ms, and worker startup (8–12 ms CPU) shares that budget.** edge-runtime has
    no separate startup limit; a warm-up request now absorbs it (`fix-cold-start-cpu.md`), but a slow or busy
    host (CI, arm64) can still kill the warm-up. Options: raise the default `cpuMsPerRequest` (e.g. 50 ms), or
    patch edge-runtime's per-request strategy and ship our own build. Default as built: 10 ms + warm-up.
    **Resolved 2026-12-02:** default raised to 50 ms; 10 ms stays a per-org override (`decision-cpu-50ms.md`).
72. **No email verification.** Sign-up and invites don't confirm the mailbox; a reset link is the only mail-based
    proof of control. Default: none (`email-smtp.md`). Require verification before sign-in or before accepting an
    invite?
73. **Password reset signs the user out everywhere, including app sessions,** and does not sign the browser in.
    Default as built. Keep the browser that completed the reset signed in instead?
74. **Reset rate limits are in memory per instance** (5 per email per hour, 10 per IP per minute, silent 200 when
    hit). They reset on restart and aren't shared if hoard ever runs more than one instance. Default: as built.
75. **Plain `smtp://` is allowed only to loopback relays.** Any other host must offer STARTTLS, or sends fail. A LAN
    relay without TLS is refused. Default: refuse. Add an explicit opt-in (e.g. `SMTP_TLS=none`)?
76. **Invite mail is sent inside the request and reports `emailed`; reset mail is sent in the background and never
    reports failure to the requester** (so the response can't reveal the account). Default as built. Show failed
    reset sends to admins somewhere?
77. **Flat hostnames use `<app>--<org>`, not `<app>-<org>`.** App labels and org slugs may contain single hyphens,
    so `todo-acme-labs` is ambiguous; slugs never contain `--`. Default as built (`HOSTNAME_SCHEME=flat`). OK?
78. **Per-org certificate ordering on Cloudflare (nested + tunnel) is manual.** The operator orders
    `*.<org>.<APPS_DOMAIN>` via dashboard or API when an org is created. Default: manual, documented. Automate via
    the Cloudflare API with a "certificate pending" state in the console?
79. **Org slugs vs existing names in a shared zone** (`www`, `mail`, … beyond the reserved list) when apps share
    the panel's domain. Default: documented only. Let operators extend the reserved list?
80. **Composio identities are per app, not per org.** `user_id` is `hoard:app:<appId>` (or `…:user:<userId>` for viewers), so a visitor reconnects their accounts for each app. Default as built (`decision-composio-connectors.md`). Share one identity across an org's apps?
81. **No hoard consent page before Composio connect links.** Composio's own connect page is the consent. Default as built.
82. **Functions can't pick `connected_account_id`.** Someone with two accounts on one service can't choose between them. Default: refused (stops a function acting on another user's account). Allow it with an ownership check?
83. **No per-app cap on Composio calls.** Composio rate-limits per org key; hoard only counts calls. Default: count only. Add a per-app quota?
84. **Let's Encrypt rate limits per name.** Research (`research-domains-access.md`) gives 50 new certificates per registered domain per 7 days, shared with every hoard on that domain, so about 7 new app hosts a day in steady state. Default: issue on first use, only for served names (`direct-tls.md`), no pre-warming. Want a paid or staging-first mode, or the domain added to the Public Suffix List (research says it is not a default)?
85. **Per-organization wildcard certificates (DNS-01) are out of scope.** Nested app hosts get one certificate each, which is fine at small scale. Default: TLS-ALPN-01 per name, no DNS API token. When should DNS-01 come, and which DNS providers first?
86. **Relay as a paid service on hosted hoard.** Idea: the hosted product runs relays for self-hosters who have no public IP, sold as a plan. Default: not built; the relay stays a self-host binary. Worth scoping as a product?
87. **The relay's own control cert tries TLS-ALPN-01 before HTTP-01.** Its challenge can't reach port 443 (public names live there), so the first order fails and the retry goes to HTTP-01 on port 80. Default: as built, one wasted attempt per issuance. Skip TLS-ALPN for that cert, even though it costs a second code path in autocert?
88. **The relay sees metadata.** It reads the SNI, client IP and traffic volume, though not plaintext. Default: documented in `docs/relay.md`. Is that acceptable for a hosted relay, or should it be an explicit warning in the console?
89. **Two home hoards with one relay token flap.** The newer connection replaces the older, the displaced one reconnects and replaces it back (backoff 1 s to 1 min). Default: as built, logged. Reject the second connection instead?
