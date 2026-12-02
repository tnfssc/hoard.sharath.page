#!/usr/bin/env bash
# Build release binaries: panels -> embedded -> one `hoard` binary per target
# in dist/hoard-<os>-<arch>.
#
# Linux targets embed edge-runtime (`-tags edgeruntime`, blob pulled from the
# edge-runtime image by fetch-edge-runtime.sh, so they need docker + zstd).
# Other targets have no runtime: static sites and panels work, functions answer
# 503 functions_unavailable (edge-runtime ships no macOS build since v1.74.3).
#
#   scripts/build-binary.sh                              # host os/arch
#   scripts/build-binary.sh linux/amd64 linux/arm64 darwin/arm64
#   SKIP_PANELS=1 scripts/build-binary.sh linux/amd64    # reuse embedded panels
#   HOARD_VERSION=v1.2.3 scripts/build-binary.sh         # default: git describe
#
# CGO_ENABLED=0 always: the binary cross-compiles from any host. The tursogo
# engine (DB_DRIVER=turso) loads through purego's fakecgo, and purego still
# links the glibc loader, so Linux hosts need glibc >= 2.34 (edge-runtime needs that too).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if [ "$#" -eq 0 ]; then
  set -- "$(go env GOOS)/$(go env GOARCH)"
fi
VERSION="${HOARD_VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"

if [ -z "${SKIP_PANELS:-}" ]; then
  echo "--- panels"
  pnpm --filter @hoard/console --filter @hoard/admin build
fi
node scripts/embed-panels.mjs

mkdir -p dist
for target in "$@"; do
  os="${target%/*}"
  arch="${target#*/}"
  case "$target" in
    linux/amd64 | linux/arm64)
      "$ROOT/scripts/fetch-edge-runtime.sh" "$arch"
      tags=edgeruntime
      ;;
    darwin/amd64 | darwin/arm64 | linux/*) tags="" ;;
    *) echo "unsupported target: $target (want linux/amd64, linux/arm64, darwin/arm64)" >&2; exit 2 ;;
  esac
  out="$ROOT/dist/hoard-$os-$arch"
  echo "--- $target${tags:+ (+edge-runtime)} -> dist/hoard-$os-$arch"
  (cd server && GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -tags "$tags" \
    -ldflags "-s -w -X main.version=$VERSION" -o "$out" ./cmd/hoard)
  echo "$(du -h "$out" | cut -f1)  $out ($VERSION)"
done
