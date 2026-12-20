# syntax=docker/dockerfile:1
# One image = the hoard binary (docs/deploy.md). Panels are built with Node,
# embedded into the Go binary, and the runtime image carries only that binary.
#
#   docker build -t hoard .
#   docker buildx build --platform linux/amd64,linux/arm64 -t hoard .

FROM --platform=$BUILDPLATFORM node:24.15.0-trixie-slim AS panels
WORKDIR /src
RUN npm install -g pnpm@11.21.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
RUN pnpm fetch --frozen-lockfile
COPY . .
RUN pnpm install --offline --frozen-lockfile \
    && pnpm --filter @hoard/console --filter @hoard/admin build \
    && node scripts/embed-panels.mjs

FROM --platform=$BUILDPLATFORM golang:1.27.3-trixie AS server
ARG TARGETARCH
ARG HOARD_VERSION=dev
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=panels /src/server/internal/sysapps/dist internal/sysapps/dist/
RUN GOOS=linux GOARCH=$TARGETARCH CGO_ENABLED=0 go build -trimpath \
       -ldflags="-s -w -X main.version=${HOARD_VERSION}" -o /out/hoard ./cmd/hoard \
    && install -d -o 65532 -g 65532 /out/data

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=server /out/hoard /hoard
COPY --from=server --chown=65532:65532 /out/data /data
USER nonroot
VOLUME ["/data"]
ENV PORT=3000 \
    DATA_DIR=/data
EXPOSE 3000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/hoard", "healthcheck"]
ENTRYPOINT ["/hoard"]
