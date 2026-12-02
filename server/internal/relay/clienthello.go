// Package relay forwards public TLS to hoard instances that sit behind NAT,
// without terminating TLS: the relay reads the SNI from the ClientHello,
// picks the home agent that owns that name, and splices bytes through. The
// home agent terminates TLS itself, so certificates and plaintext stay home.
package relay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

const (
	recordHandshake = 22
	handshakeHello  = 1
	extServerName   = 0
	maxRecordLen    = 1 << 14
)

// Errors returned by ReadClientHello. They are logged at debug level only:
// anything that is not TLS or names nothing we route is closed silently.
var (
	ErrNotHandshake = errors.New("not a TLS handshake")
	ErrMalformed    = errors.New("malformed ClientHello")
	ErrTooLarge     = errors.New("ClientHello exceeds the size cap")
	ErrNoSNI        = errors.New("ClientHello has no valid server_name")
)

// ReadClientHello reads the first TLS handshake message from r, reading at
// most max bytes, and returns every byte it consumed (so the caller can
// replay them to the backend) together with the SNI host name, lowercased.
// It never terminates TLS and never reads past the ClientHello.
func ReadClientHello(r io.Reader, max int) (raw []byte, sni string, err error) {
	var msg []byte // handshake message body, without the 4-byte header
	need := -1     // total handshake bytes wanted (header included), once known
	var hs []byte  // reassembled handshake stream
	for need < 0 || len(hs) < need {
		var hdr [5]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return raw, "", fmt.Errorf("read record header: %w", err)
		}
		raw = append(raw, hdr[:]...)
		if hdr[0] != recordHandshake {
			return raw, "", ErrNotHandshake
		}
		if hdr[1] != 3 {
			return raw, "", ErrNotHandshake
		}
		n := int(hdr[3])<<8 | int(hdr[4])
		if n == 0 || n > maxRecordLen {
			return raw, "", ErrMalformed
		}
		if len(raw)+n > max {
			return raw, "", ErrTooLarge
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return raw, "", fmt.Errorf("read record body: %w", err)
		}
		raw = append(raw, body...)
		hs = append(hs, body...)
		if need < 0 && len(hs) >= 4 {
			if hs[0] != handshakeHello {
				return raw, "", ErrMalformed
			}
			l := int(hs[1])<<16 | int(hs[2])<<8 | int(hs[3])
			if l < 2 {
				return raw, "", ErrMalformed
			}
			need = 4 + l
			if need > max {
				return raw, "", ErrTooLarge
			}
		}
	}
	msg = hs[4:need]
	sni, err = parseSNI(msg)
	return raw, sni, err
}

// ParseClientHello extracts the SNI from a complete handshake message
// (the bytes after the record layer, starting with the 4-byte handshake header).
func ParseClientHello(hs []byte) (string, error) {
	if len(hs) < 4 || hs[0] != handshakeHello {
		return "", ErrMalformed
	}
	l := int(hs[1])<<16 | int(hs[2])<<8 | int(hs[3])
	if len(hs) < 4+l {
		return "", ErrMalformed
	}
	return parseSNI(hs[4 : 4+l])
}

// parseSNI walks the ClientHello body: version, random, session id, cipher
// suites, compression methods, then extensions.
func parseSNI(b []byte) (string, error) {
	c := cursor{b: b}
	c.skip(2 + 32) // legacy_version, random
	c.skip(int(c.u8()))
	c.skip(int(c.u16()))
	c.skip(int(c.u8()))
	if c.err != nil {
		return "", ErrMalformed
	}
	if c.empty() {
		return "", ErrNoSNI // no extensions at all
	}
	exts := cursor{b: c.bytes(int(c.u16()))}
	if c.err != nil {
		return "", ErrMalformed
	}
	for !exts.empty() {
		typ := exts.u16()
		data := exts.bytes(int(exts.u16()))
		if exts.err != nil {
			return "", ErrMalformed
		}
		if typ != extServerName {
			continue
		}
		names := cursor{b: data}
		list := cursor{b: names.bytes(int(names.u16()))}
		if names.err != nil {
			return "", ErrMalformed
		}
		for !list.empty() {
			nameType := list.u8()
			name := list.bytes(int(list.u16()))
			if list.err != nil {
				return "", ErrMalformed
			}
			if nameType == 0 {
				host, ok := cleanSNI(name)
				if !ok {
					return "", ErrNoSNI
				}
				return host, nil
			}
		}
		return "", ErrNoSNI
	}
	return "", ErrNoSNI
}

// cleanSNI validates a host_name: LDH labels, no IP literal, no trailing dot.
func cleanSNI(raw []byte) (string, bool) {
	if len(raw) == 0 || len(raw) > 253 || bytes.ContainsAny(raw, "\x00") {
		return "", false
	}
	host := strings.ToLower(string(raw))
	if net.ParseIP(host) != nil {
		return "", false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", false
			}
		}
	}
	return host, true
}

// cursor reads big-endian fields and records the first overrun in err.
type cursor struct {
	b   []byte
	err error
}

func (c *cursor) empty() bool { return len(c.b) == 0 }

func (c *cursor) take(n int) []byte {
	if c.err != nil || n < 0 || n > len(c.b) {
		c.err = ErrMalformed
		c.b = nil
		return nil
	}
	out := c.b[:n]
	c.b = c.b[n:]
	return out
}

func (c *cursor) skip(n int) { c.take(n) }

func (c *cursor) bytes(n int) []byte { return c.take(n) }

func (c *cursor) u8() byte {
	if b := c.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (c *cursor) u16() uint16 {
	if b := c.take(2); b != nil {
		return uint16(b[0])<<8 | uint16(b[1])
	}
	return 0
}
