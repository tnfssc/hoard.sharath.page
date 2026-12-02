# syntax=docker/dockerfile:1
# One image = the hoard binary (docs/deploy.md). Panels are built with Node,
# edge-runtime comes from its upstream image, both are embedded into the Go
# binary, and the runtime image carries only that binary.
#
#   docker build -t hoard .
#   docker buildx build --platform linux/amd64,linux/arm64 -t hoard .
#
# Node and Go stages run on the build machine and cross-compile, so a
# multi-arch build needs no QEMU.

ARG EDGE_RUNTIME_VERSION=v1.80.0

FROM --platform=$BUILDPLATFORM node:24.15.0-trixie-slim AS panels
WORKDIR /src
RUN npm install -g pnpm@11.21.0
# Packages are fetched from the lockfile alone, so this layer survives any
# source change; the install below is offline. No per-package manifest list
# to keep in sync with the workspace.
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
RUN pnpm fetch --frozen-lockfile
COPY . .
RUN pnpm install --offline --frozen-lockfile \
    && pnpm --filter @hoard/console --filter @hoard/admin build \
    && node scripts/embed-panels.mjs

# edge-runtime for the target architecture; only its binary is copied out.
FROM ghcr.io/supabase/edge-runtime:${EDGE_RUNTIME_VERSION} AS edge-runtime

# Debian builder: the binary links the glibc loader (purego), matching the
# runtime image. An alpine builder would produce a musl binary that can't start.
FROM --platform=$BUILDPLATFORM golang:1.27.3-trixie AS server
ARG TARGETARCH
ARG BUILDARCH
RUN apt-get update && apt-get install -y --no-install-recommends zstd && rm -rf /var/lib/apt/lists/*
# Same blob scripts/fetch-edge-runtime.sh writes: stripped when the builder
# can, zstd -19. Kept above the source copy so code changes reuse it.
COPY --from=edge-runtime /usr/local/bin/edge-runtime /tmp/edge-runtime
RUN if [ "$TARGETARCH" = "$BUILDARCH" ]; then strip /tmp/edge-runtime; fi \
    && mkdir -p /blob \
    && zstd -q -19 -T0 /tmp/edge-runtime -o /blob/edge-runtime-linux-${TARGETARCH}.zst \
    && rm /tmp/edge-runtime
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=panels /src/server/internal/sysapps/dist internal/sysapps/dist/
ARG HOARD_VERSION=dev
# CGO_ENABLED=0 cross-compiles; with DB_DRIVER=turso, tursogo dlopens its
# embedded engine through purego, and edge-runtime needs glibc anyway, which is
# why the runtime image is distroless/cc (glibc + libgcc).
RUN cp /blob/*.zst internal/edge/blob/ \
    && GOOS=linux GOARCH=$TARGETARCH CGO_ENABLED=0 go build -tags edgeruntime -trimpath \
       -ldflags="-s -w -X main.version=${HOARD_VERSION}" -o /out/hoard ./cmd/hoard \
    && install -d -o 65532 -g 65532 /out/data

FROM gcr.io/distroless/cc-debian13:nonroot
COPY --from=server /out/hoard /hoard
COPY --from=server --chown=65532:65532 /out/data /data
USER nonroot
# Database, secret, app files and the extracted edge-runtime (~130 MB) live here.
VOLUME ["/data"]
ENV PORT=3000 \
    DATA_DIR=/data
EXPOSE 3000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/hoard", "healthcheck"]
ENTRYPOINT ["/hoard"]
