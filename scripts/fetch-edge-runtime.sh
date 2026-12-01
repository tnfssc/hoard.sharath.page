#!/usr/bin/env bash
# Pull the Supabase edge-runtime binary out of its container image, strip it
# and zstd-compress it into server/internal/edge/blob/, where `go build
# -tags edgeruntime` embeds it. The blob is gitignored; release and Docker
# builds run this first.
#
#   scripts/fetch-edge-runtime.sh            # host architecture
#   scripts/fetch-edge-runtime.sh arm64      # linux/arm64 (needs the image's arm64 variant)
#   FORCE=1 scripts/fetch-edge-runtime.sh    # rebuild even if the blob exists
set -euo pipefail

VERSION="${EDGE_RUNTIME_VERSION:-v1.80.0}"
IMAGE="ghcr.io/supabase/edge-runtime:${VERSION}"
ARCH="${1:-$(uname -m)}"
case "$ARCH" in
  x86_64 | amd64) ARCH=amd64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *) echo "unsupported architecture: $ARCH (want amd64 or arm64)" >&2; exit 2 ;;
esac

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT_DIR="$ROOT/server/internal/edge/blob"
OUT="$OUT_DIR/edge-runtime-linux-${ARCH}.zst"
if [ -s "$OUT" ] && [ -z "${FORCE:-}" ]; then
  echo "exists: $OUT (FORCE=1 to rebuild)"
  exit 0
fi
for tool in docker zstd; do
  command -v "$tool" >/dev/null || { echo "need $tool on PATH" >&2; exit 1; }
done

WORK="$(mktemp -d "${TMPDIR:-/tmp}/edge-runtime.XXXXXX")"
CID=""
cleanup() {
  [ -n "$CID" ] && docker rm -f "$CID" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

if ! docker image inspect "$IMAGE" --format '{{.Architecture}}' 2>/dev/null | grep -qx "$ARCH"; then
  docker pull --platform "linux/${ARCH}" "$IMAGE"
fi
CID="$(docker create --platform "linux/${ARCH}" "$IMAGE")"
docker cp "$CID:/usr/local/bin/edge-runtime" "$WORK/edge-runtime"

# Strip when the host strip understands the target (native builds); the
# image binary is already mostly stripped, so skipping costs little.
if [ "$ARCH" = "$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')" ] && command -v strip >/dev/null; then
  strip "$WORK/edge-runtime" || true
fi
mkdir -p "$OUT_DIR"
zstd -q -19 -T0 -f "$WORK/edge-runtime" -o "$WORK/out.zst"
mv "$WORK/out.zst" "$OUT"
echo "wrote $OUT ($(du -h "$OUT" | cut -f1)) from $IMAGE"
