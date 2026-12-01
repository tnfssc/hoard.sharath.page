//go:build edgeruntime && linux && arm64

package edge

import _ "embed"

//go:embed blob/edge-runtime-linux-arm64.zst
var embeddedZst []byte
