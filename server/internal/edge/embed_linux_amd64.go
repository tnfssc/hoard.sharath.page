//go:build edgeruntime && linux && amd64

package edge

import _ "embed"

// Built with -tags edgeruntime after scripts/fetch-edge-runtime.sh has put the
// zstd-compressed binary here.
//
//go:embed blob/edge-runtime-linux-amd64.zst
var embeddedZst []byte
