# syntax=docker/dockerfile:1
# One image = the hoard binary. The React SPA builds into server/dist, embeds
# into the static Go binary, and the runtime image carries only that binary.
FROM --platform=$BUILDPLATFORM node:24.15.0-trixie-slim AS web
WORKDIR /src
RUN npm install -g pnpm@11.21.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/console/package.json apps/console/
RUN pnpm fetch --frozen-lockfile
COPY . .
RUN pnpm install --offline --frozen-lockfile --trust-lockfile \
    && pnpm --filter @hoard/console build

FROM --platform=$BUILDPLATFORM golang:1.27.3-trixie AS server
ARG TARGETARCH
ARG HOARD_VERSION=dev
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=web /src/server/dist dist/
RUN GOOS=linux GOARCH=$TARGETARCH CGO_ENABLED=0 go build -trimpath \
       -ldflags="-s -w -X main.version=${HOARD_VERSION}" -o /out/hoard . \
    && install -d -o 65532 -g 65532 /out/data

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=server /out/hoard /hoard
COPY --from=server --chown=65532:65532 /out/data /data
USER nonroot
VOLUME ["/data"]
ENV PORT=3000 DATA_DIR=/data
EXPOSE 3000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/hoard", "healthcheck"]
ENTRYPOINT ["/hoard"]
