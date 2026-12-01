//go:build !edgeruntime || !linux || !(amd64 || arm64)

package edge

import (
	"errors"
	"io"
)

// No embedded runtime: functions need EDGE_RUNTIME_BIN.
var embeddedZst []byte

func decompress(io.Writer, []byte) error { return errors.New("no embedded runtime") }
