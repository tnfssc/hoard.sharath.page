---
name: research-single-binary
description: Verified 2026-12-02. Ship the platform as one static Go binary that embeds the React SPA and a zstd-compressed edge-runtime, extracts it to a cache dir and runs it as a child; needs a glibc base. Numbers, Go SQLite options, certmagic, cross-compile matrix.
---

# Single-binary packaging

Verified 2026-12-01/02 on linux x64. **T** means tested here, **R** means read in a primary source (repo, releases
or module source). Scratch work is in `.tmp/research-binary/`: `goembed/host` (prototype), `goembed/sq`,
`goembed/tls`, `deno/`, `edge-host/`.

## Decision (user: "Golang where you can")

The host is one Go binary: control plane, data plane, the React SPA via `go:embed`, and SQLite. It embeds
`edge-runtime` (the runtime pick, see `research-runtime.md`) zstd-compressed, behind per-arch build tags. On
first run it extracts the runtime to `<cache>/runtime/<sha>/edge-runtime` and execs it as a child.

TanStack Start SSR is out; TanStack DB stays client-side, fed by Go SSE/WebSocket endpoints. The Docker image
wraps the same binary on `gcr.io/distroless/cc-debian13`.

## Embed + extract + exec prototype (T, `goembed/host`)

The binary runs from an empty dir. At startup it:
- does a modernc SQLite write and query;
- serves the embedded SPA;
- extracts edge-runtime and runs it with `--policy per_request`;
- has the main service spawn a user worker, and gets `hello from isolate supabase-edge-runtime-1.80.0`.

`Pdeathsig` kills the child when the host dies (linux-only file).

- **Runtime blob size:**

  | Binary | Raw | Stripped | zstd -19 | zstd -22 | xz -9e |
  |---|---|---|---|---|---|
  | edge-runtime 1.80.0 | 167 MB | 130 MB | 34 MB | 32 MB | 29.5 MB |
  | workerd | 157 MB | – | 38 MB | 37 MB | 34 MB |

  zstd decompresses in about 0.15 s; xz takes about 1 s. Use zstd via `klauspost/compress`.
- **Host binary size** (`CGO_ENABLED=0 -s -w`): 45 MB for linux/amd64 with edge-runtime embedded. Without the
  runtime it is about 10 MB (SPA + modernc), which is what the arm64 and darwin builds came to.
- **Startup:**
  - First run: extraction 0.30 s; first function response 0.1–3 s (varied a lot; fresh 130 MB file on btrfs).
  - Cached runs: about 45 ms to hash the embedded blob for the cache key (precompute it at build time to drop
    this), then edge-runtime boot to first isolate response about 0.10 s. Warm request 2 ms.
- **Shared libs:** edge-runtime needs glibc ≥ 2.34 plus `libgcc_s` (no openssl). workerd needs glibc ≥ 2.27 only.

| Base image | edge-runtime | workerd |
|---|---|---|
| `distroless/static` | fails (no `ld.so`) | fails |
| alpine 3.22 | fails | fails |
| `distroless/base` | fails (missing `libgcc_s`) | works |
| `distroless/cc-debian13` | works, 0.10 s first response | – |
| `debian:stable-slim` | works | – |

All of this is T. The current `Dockerfile` (`distroless/static`) must move to `cc-debian13`. The bare binary
needs a glibc ≥ 2.34 host: Debian 12, Ubuntu 22.04 and RHEL 9 or newer. musl hosts are unsupported.

- **Gotchas:**
  - Extract under the data/cache dir, not `/tmp`: `noexec` mounts and read-only rootfs.
  - Write to a temp file, then `rename`, so concurrent starts are safe.
  - Old `<sha>` dirs need pruning.

## Cross-compile matrix

| Target | Go host | edge-runtime 1.80 | workerd |
|---|---|---|---|
| linux/amd64 | T builds and runs | T docker image binary | R npm package |
| linux/arm64 | T builds (not run) | R docker image only | R npm package |
| darwin/arm64 | T builds (not run) | R none since v1.74.3 tarball | R npm package |

- R: edge-runtime releases after v1.74.3 (x86_64-linux, aarch64-linux, aarch64-darwin tarballs) have no assets.
  Linux binaries come from `ghcr.io/supabase/edge-runtime` (amd64 + arm64 manifest). `research-runtime.md`
  claims native arm64 tarballs are still released; GitHub says otherwise.
- Darwin build: either embed v1.74.3, build edge-runtime from source with cargo, or ship darwin with functions
  disabled for dev only. The prototype does the last through `rt_other.go`.
- CI per-arch build: copy the runtime out of the image with `docker create --platform`, strip, zstd, then
  `go build`.

## SQLite / Turso from Go (T, `goembed/sq`, 100k inserts in one transaction)

| Driver | Mechanism | Static binary | Size | 100k inserts | SQLite |
|---|---|---|---|---|---|
| `modernc.org/sqlite` v1.64.0 | C translated to Go | yes, cross-compiles everywhere | 6.5 MB | 0.41 s | 3.54.1 |
| `ncruces/go-sqlite3` v0.38.2 | wasm on wazero | yes | 7.6 MB | 0.35 s | 3.54.1 |
| `turso.tech/database/tursogo` v0.8.4 | `go:embed`s a 20 MB `.so` per platform, extracts it to `UserCacheDir`, loads it via purego | **no**: dynamically linked, cross-compiles, needs glibc (fails on distroless/static and alpine) | 25 MB | 0.75 s | – |

- Baseline: a Go binary with no SQLite is 3.5 MB, so the Size column is mostly the driver.
- R, tursogo: has remote partial sync, has not reached 1.0, and its README says to keep backups.
- R: `go-libsql` (embedded replicas) needs CGO and covers linux/darwin only. `libsql-client-go` is remote-only.
- **Recommend modernc.** It is mature SQLite, fully static, and Drizzle-style schemas map to plain SQL
  migrations. Turso (tursogo) can be added later behind `database/sql` if its sync or MVCC is wanted. Since
  edge-runtime already forces glibc, tursogo's glibc need costs nothing extra.

## TLS in-process (T compile + decision hook, R issuance)

- `certmagic` v0.25.6 (Apache-2.0) adds about 5.5 MB.
- T: `OnDemand.DecisionFunc(ctx, name) error` rejected an unknown SNI at the handshake (`decision func: unknown
  host`). An allowed name went to ACME: account registered at LE staging, then the order stalled with no public
  reachability.
- For the user's main setup, behind Cloudflare Tunnel, TLS is off and the host serves plain HTTP.
- R: Let's Encrypt allows 50 certs per registered domain per week. So a per-site on-demand cert under `*.org.base`
  will hit the limit. Use a DNS-01 wildcard per org (certmagic + `libdns/*` provider). Keep on-demand for
  verified custom domains only.
- "Run Caddy yourself" stays a documented alternative; no extra code needed.

## Licenses (R, GitHub API)

| Component | License |
|---|---|
| edge-runtime | MIT |
| workerd | Apache-2.0 |
| certmagic | Apache-2.0 |
| tursogo / go-libsql | MIT |
| modernc sqlite | BSD-3 |

Embedding and redistributing a runtime needs only the bundled LICENSE/NOTICE text, shipped e.g. via a
`--licenses` flag.

## Rejected (evaluated before the Go decision)

- **Deno compile** (T, by fork agent):
  - Works: TanStack Start 1.170 + Nitro `deno_server` compiled to 126 MB and served SSR and a libsql query from
    an empty dir.
  - Native addons get extracted to `/tmp/deno-native-addons` and are never cleaned up.
  - Cross-compiles to arm64/darwin; needs a clean `node_modules` per target.
  - Downside: a 105 MB floor before the runtime is even added.
- **edge-runtime as host** (T):
  - Its main worker can't use `node:sqlite`, libsql/Turso natives, `Deno.dlopen` or subprocesses.
  - It can't embed an eszip in its binary.
- **Bun compile:** not tested; dropped after the Go decision.
