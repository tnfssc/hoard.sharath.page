# syntax=docker/dockerfile:1
# Zero-dependency Go binary -> distroless/static runtime image.
FROM --platform=$BUILDPLATFORM golang:1.27.3-trixie AS build
ARG TARGETARCH
ARG HOARD_VERSION=dev
WORKDIR /src
COPY go.mod *.go ./
COPY web/ ./web/
RUN GOOS=linux GOARCH=$TARGETARCH CGO_ENABLED=0 go build -trimpath \
       -ldflags="-s -w -X main.version=${HOARD_VERSION}" -o /out/hoard . \
    && install -d -o 65532 -g 65532 /out/data

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/hoard /hoard
COPY --from=build --chown=65532:65532 /out/data /data
USER nonroot
VOLUME ["/data"]
ENV PORT=3000 DATA_DIR=/data
EXPOSE 3000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/hoard", "healthcheck"]
ENTRYPOINT ["/hoard"]
