# syntax=docker/dockerfile:1
# One image = the hoard binary. The panels are built with Node, embedded into
# the Go binary, and the runtime image carries only that binary.

FROM node:24.15.0-bookworm-slim AS panels
WORKDIR /src
RUN npm install -g pnpm@11.21.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml tsconfig.base.json ./
COPY apps/console/package.json apps/console/
COPY apps/admin/package.json apps/admin/
COPY packages/sdk/package.json packages/sdk/
COPY packages/ui/package.json packages/ui/
COPY server/package.json server/
RUN pnpm install --frozen-lockfile --filter "@hoard/console..." --filter "@hoard/admin..."
COPY apps apps
COPY packages packages
RUN pnpm --filter @hoard/console --filter @hoard/admin build

# The function runtime (Supabase edge-runtime), embedded with -tags edgeruntime
# like scripts/fetch-edge-runtime.sh does outside Docker.
FROM ghcr.io/supabase/edge-runtime:v1.80.0 AS edge

# Debian builder: the binary links the glibc loader (see below), matching the runtime.
FROM golang:1.27.3-trixie AS server
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends zstd && rm -rf /var/lib/apt/lists/*
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=panels /src/apps/console/dist internal/sysapps/dist/console/
COPY --from=panels /src/apps/admin/dist internal/sysapps/dist/admin/
COPY --from=edge /usr/local/bin/edge-runtime /tmp/edge-runtime
RUN zstd -q -19 -T0 -f /tmp/edge-runtime -o internal/edge/blob/edge-runtime-linux-${TARGETARCH:-amd64}.zst && rm /tmp/edge-runtime
ARG HOARD_VERSION=dev
# tursogo needs no cgo: it embeds its engine library and dlopens it at runtime,
# which is why the runtime image is distroless/cc (glibc + libgcc), not static.
RUN CGO_ENABLED=0 go build -tags edgeruntime -trimpath -ldflags="-s -w -X main.version=${HOARD_VERSION}" -o /out/hoard ./cmd/hoard \
    && install -d -o 65532 -g 65532 /out/data

FROM gcr.io/distroless/cc-debian13:nonroot
COPY --from=server /out/hoard /hoard
COPY --from=server --chown=65532:65532 /out/data /data
USER nonroot
VOLUME ["/data"]
ENV PORT=3000 \
    DATA_DIR=/data \
    TURSO_GO_CACHE_DIR=/data/.cache/turso
EXPOSE 3000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/hoard", "healthcheck"]
ENTRYPOINT ["/hoard"]
