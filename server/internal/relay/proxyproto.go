package relay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
)

// PROXY protocol v2 (https://www.haproxy.org/download/2.5/doc/proxy-protocol.txt),
// used on relay streams only. The relay writes the client's address; the home
// agent reads it and trusts it, because nothing else can write to that stream.

var proxySig = []byte{0x0D, 0x0A, 0x0D, 0x0A, 0x00, 0x0D, 0x0A, 0x51, 0x55, 0x49, 0x54, 0x0A}

const (
	proxyCmdLocal = 0x20
	proxyCmdProxy = 0x21
	proxyFamTCP4  = 0x11
	proxyFamTCP6  = 0x21
	// proxyMaxLen bounds the address block we accept (TLVs included).
	proxyMaxLen = 512
)

// ErrBadProxyHeader is returned for anything that is not a PROXY v2 header.
var ErrBadProxyHeader = errors.New("bad PROXY protocol header")

// WriteProxyHeader writes a PROXY v2 header carrying the TCP endpoints src
// (the client) and dst (the relay's listening address). If either is not a
// TCP address, it writes a LOCAL header with no addresses.
func WriteProxyHeader(w io.Writer, src, dst net.Addr) error {
	s, sok := tcpAddrPort(src)
	d, dok := tcpAddrPort(dst)
	var buf bytes.Buffer
	buf.Write(proxySig)
	if !sok || !dok || s.Addr().Is4() != d.Addr().Is4() {
		buf.WriteByte(proxyCmdLocal)
		buf.WriteByte(0)
		buf.Write([]byte{0, 0})
		_, err := w.Write(buf.Bytes())
		return err
	}
	if s.Addr().Is4() {
		buf.WriteByte(proxyCmdProxy)
		buf.WriteByte(proxyFamTCP4)
		buf.Write([]byte{0, 12})
		a, b := s.Addr().As4(), d.Addr().As4()
		buf.Write(a[:])
		buf.Write(b[:])
	} else {
		buf.WriteByte(proxyCmdProxy)
		buf.WriteByte(proxyFamTCP6)
		buf.Write([]byte{0, 36})
		a, b := s.Addr().As16(), d.Addr().As16()
		buf.Write(a[:])
		buf.Write(b[:])
	}
	var ports [4]byte
	binary.BigEndian.PutUint16(ports[0:2], s.Port())
	binary.BigEndian.PutUint16(ports[2:4], d.Port())
	buf.Write(ports[:])
	_, err := w.Write(buf.Bytes())
	return err
}

// ReadProxyHeader consumes one PROXY v2 header from r and returns the client
// address it carries, or nil for a LOCAL header. It reads exactly the header
// and nothing after it.
func ReadProxyHeader(r io.Reader) (net.Addr, error) {
	var hdr [16]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	if !bytes.Equal(hdr[:12], proxySig) {
		return nil, ErrBadProxyHeader
	}
	cmd, fam := hdr[12], hdr[13]
	n := int(binary.BigEndian.Uint16(hdr[14:16]))
	if n > proxyMaxLen {
		return nil, ErrBadProxyHeader
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	if cmd != proxyCmdProxy && cmd != proxyCmdLocal {
		return nil, ErrBadProxyHeader
	}
	if cmd == proxyCmdLocal {
		return nil, nil
	}
	switch fam {
	case proxyFamTCP4:
		if n < 12 {
			return nil, ErrBadProxyHeader
		}
		ip := netip.AddrFrom4([4]byte(body[0:4]))
		return net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, binary.BigEndian.Uint16(body[8:10]))), nil
	case proxyFamTCP6:
		if n < 36 {
			return nil, ErrBadProxyHeader
		}
		ip := netip.AddrFrom16([16]byte(body[0:16]))
		return net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, binary.BigEndian.Uint16(body[32:34]))), nil
	case 0x00:
		return nil, nil
	}
	return nil, fmt.Errorf("%w: unsupported family 0x%02x", ErrBadProxyHeader, fam)
}

func tcpAddrPort(a net.Addr) (netip.AddrPort, bool) {
	ta, ok := a.(*net.TCPAddr)
	if !ok || ta == nil {
		return netip.AddrPort{}, false
	}
	ip, ok := netip.AddrFromSlice(ta.IP)
	if !ok {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(ip.Unmap(), uint16(ta.Port)), true
}
