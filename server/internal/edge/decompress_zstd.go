//go:build edgeruntime && linux && (amd64 || arm64)

package edge

import (
	"bytes"
	"io"

	"github.com/klauspost/compress/zstd"
)

func decompress(dst io.Writer, blob []byte) error {
	dec, err := zstd.NewReader(bytes.NewReader(blob), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return err
	}
	defer dec.Close()
	_, err = io.Copy(dst, dec)
	return err
}
