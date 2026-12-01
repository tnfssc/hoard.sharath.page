---
name: finding-runtime-missing-from-builds
description: Verified 2026-12-02 — pnpm build and the release workflow build hoard without -tags edgeruntime (functions 503); the Dockerfile now embeds the runtime from the edge-runtime image and was verified end to end.
---

# Which builds have the function runtime

**Status:** verified 2026-12-02.

| Build                                        | Runtime | Notes                                                                    |
| -------------------------------------------- | ------- | ------------------------------------------------------------------------ |
| `scripts/e2e-dataplane.sh`                   | yes     | runs `fetch-edge-runtime.sh`, builds `-tags edgeruntime`                 |
| `pnpm build` (`server/package.json`)         | **no**  | plain `go build`; README shows the extra tagged build step               |
| `.github/workflows/release.yml` binaries     | **no**  | fine as CLI clients; as servers only static apps work                    |
| `Dockerfile` (changed 2026-12-02)            | yes     | `FROM ghcr.io/supabase/edge-runtime:v1.80.0`, zstd in the Go stage, `-tags edgeruntime` |

- Docker check: image built, container started (`functions="available"`), todo skill example deployed with the
  CLI, `POST`/`GET /api/todos` answered. So Landlock + egress work under Docker's default seccomp profile.
- `TARGETARCH` picks the blob name; only amd64 was built.
- Open-questions #48 covers release binaries and `pnpm build`.
