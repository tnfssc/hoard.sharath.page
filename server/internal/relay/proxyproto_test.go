package relay

import (
	"bytes"
	"net"
	"testing"

	"hoard.sharath.page/server/internal/config"
)

func TestProxyHeaderRoundTrip(t *testing.T) {
	cases := []struct {
		name     string
		src, dst net.Addr
	}{
		{"ipv4", &net.TCPAddr{IP: net.IPv4(203, 0, 113, 7), Port: 51234}, &net.TCPAddr{IP: net.IPv4(198, 51, 100, 1), Port: 443}},
		{"ipv6", &net.TCPAddr{IP: net.ParseIP("2001:db8::7"), Port: 40000}, &net.TCPAddr{IP: net.ParseIP("2001:db8::1"), Port: 443}},
		{"ipv4-mapped source", &net.TCPAddr{IP: net.ParseIP("::ffff:192.0.2.9"), Port: 1}, &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 443}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := WriteProxyHeader(&buf, tc.src, tc.dst); err != nil {
				t.Fatal(err)
			}
			buf.WriteString("payload")
			got, err := ReadProxyHeader(&buf)
			if err != nil {
				t.Fatal(err)
			}
			ta := got.(*net.TCPAddr)
			want := tc.src.(*net.TCPAddr)
			if !ta.IP.Equal(want.IP) || ta.Port != want.Port {
				t.Fatalf("got %v, want %v", got, tc.src)
			}
			if buf.String() != "payload" {
				t.Fatalf("header read past its end: rest %q", buf.String())
			}
		})
	}
}

func TestProxyHeaderLocal(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteProxyHeader(&buf, &net.UnixAddr{Name: "x", Net: "unix"}, &net.TCPAddr{Port: 443}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadProxyHeader(&buf)
	if err != nil || got != nil {
		t.Fatalf("got %v, %v; want nil address for LOCAL", got, err)
	}
}

func TestProxyHeaderRejectsGarbage(t *testing.T) {
	good := func() []byte {
		var b bytes.Buffer
		_ = WriteProxyHeader(&b, &net.TCPAddr{IP: net.IPv4(1, 2, 3, 4), Port: 9}, &net.TCPAddr{IP: net.IPv4(5, 6, 7, 8), Port: 443})
		return b.Bytes()
	}
	cases := map[string][]byte{
		"plain text":  []byte("GET / HTTP/1.1\r\n\r\n"),
		"bad sig":     append(append([]byte{}, good()[:11]...), append([]byte{0}, good()[12:]...)...),
		"bad command": func() []byte { b := good(); b[12] = 0x2f; return b }(),
		"bad family":  func() []byte { b := good(); b[13] = 0x31; return b }(),
		"too long":    func() []byte { b := good(); b[14], b[15] = 0x10, 0x00; return b }(),
		"short ipv4":  func() []byte { b := good(); b[14], b[15] = 0, 4; return b[:20] }(),
		"truncated":   good()[:18],
	}
	for name, in := range cases {
		if _, err := ReadProxyHeader(bytes.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ReadProxyHeader(bytes.NewReader(good())); err != nil {
		t.Fatalf("control case failed: %v", err)
	}
}

func TestTokenAuthorization(t *testing.T) {
	g := newGrants([]config.RelayToken{
		{Token: "tok-one-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Suffixes: []string{"example.com"}},
		{Token: "tok-two-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Suffixes: []string{"other.dev", "x.example.com"}},
	})
	if got, ok := g.authorize("tok-two-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); !ok || len(got.suffixes) != 2 {
		t.Fatalf("valid token rejected: %+v %v", got, ok)
	}
	for _, bad := range []string{"", "tok-one", "tok-one-aaaaaaaaaaaaaaaaaaaaaaaaaaaaab", "tok-three-cccccccccccccccccccccccccccc"} {
		if _, ok := g.authorize(bad); ok {
			t.Errorf("token %q accepted", bad)
		}
	}
}

func TestSuffixMatching(t *testing.T) {
	cases := []struct {
		suffixes []string
		host     string
		want     int
	}{
		{[]string{"example.com"}, "example.com", len("example.com")},
		{[]string{"example.com"}, "app.example.com", len("example.com")},
		{[]string{"example.com"}, "deep.app.example.com", len("example.com")},
		{[]string{"example.com"}, "evilexample.com", -1},
		{[]string{"example.com"}, "example.com.evil.net", -1},
		{[]string{"example.com", "x.example.com"}, "a.x.example.com", len("x.example.com")},
		{nil, "example.com", -1},
	}
	for _, tc := range cases {
		if got := matchLen(tc.suffixes, tc.host); got != tc.want {
			t.Errorf("matchLen(%v, %q) = %d, want %d", tc.suffixes, tc.host, got, tc.want)
		}
	}
}

func TestRegistryRoutesAndReplaces(t *testing.T) {
	g := newGrants([]config.RelayToken{
		{Token: "tok-one-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Suffixes: []string{"example.com"}},
		{Token: "tok-two-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Suffixes: []string{"app.example.com"}},
	})
	reg := newRegistry()
	wide := &session{grant: g[0], max: 1}
	narrow := &session{grant: g[1], max: 1}
	if old := reg.put(wide); old != nil {
		t.Fatal("first put replaced something")
	}
	reg.put(narrow)
	if s := reg.route("www.example.com"); s != wide {
		t.Fatalf("www.example.com routed to %+v", s)
	}
	if s := reg.route("app.example.com"); s != narrow {
		t.Fatal("most specific suffix should win")
	}
	if s := reg.route("nope.test"); s != nil {
		t.Fatal("unknown host routed")
	}

	newer := &session{grant: g[0], max: 1}
	if old := reg.put(newer); old != wide {
		t.Fatal("same token must replace the old session")
	}
	reg.remove(wide) // stale session: must not evict its replacement
	if s := reg.route("www.example.com"); s != newer {
		t.Fatal("stale remove evicted the newer session")
	}
	if reg.count() != 2 {
		t.Fatalf("count = %d", reg.count())
	}
}

func TestSessionStreamLimit(t *testing.T) {
	s := &session{max: 2}
	if !s.acquire() || !s.acquire() {
		t.Fatal("slots under the cap refused")
	}
	if s.acquire() {
		t.Fatal("third slot granted over cap 2")
	}
	s.release()
	if !s.acquire() {
		t.Fatal("slot not returned")
	}
}
