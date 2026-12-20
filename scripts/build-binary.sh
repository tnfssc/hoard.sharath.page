#!/usr/bin/env bash
# Build release binaries: panels -> embedded -> one `hoard` binary per target
# in dist/hoard-<os>-<arch>.
#
#   scripts/build-binary.sh                              # host os/arch
#   scripts/build-binary.sh linux/amd64 linux/arm64 darwin/arm64
#   SKIP_PANELS=1 scripts/build-binary.sh linux/amd64    # reuse embedded panels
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
  out="$ROOT/dist/hoard-$os-$arch"
  echo "--- $target -> dist/hoard-$os-$arch"
  (cd server && GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o "$out" ./cmd/hoard)
  echo "$(du -h "$out" | cut -f1)  $out ($VERSION)"
done
