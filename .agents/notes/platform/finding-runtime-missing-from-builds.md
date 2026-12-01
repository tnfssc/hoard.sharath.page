---
name: finding-runtime-missing-from-builds
description: Verified 2026-12-02 — which builds embed the function runtime. Release binaries (linux) and the Docker image do via scripts/build-binary.sh / the Dockerfile; plain `pnpm build` and `go build` don't (functions 503).
---

# Which builds have the function runtime

**Status:** verified 2026-12-02. Closes open-questions #53.

| Build                                     | Runtime | Notes                                                                      |
| ----------------------------------------- | ------- | -------------------------------------------------------------------------- |
| `scripts/build-binary.sh` (`pnpm build:binary`) | linux yes, darwin no | fetches the blob per arch, `-tags edgeruntime`; see `packaging-build-binary.md` |
| `.github/workflows/release.yml`           | linux yes | runs `build-binary.sh linux/amd64 linux/arm64 darwin/arm64`, e2e on amd64 first |
| `Dockerfile`                              | yes     | `COPY --from=ghcr.io/supabase/edge-runtime` per `TARGETARCH`, zstd, `-tags edgeruntime` |
| `scripts/e2e-dataplane.sh`                | yes     | builds its own tagged binary unless `HOARD_BIN` / `HOARD_IMAGE` is set     |
| `pnpm build` (`server/package.json`)      | **no**  | dev/CI build, kept docker-free on purpose; functions answer 503            |

- `pnpm build` stays runtime-free: fetching the blob needs Docker and 130 MB, which CI's check job and casual
  builds shouldn't pay. Anything shipped goes through `build-binary.sh` or the Dockerfile.
- linux/arm64 builds (binary and image) but has never been run.
