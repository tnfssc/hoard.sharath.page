package relay

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"testing"
)

// captureConn records what a TLS client writes, so tests get real ClientHellos.
type captureConn struct {
	net.Conn
	buf bytes.Buffer
}

func (c *captureConn) Write(b []byte) (int, error) { return c.buf.Write(b) }
func (c *captureConn) Read([]byte) (int, error)    { return 0, io.EOF }

// clientHello returns the ClientHello record(s) Go's TLS client sends for sni.
// An empty sni yields a hello without server_name.
func clientHello(t *testing.T, sni string) []byte {
	t.Helper()
	c := &captureConn{}
	// InsecureSkipVerify lets the client send a hello without a server_name.
	cl := tls.Client(c, &tls.Config{ServerName: sni, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
	_ = cl.Handshake() // fails on the read that follows the hello; the hello is captured
	if c.buf.Len() == 0 {
		t.Fatal("no ClientHello captured")
	}
	return c.buf.Bytes()
}

func TestReadClientHelloSNI(t *testing.T) {
	hello := clientHello(t, "App.Example.com")
	// Trailing bytes after the hello must not be consumed.
	in := append(append([]byte{}, hello...), []byte("NEXT-BYTES")...)
	r := bytes.NewReader(in)
	raw, sni, err := ReadClientHello(r, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	if sni != "app.example.com" {
		t.Fatalf("sni = %q", sni)
	}
	if !bytes.Equal(raw, hello) {
		t.Fatalf("raw bytes differ from the hello (%d vs %d)", len(raw), len(hello))
	}
	rest, _ := io.ReadAll(r)
	if string(rest) != "NEXT-BYTES" {
		t.Fatalf("read past the ClientHello: rest = %q", rest)
	}
}

func TestReadClientHelloNoSNI(t *testing.T) {
	_, _, err := ReadClientHello(bytes.NewReader(clientHello(t, "")), 64<<10)
	if !errors.Is(err, ErrNoSNI) {
		t.Fatalf("err = %v, want ErrNoSNI", err)
	}
}

func TestReadClientHelloFragmentedRecords(t *testing.T) {
	hello := clientHello(t, "fragmented.example.com")
	// Split the single handshake record into two records of the same type.
	body := hello[5:]
	cut := len(body) / 2
	var split []byte
	for _, part := range [][]byte{body[:cut], body[cut:]} {
		split = append(split, 22, 3, 1, byte(len(part)>>8), byte(len(part)))
		split = append(split, part...)
	}
	_, sni, err := ReadClientHello(bytes.NewReader(split), 64<<10)
	if err != nil || sni != "fragmented.example.com" {
		t.Fatalf("sni=%q err=%v", sni, err)
	}
}

func TestReadClientHelloMalformed(t *testing.T) {
	valid := clientHello(t, "example.com")
	mutate := func(f func([]byte) []byte) []byte {
		return f(append([]byte{}, valid...))
	}
	cases := []struct {
		name string
		in   []byte
		max  int
		want error // nil: any error is fine
	}{
		{"empty", nil, 1 << 16, nil},
		{"plain http", []byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"), 1 << 16, ErrNotHandshake},
		{"alert record", []byte{21, 3, 3, 0, 2, 2, 40}, 1 << 16, ErrNotHandshake},
		{"ssl3 version", mutate(func(b []byte) []byte { b[1] = 2; return b }), 1 << 16, ErrNotHandshake},
		{"zero-length record", []byte{22, 3, 1, 0, 0}, 1 << 16, ErrMalformed},
		{"oversized record", []byte{22, 3, 1, 0x40, 0x01}, 1 << 16, ErrMalformed},
		{"over the cap", valid, 40, ErrTooLarge},
		{"not a ClientHello", mutate(func(b []byte) []byte { b[5] = 2; return b }), 1 << 16, ErrMalformed},
		{"handshake length under 2", []byte{22, 3, 1, 0, 5, 1, 0, 0, 1, 0}, 1 << 16, ErrMalformed},
		{"truncated record", valid[:len(valid)-7], 1 << 16, nil},
		{"truncated header", valid[:3], 1 << 16, nil},
		{"hello body cut short", mutate(func(b []byte) []byte {
			// Claim a session id longer than the body.
			b[5+4+2+32] = 0xff
			return b
		}), 1 << 16, ErrMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, sni, err := ReadClientHello(bytes.NewReader(tc.in), tc.max)
			if err == nil {
				t.Fatalf("accepted %q", sni)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestParseSNIRejectsBadNames(t *testing.T) {
	// Build a hello per name by hand so the name bytes are arbitrary.
	for _, name := range []string{"", "192.0.2.1", "::1", "a..b", "-a.example", "a_b.example", "ex ample.com", "a.example.", string(bytes.Repeat([]byte("a"), 64)) + ".com"} {
		hello := clientHelloWithRawSNI([]byte(name))
		_, sni, err := ReadClientHello(bytes.NewReader(hello), 1<<16)
		if err == nil {
			t.Errorf("name %q accepted as %q", name, sni)
		}
	}
}

// clientHelloWithRawSNI builds a minimal ClientHello whose server_name holds name verbatim.
func clientHelloWithRawSNI(name []byte) []byte {
	var body []byte
	body = append(body, 3, 3)
	body = append(body, make([]byte, 32)...)
	body = append(body, 0)                // session id
	body = append(body, 0, 2, 0x13, 0x01) // one cipher suite
	body = append(body, 1, 0)             // compression
	var sn []byte
	sn = append(sn, 0, byte(len(name)+3)) // list length
	sn = append(sn, 0, byte(len(name)>>8), byte(len(name)))
	sn = append(sn, name...)
	ext := []byte{0, 0, byte(len(sn) >> 8), byte(len(sn))}
	ext = append(ext, sn...)
	body = append(body, byte(len(ext)>>8), byte(len(ext)))
	body = append(body, ext...)
	hs := []byte{1, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	hs = append(hs, body...)
	rec := []byte{22, 3, 1, byte(len(hs) >> 8), byte(len(hs))}
	return append(rec, hs...)
}

func TestParseClientHelloHandshakeBytes(t *testing.T) {
	hello := clientHello(t, "direct.example.com")
	got, err := ParseClientHello(hello[5:])
	if err != nil || got != "direct.example.com" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := ParseClientHello(hello[5:9]); err == nil {
		t.Fatal("truncated handshake accepted")
	}
}

// Random corruption of a real hello must never panic and never yield a name
// that fails validation.
func TestReadClientHelloCorruptionNeverPanics(t *testing.T) {
	valid := clientHello(t, "fuzz.example.com")
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 5000; i++ {
		b := append([]byte{}, valid...)
		for j := 0; j < 1+rng.IntN(4); j++ {
			b[rng.IntN(len(b))] = byte(rng.IntN(256))
		}
		if i%7 == 0 {
			b = b[:rng.IntN(len(b))]
		}
		_, sni, err := ReadClientHello(bytes.NewReader(b), 1<<16)
		if err == nil {
			if _, ok := cleanSNI([]byte(sni)); !ok {
				t.Fatalf("iteration %d accepted invalid name %q", i, sni)
			}
		}
	}
}
