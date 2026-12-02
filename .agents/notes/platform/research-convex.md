---
name: research-convex
description: Research 2026-12-02 — are we rebuilding Convex? What self-hosted Convex is (one Rust process per deployment, FSL license), function limits across platforms, how hoard should relate to Convex (BYO first), permissive realtime alternatives, and what it means for the 10 ms CPU default and the DB driver default.
---

# Convex vs hoard: research

Checked 2026-12-02. **R** = read in the linked primary source (repo file, LICENSE, vendor docs).
**T** = tested here. **I** = inferred or secondary. Proposals are marked as such.
Probe: `.tmp/research-convex/` (`fns/*`, `main/`, `events/`: boot CPU of bundles in edge-runtime).

## Verdict

Hoard is not rebuilding Convex. It overlaps with Convex only in two places: functions run in V8, and the panels
use a live-sync feed. Convex is a **per-app reactive document database** with transactional TS functions and
automatic query subscriptions. Hoard is a **multi-tenant host**: orgs, quotas, metering, domains/TLS, static
sites, Access-style auth, connectors and logs. Convex has none of those for its tenants. Self-hosted Convex is one
deployment per process with no orgs, and the FSL bars selling it as a hosted service.

The overlap only turns into "rebuilding Convex" if hoard gives **tenant apps** a reactive database with
subscriptions (option c below). Today tenants get a flat per-app KV, and live sync is internal to the panels.
Keep it that way unless the user decides otherwise.

Recommendation (proposal): **BYO Convex (option a) as the supported path, and nothing Convex-specific in the
core.** Hoard will be a paid SaaS as well as self-hosted (user, 2026-12-02), so the FSL forbids running Convex
for tenants (section 2). BYO is the only Convex relationship open to it.
Revisit (c) only as "PocketBase-style collections + SSE over the existing `changes` log". Never build
Convex-style reactive transactional functions.

## 1. What convex-backend is (R unless marked)

Repo [get-convex/convex-backend](https://github.com/get-convex/convex-backend): 12.8k stars, pushed 2026-12-02.
Releases are `precompiled-YYYY-MM-DD-<sha>` (several a week, no semver). The repo was created 2024-03-08.

- **Process model:** one Rust binary, `convex-local-backend` (`crates/local_backend`). Linux zips are about 60 MB.
  It embeds V8 isolates for queries, mutations and V8 actions. `"use node"` actions spawn a separate
  `node local.cjs` child (`crates/node_executor/src/local.rs`), so Node must be installed
  ([#563](https://github.com/get-convex/convex-backend/issues/563)).
- **One deployment per process.** `LocalConfig` takes a single `--instance-name`/`--instance-secret`, one
  `--port` (API + WebSocket sync, 3210) and one `--site-proxy-port` (HTTP actions, 3211)
  ([config.rs](https://github.com/get-convex/convex-backend/blob/main/crates/local_backend/src/config.rs)). It has
  no multi-project mode. On Postgres/MySQL, the database name equals the instance name, so several backends can
  share one server ([postgres_or_mysql.md](https://github.com/get-convex/convex-backend/blob/main/self-hosted/advanced/postgres_or_mysql.md)).
  How Convex Cloud packs deployments isn't public (the `big_brain_*` crates are client stubs only). I
- **Storage:** SQLite by default (a file in the working dir or volume). Postgres v17 and MySQL v8 are tested.
  Files, modules, exports and search indexes live on the local fs or S3
  ([self-hosted README](https://github.com/get-convex/convex-backend/blob/main/self-hosted/README.md)).
- **Footprint:**
  - Idle and fresh: about 225 MiB backend plus 53 MiB dashboard (`docker stats`, community,
    [#225](https://github.com/get-convex/convex-backend/issues/225)). Convex publishes no minimum.
  - Under load it grows and doesn't shrink. #563 measured 78 MiB at start, 738 MiB after 42 concurrent queries,
    and 882 MiB plus 376 MiB for the node executor after a push. Both stayed flat through 23 h idle.
  - Cause: glibc malloc arenas (no jemalloc in `local_backend`). `MALLOC_ARENA_MAX=2` claws most of it back (#563
    comments, 2026-10). Users have reported 10 GB idle (#225).
  - Plan on 0.3–1 GB per deployment. I
- **Concurrency knobs:** `APPLICATION_MAX_CONCURRENT_{QUERIES,MUTATIONS,V8_ACTIONS,NODE_ACTIONS}` default to 16
  ([docker-compose.yml](https://github.com/get-convex/convex-backend/blob/main/self-hosted/docker/docker-compose.yml)).
- **Auth:**
  - Convex validates OIDC or custom JWTs configured in `auth.config.ts`. It has no user store.
  - customJwt accepts **RS256 and ES256 only**, needs a `kid` header, matches `iss`/`aud` exactly, and takes a
    JWKS URL or `data:` URI ([custom-jwt](https://docs.convex.dev/auth/advanced/custom-jwt)).
  - Convex Auth works self-hosted, but only through manual setup: "The CLI does not support self-hosted
    deployments yet" (self-hosted README).
- **Scheduling, crons, file storage and HTTP actions** are built into the backend. They need no extra services.
  HTTP actions are served on the site port (3211) or under `/http`.
- **Dashboard and CLI:** the dashboard is a separate Next.js container (6791) that logs in with an admin key from
  `generate_admin_key.sh`. `npx convex dev/deploy` works with `CONVEX_SELF_HOSTED_URL` and
  `CONVEX_SELF_HOSTED_ADMIN_KEY`.
  - "Self-hosted Convex supports all the free-tier features of the cloud-hosted product."
  - Convex says self-hosting is not "an acceptable escape hatch for any major product gaps"
    ([news, 2025-02-13](https://news.convex.dev/self-hosting/)).
- **Beacon:** self-hosted builds phone home (random id, migration version, git rev, uptime) unless
  `--disable-beacon` is set.
- **Client** npm `convex` 1.51.0 is **Apache-2.0**. Only the backend is FSL.
- **Convex Cloud Platform APIs** (beta): a Management API to create projects and deployments, deploy keys and
  custom domains, and to `transfer` deployments. It acts on your own team or on users' teams via OAuth apps.
  Convex says AI app builders mostly use it ([platform-apis](https://docs.convex.dev/platform-apis),
  [openapi.json](https://api.convex.dev/v1/openapi.json)).

## 2. License: FSL-1.1-Apache-2.0 (R: [LICENSE.md](https://github.com/get-convex/convex-backend/blob/main/LICENSE.md))

- Any use is permitted except a **Competing Use**: "making the Software available to others in a commercial
  product or service that (1) substitutes for the Software; (2) substitutes for any other product or service we
  offer using the Software…; or (3) offers the same or substantially similar functionality as the Software."
- Permitted uses explicitly include "your internal use and access", non-commercial education and research, and
  professional services to a licensee.
- **Paid hosting product** (orgs, plans, metered functions) that runs Convex backends for tenants: this is
  Competing Use. It makes the Software available to others commercially and substitutes for Convex Cloud.
  Convex's own summary is "relatively unrestricted use… apart from reselling Convex to compete directly with the
  company". Not legal advice, but there is no plausible reading that allows it. I
- **Personal or self-hosted install** where the operator runs hoard and Convex for their own apps and team:
  internal use, fine.
  - A **free, open-source hoard that bundles Convex** is a grey zone. Redistribution is allowed, but every
    operator who then sells hosting is in Competing Use.
  - If hoard spawned Convex, the license would follow hoard everywhere hoard goes. I

### Licensing for hoard as both a paid SaaS and a self-hosted product

User decision relayed 2026-12-02 by the coordinator: hoard will be **both** a paid hosted SaaS that the user runs
for others **and** self-hostable. Hoard itself is MIT (`LICENSE`).

Anything hoard runs for tenants, or ships in the binary, must allow **commercial hosting for third parties**.

| License family | Example | Paid hoard SaaS | Self-host builds | Verdict |
|---|---|---|---|---|
| FSL "Competing Use" | Convex backend | **Forbidden** to run for tenants (substitutes for Convex Cloud) | Redistributing is allowed, but it poisons every operator who sells hosting | Never embed or spawn |
| ELv2 (Elastic) | none in this list | Forbids providing it "as a hosted or managed service" with substantial features | Same | Never embed |
| BUSL / SSPL | SpacetimeDB (no "Database Service") | Forbidden or source-disclosure of whole stack | Same | Never embed |
| AGPL / OSL-3.0 (network copyleft) | Liveblocks server, Triplit, TrailBase | Allowed, but hoard's users can demand source of the combined work. Linking into the MIT binary drags hoard to AGPL/OSL. I | Same | Avoid inside the binary; a separate unmodified process is arguable but not worth it |
| MIT / Apache-2.0 | edge-runtime (MIT, R), PocketBase, Centrifuge, modernc, tursogo, Convex **client** | Fine | Fine | OK |

- **BYO Convex (a) is fine in both modes.** Hoard never runs Convex. The tenant's app calls the tenant's own
  Convex Cloud or self-hosted deployment under the tenant's terms. Hoard uses only the Apache-2.0 client (if at
  all) and stores a secret.
  - Using the Convex Management API to create or link Convex Cloud projects for users is what that API is for.
    It's governed by Convex's ToS, not the FSL. I
- **Spawning Convex (b) is ruled out**, even as a self-host-only feature. The same codebase powers the paid SaaS,
  and a flag that turns it off there invites mistakes. I
- **Building Convex-like features (c)** is not a license problem: the FSL covers Convex's code, not its ideas.
  Write it clean-room, and don't copy code or tests from `convex-backend`. I
- **Conversion:** each version becomes Apache-2.0 "on the second anniversary of the date we make the Software
  available".
  - As of 2026-12-02, builds published on or before 2024-12-02 are Apache-2.0.
  - The first self-hosting release with dashboard and Postgres (around 2025-02-10) converts around 2027-02.
  - Two-year-old builds would pin hoard to stale clients and protocol, so they are not useful. I
- [fsl.software](https://fsl.software/): "You can do anything with FSL software except undermine its producer." It
  gives no examples of what counts as competing.

## 3. Function limits compared (R unless marked; pages checked 2026-12-02)

| Platform | CPU per request | Startup | Wall | Memory |
|---|---|---|---|---|
| CF Workers Free | 10 ms | 1 s global scope | no HTTP limit | 128 MB/isolate |
| CF Workers Paid | 30 s default, up to 5 min | 1 s | no HTTP limit | 128 MB |
| Netlify Edge Functions | 50 ms (waits excluded) | – | 40 s to headers | 512 MB |
| Fastly Compute | 50 ms vCPU | – | 2 min | 128 MB heap |
| Supabase Edge Functions | 2 s **per worker** | – | 150 s free / 400 s paid | 256 MB |
| Vercel Fluid (Node) | no cap, Active CPU billed | – | 300 s (Pro up to 800 s) | 2–4 GB |
| Deno Deploy (new) | no per-request cap, Active CPU hours billed | – | – | 512 MB |
| Convex query/mutation | 1 s user code (DB ops excluded) | – | – | 64 MiB (runtime) |
| Convex action | – | – | 30 min V8 / 10 min Node | 64 MiB V8 / 512 MiB Node |

- Convex arguments and return values: 16 MiB each (5 MiB Node action args). Per transaction: 16k docs written and
  32k scanned. Free tier: 1M calls/month and 20 GB-hours action compute
  ([limits](https://docs.convex.dev/production/state/limits)).
- Cloudflare: "The average Worker uses approximately 2.2 ms per request". Auth, SSR and large JSON land at
  10–20 ms. I/O waits don't count ([limits](https://developers.cloudflare.com/workers/platform/limits/), page
  modified 2026-11-25).
- **Deno Deploy will be sunset in April 2027** (banner on [deno.com/deploy](https://deno.com/deploy), linking to
  deno.com/blog/cloudflare). Vercel recommends moving off its Edge runtime to Node.
- Supabase edge-runtime compiled-in defaults (`.cargo/config.toml`): mem 256 MB, CPU soft 1000 / hard 2000 ms,
  timeout 400 s. These match the hosted Supabase docs
  ([limits](https://supabase.com/docs/guides/functions/limits)).
- Netlify: [edge limits](https://docs.netlify.com/build/edge-functions/limits/). Fastly:
  [compute limits](https://docs.fastly.com/products/compute-resource-limits). Vercel:
  [limitations](https://vercel.com/docs/functions/limitations). Deno:
  [pricing_and_limits](https://docs.deno.com/deploy/pricing_and_limits/).

### Boot CPU of common bundles in hoard's runtime (T, edge-runtime v1.80.0 binary, `per_request`, 6 workers each)

Metered `cpu_time_used` at shutdown for a worker that never got a request (raw edge-runtime, without hoard's
prelude/runtime.js):

| Bundle (esbuild, minified) | Size | Boot CPU (ms) |
|---|---|---|
| empty `export default {fetch}` | 65 B | 5–6 |
| `ConvexHttpClient` (convex 1.51.0) | 18 KB | 6–7 |
| `ConvexClient` (WebSocket) | 67 KB | 5–11 |
| zod 4 schema | 454 KB | 14–19 |

`fix-cold-start-cpu.md` measured hoard's own boot (prelude + runtime.js) at 10–12 ms on the same machine, and the
KV path adds 4–7 ms per request.

### CPU default recommendation (proposal, for open question 71)

**Raise the default `cpu_ms_per_request` to 50 ms.** Keep 10 ms as an admin-settable per-org value for anyone who
wants "Cloudflare free" parity.

- At 10 ms, the startup budget equals the per-request budget (stock edge-runtime has no separate startup limit).
  Any bundle that pulls in a mid-size library (zod alone ≈ 9 ms more on top of hoard's ~10–12 ms boot) fails the
  warm-up and so **every** request, on every host. Cloudflare gives startup 1 s for exactly this reason.
- Hoard's own per-request overhead (runtime.js, KV over loopback HTTP: 4–7 ms) comes out of the tenant's budget.
  On Cloudflare the platform's bindings are not billed to the Worker.
- 50 ms matches Netlify Edge and Fastly. It is still aggressive (Supabase, which runs the same runtime, uses 2 s).
  It keeps `while(true)` damage to 50 ms of one core per request.
- Small VPS: the limit exists to protect co-tenants, and the per-request kill is cheap. Quotas and metering
  already bound total CPU per org per day, so a higher per-request cap doesn't raise worst-case daily spend.
- Longer term: patch `strategy_per_request.rs` for a separate startup budget (e.g. 200 ms–1 s). Then the
  per-request default could drop back toward 10–20 ms without punishing imports.

## 4. How hoard could relate to Convex

| Option | Cost to build | Runtime cost | License | Fit with "one binary, many tenants" |
|---|---|---|---|---|
| **(a) BYO Convex** | Near zero | None in hoard | Tenant's own Convex Cloud or self-host: their problem | Good |
| (b) Hoard spawns a Convex backend per app/org | High | 0.3–1 GB RAM each, plus Node for `"use node"` | Competing Use: forbidden for the paid hoard SaaS (user decision 2026-12-02: SaaS + self-host) | Poor |
| (c) Hoard grows its own Convex-like layer | Very high | Low | Clean | Good in principle, but it is a second product |

**(a) BYO Convex** is close to working already. It needs:
- **Browser → Convex:** tenant apps get no CSP from hoard (only system apps do, `sysapps.go`), so
  `wss://*.convex.cloud` already works from the browser.
- **Functions → Convex:** go through the egress proxy (public hosts allowed). `ConvexHttpClient` costs about 1 ms of boot.
- **Deploy key and admin key:** store as a connector or app secret. Don't put them in the static bundle.
- **Identity gap (R):** hoard's Access identity JWT is **EdDSA**. Convex customJwt accepts only RS256/ES256, so
  Convex can't verify hoard visitors as-is. Fix: mint an ES256 variant, or a per-app `aud`, on the same JWKS.
  That makes "hoard Access → Convex `ctx.auth`" a small feature, not a platform.
- Optional later: the Convex Management API (OAuth app) could create or link a project per hoard app. It's
  beta, and Convex Cloud billing stays with the user.

**(b) Hoard spawns Convex** breaks most hoard rules:
- It is a sidecar per tenant, a 60 MB second binary (and Node) to embed, and a second set of auth, admin keys and
  dashboard.
- Metering and quotas can't see inside it.
- Footprint is ~0.3 GB+ idle per app on a small VPS.
- The FSL rules it out for anyone who sells hosting.
- Ruled out now that hoard will also be a paid SaaS (see section 2).

**(c) Own reactive layer.** Convex's hard parts are deterministic V8 queries with read-set tracking, OCC
serializable mutations, automatic subscription invalidation, schema and indexes, and a scheduler. Each is
months of work, and the user said hoard's functions must stay tiny.
- A cheaper middle path (proposal): expose per-app tables over the existing `changes` log, like PocketBase
  collections plus SSE subscriptions with per-row rules.
- Hoard already has single-writer txids, an SSE feed and `@hoard/sync`.
- It is not Convex (no reactive query functions). It is a known-good model.

## 5. Permissive alternatives for a tenant data layer

Gathered by a research subagent from repos, LICENSE files, npm and the Go proxy. Surprising items re-checked
by hand are marked R*.

| Project | License | Server / store | In one CGO-free Go binary? | State 2026-12-02 | TanStack DB collection |
|---|---|---|---|---|---|
| **PocketBase** | MIT | Go / SQLite (modernc) | **Yes, as a library** (`pocketbase.New`, `core.NewBaseApp` + `apis.NewRouter` → `http.Handler`) | v0.43.0 (2026-11-30), pre-1.0 | No |
| **Centrifuge** | MIT | Go pub/sub (memory, Redis optional) | **Yes, as a library** | v0.40.1, active (R*) | No |
| Turso sync | MIT | Rust `tursodb --sync-server` | No. Sidecar; Go has a client only | v0.8.4, pre-1.0. Whole-DB replication, not reactive queries | No |
| Replicache / RxDB / Evolu | Apache-2.0 / Apache-2.0 core / MIT | Client libraries; you write push/pull endpoints | Endpoints can be written in Go | Replicache npm frozen 2025-07; RxDB 17.6.0; Evolu active | RxDB yes |
| LiveStore | Apache-2.0 | Client SQLite event log; sync backend pluggable | Backend could be written in Go (I) | v0.5.1, pre-1.0 | No |
| Jazz 2.0 | MIT | Rust engine hosted by JS | No | 2.0.0-beta.7 | No |
| InstantDB | Apache-2.0 | Clojure/JVM + Postgres (logical repl) + S3 | No | No npm release since 2026-08-31 | No |
| Rocicorp Zero | Apache-2.0 | Node + Postgres 15+ | No | 1.12.0, very active | No |
| ElectricSQL | Apache-2.0 | Elixir + Postgres | No | Now `neondatabase/electric` (Databricks/Neon) (R*) | Yes |
| Supabase Realtime | Apache-2.0 | Elixir + Postgres, multi-tenant | No | Active | Supabase collection |
| PowerSync | Apache-2.0 (service) | Node + PG/Mongo/MySQL/MSSQL/Convex source + bucket store | No | v1.29.1 | Yes |
| TrailBase | **OSL-3.0** (copyleft incl. network use) | Rust + SQLite, Wasmtime | No, separate binary | v0.37.2, alpha | Yes |
| Triplit | **AGPL-3.0** | TS/Node | No | Dormant since 2025-09; founder joined Supabase | No |
| Liveblocks | Apache-2.0 client, **AGPL** server | TS | No | Active | No |
| SpacetimeDB | **BUSL-1.1** (no "Database Service"; AGPL 2031) | Rust | No | v2.16.3 | No |
| Convex | **FSL-1.1-Apache-2.0** | Rust + SQLite/PG/MySQL | No | Daily builds | Yes |

- **PocketBase moved off GitHub (R*).** `github.com/pocketbase/pocketbase` is archived (last push 2026-10-26).
  The Go module is now `ganigeorgiev.com/pocketbase/pocketbase` (v0.43.0 on the Go proxy, served from a
  self-hosted git forge).
  - Realtime is SSE (`/api/realtime`, `PB_CONNECT`, subscriptions set by POST, view rules checked per record).
    JS hooks run in goja. The driver is modernc by default, swappable via `DBConnect`.
  - Each `BaseApp` has its own broker, hooks and cron, so several apps per process look possible but aren't
    documented. I
  - It has a single maintainer and is pre-1.0 with no compatibility promise. Take it as a design to copy (collections +
    rules + SSE), not a dependency inside hoard's core.
- **Supabase is acquiring Turso** (announced 2026-10-02, R*:
  [blog](https://supabase.com/blog/supabase-is-acquiring-turso)). The post says nothing about the MIT repo, libSQL or
  the Go bindings. That adds one more reason not to make tursogo the default (section 6).
- Everything permissive with a real reactive server needs **Postgres** (Instant, Zero, Electric, Supabase
  Realtime, PowerSync), which breaks "one binary, no sidecar".
- Takeaway: hoard's `changes` log + SSE (`livesync`) + `@hoard/sync` already has PocketBase's realtime shape.
  For tenants, the realistic path is to extend that (per-app collections with row rules) or let tenants bring a
  backend (Convex, Supabase, PocketBase on their own box).

## 6. DB driver default (open question 49)

Nothing here argues for tursogo. Recommendation (proposal): **switch the default to `DB_DRIVER=sqlite`
(modernc) now, and keep `turso` opt-in.**

- Hoard uses no Turso-only feature. Change capture is standard triggers, not Turso CDC. No `BEGIN CONCURRENT`,
  no sync, no remote URL. The only Turso references in `server/` are the driver switch (`internal/db/db.go`,
  `cmd/hoard/main.go`) and tests.
- tursogo is still **v0.8.4** (2026-11-20), with v0.9.0 at `-pre.7`. Turso's README: "we have not yet reached
  1.0… keep independent backups" and "not at 100%" SQLite compatible
  ([README FAQ](https://github.com/tursodatabase/turso)). It extracts and dlopens a native `.so` at runtime, and
  has already crashed the process once via purego (`db-shutdown-crash.md`).
- Supabase is acquiring Turso (2026-10-02) and has said nothing about the OSS engine's or Go bindings'
  roadmap. The bindings may get more attention or less. Either way, don't make the default depend on it.
- modernc v1.64.0 (2026-12-01) is the real SQLite engine transpiled to Go. It keeps `CGO_ENABLED=0` and could go
  back to a fully static binary if tursogo is ever dropped.
- Convex itself defaults to SQLite (C SQLite via rusqlite, I) and offers Postgres for scale. "Boring SQLite
  default, swappable store" is the same posture.
- If hoard ever adds per-app tables (option c), every tenant's data sits in the engine, and that is where pre-1.0
  risk costs most. The paid SaaS (user decision 2026-12-02) raises the stakes further: it holds other people's
  data.
- The brief asked for Turso. Turso stays one env var away, and the file format is shared, so switching back
  costs nothing. Revisit at tursogo 1.0 or if Turso sync or MVCC becomes a feature hoard needs.
