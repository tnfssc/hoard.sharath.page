---
name: packaging-docker-image
description: Verified 2026-12-02 — how the Dockerfile builds the image (pnpm fetch + offline install, edge-runtime via COPY --from per TARGETARCH, cross-compile on BUILDPLATFORM), size, and the container e2e.
---

# Docker image

**Status:** built and verified 2026-12-02. **Code:** `Dockerfile`, `.dockerignore`, `docker-compose.yml`.

- **No per-package manifest list.** The panels stage copies only root `package.json`, `pnpm-lock.yaml`,
  `pnpm-workspace.yaml`, runs `pnpm fetch` (lockfile only, cached layer), then `COPY . .` and
  `pnpm install --offline`. New workspace packages need no Dockerfile change (the old file missed
  `packages/sync`).
- **Runtime:** `FROM ghcr.io/supabase/edge-runtime:${EDGE_RUNTIME_VERSION}` resolves to the target arch;
  the Go stage copies `/usr/local/bin/edge-runtime`, strips it when native, `zstd -19` into
  `internal/edge/blob/edge-runtime-linux-${TARGETARCH}.zst`, builds `-tags edgeruntime`. The blob step sits above
  `COPY server/` so code edits don't redo the ~30 s compression.
- **Multi-arch without QEMU:** Node and Go stages are `--platform=$BUILDPLATFORM` and cross-compile; the final
  stage only copies. `docker buildx build --platform linux/arm64` built here (not run).
- Final stage `gcr.io/distroless/cc-debian13:nonroot`, `/data` volume owned by 65532, `HEALTHCHECK hoard
  healthcheck`.
- Size: 60 MB compressed (amd64), 62 MB (arm64); ~113 MB unpacked. The volume gains ~130 MB on the first function
  call (`/data/runtime`).
- Verified: `HOARD_IMAGE=<tag> scripts/e2e-dataplane.sh` (19 checks, host network, data bind-mounted) and
  `docker compose up` on its bridge network (sign up, deploy, function, SSRF probes blocked, `landlock=true`,
  exit 0 on stop). Rootless Docker 29.6.2, kernel 7.0.
- Rootless Docker maps container root to the invoking user, so the e2e runs the container as `0:0` there.
