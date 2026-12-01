package egress

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAllowed(t *testing.T) {
	cases := map[string]bool{
		"1.1.1.1":              true,
		"93.184.215.14":        true,
		"2606:4700:4700::1111": true,
		"127.0.0.1":            false,
		"127.8.9.10":           false,
		"10.1.2.3":             false,
		"172.16.0.1":           false,
		"192.168.1.1":          false,
		"169.254.169.254":      false, // cloud metadata
		"100.64.0.1":           false, // CGNAT
		"0.0.0.0":              false,
		"255.255.255.255":      false,
		"224.0.0.1":            false,
		"198.18.0.1":           false,
		"::1":                  false,
		"::":                   false,
		"::ffff:127.0.0.1":     false, // IPv4-mapped loopback
		"::ffff:10.0.0.1":      false,
		"::ffff:8.8.8.8":       true,
		"fd00:ec2::254":        false, // AWS IPv6 metadata (ULA)
		"fc00::1":              false,
		"fe80::1":              false,
		"64:ff9b::7f00:1":      false, // NAT64 of 127.0.0.1
		"2002:7f00:1::":        false, // 6to4 of 127.0.0.1
		"2001:0:4136:e378::":   false, // Teredo
		"ff02::1":              false,
	}
	for s, want := range cases {
		if got := Allowed(netip.MustParseAddr(s)); got != want {
			t.Errorf("Allowed(%s) = %v, want %v", s, got, want)
		}
	}
}

func TestSignerRefs(t *testing.T) {
	s := NewSigner([]byte("k"))
	ref := s.Ref("app_0123456789abcdef0123456789abcdef")
	if len(ref) > 64 || strings.ContainsAny(ref, ".;) ") {
		t.Fatalf("ref %q is not a valid edge-runtime projectRef", ref)
	}
	ua := "Deno/2.1.4 (variant; SupabaseEdgeRuntime/1.80.0; ref=" + ref + ")"
	if app, ok := s.AppFromUA(ua); !ok || app != "app_0123456789abcdef0123456789abcdef" {
		t.Fatalf("AppFromUA = %q %v", app, ok)
	}
	// A user-chosen UA naming another app comes first; the runtime stamp wins.
	victim := NewSigner([]byte("k")).Ref("app_victim")
	spoof := "x (variant; ref=" + victim + ") (variant; SupabaseEdgeRuntime/1.80.0; ref=" + s.Ref("app_me") + ")"
	if app, _ := s.AppFromUA(spoof); app != "app_me" {
		t.Fatalf("spoofed UA attributed to %q", app)
	}
	for _, bad := range []string{"", "curl/8", "ref=app_x-deadbeef", "ref=" + NewSigner([]byte("other")).Ref("app_x")} {
		if _, ok := s.AppFromUA(bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
	if !s.CheckKVToken("a", s.KVToken("a")) || s.CheckKVToken("b", s.KVToken("a")) {
		t.Fatal("kv token check")
	}
}

type usage struct {
	mu          sync.Mutex
	bytes, reqs int64
	app         string
}

func (u *usage) add(app string, b, n int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.app, u.bytes, u.reqs = app, u.bytes+b, u.reqs+n
}

func newProxy(t *testing.T, allowLoopback bool) (*Proxy, *usage, string, *Signer) {
	t.Helper()
	s := NewSigner([]byte("key"))
	u := &usage{}
	p := &Proxy{Signer: s, OnUsage: u.add,
		Internal: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "internal "+r.URL.Path) })}
	if allowLoopback {
		p.Allow = func(ip netip.Addr) bool { return ip.Unmap().IsLoopback() }
	}
	p.Init()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return p, u, srv.URL, s
}

func client(proxyURL, ua string) *http.Client {
	pu, _ := url.Parse(proxyURL)
	return &http.Client{Transport: &http.Transport{
		Proxy:              http.ProxyURL(pu),
		ProxyConnectHeader: http.Header{"User-Agent": {ua}},
	}}
}

func TestConnectorsToken(t *testing.T) {
	s := NewSigner([]byte("k"))
	tok := s.ConnectorsToken("app_1", "dep_1")
	if app, dep, ok := s.CheckConnectorsToken(tok); !ok || app != "app_1" || dep != "dep_1" {
		t.Fatalf("round trip: %q %q %v", app, dep, ok)
	}
	sig := tok[strings.LastIndexByte(tok, '.')+1:]
	for _, bad := range []string{"", "app_1.dep_1", "app_1.dep_2." + sig, "app_2.dep_1." + sig, tok + "x",
		NewSigner([]byte("other")).ConnectorsToken("app_1", "dep_1"), "app_1.dep_1." + s.KVToken("app_1")} {
		if _, _, ok := s.CheckConnectorsToken(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestProxyForwardsAndCounts(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "hello from origin")
	}))
	defer origin.Close()
	_, u, purl, s := newProxy(t, true)
	ua := "Deno (ref=" + s.Ref("app_1") + ")"
	req, _ := http.NewRequest("GET", origin.URL+"/x", nil)
	req.Header.Set("User-Agent", ua)
	res, err := client(purl, ua).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "hello from origin" {
		t.Fatalf("body %q", b)
	}
	if u.app != "app_1" || u.reqs != 1 || u.bytes != int64(len(b)) {
		t.Fatalf("usage %+v", u)
	}
}

func TestProxyBlocksPrivateAndUnattributed(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "secret") }))
	defer origin.Close()
	_, u, purl, s := newProxy(t, false)
	ua := "Deno (ref=" + s.Ref("app_1") + ")"

	req, _ := http.NewRequest("GET", origin.URL, nil)
	req.Header.Set("User-Agent", ua)
	res, err := client(purl, ua).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden || strings.Contains(string(b), "secret") {
		t.Fatalf("loopback not blocked: %d %s", res.StatusCode, b)
	}
	if u.reqs != 1 {
		t.Fatalf("blocked attempt not counted: %+v", u)
	}

	// Hostname resolving to loopback.
	host := strings.Replace(origin.URL, "127.0.0.1", "localhost", 1)
	req, _ = http.NewRequest("GET", host, nil)
	req.Header.Set("User-Agent", ua)
	res, err = client(purl, ua).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("localhost not blocked: %d", res.StatusCode)
	}

	// CONNECT to a private address.
	conn, err := net.Dial("tcp", strings.TrimPrefix(purl, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "CONNECT 10.0.0.1:443 HTTP/1.1\r\nHost: 10.0.0.1:443\r\nUser-Agent: "+ua+"\r\n\r\n")
	res, err = http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("CONNECT to private: %d", res.StatusCode)
	}

	// No ref, no egress.
	req, _ = http.NewRequest("GET", "http://example.com/", nil)
	res, err = client(purl, "curl/8").Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("unattributed: %d", res.StatusCode)
	}
}

func TestProxyConnectTunnel(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "tls ok") }))
	defer origin.Close()
	_, u, purl, s := newProxy(t, true)
	ua := "Deno (ref=" + s.Ref("app_2") + ")"
	c := origin.Client()
	tr := c.Transport.(*http.Transport)
	pu, _ := url.Parse(purl)
	tr.Proxy = http.ProxyURL(pu)
	tr.ProxyConnectHeader = http.Header{"User-Agent": {ua}}
	res, err := c.Get(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	tr.CloseIdleConnections()
	if string(b) != "tls ok" {
		t.Fatalf("body %q", b)
	}
	for i := 0; i < 100; i++ { // the tunnel reports usage when it closes
		u.mu.Lock()
		done := u.reqs == 1
		u.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.app != "app_2" || u.reqs != 1 || u.bytes == 0 {
		t.Fatalf("usage %+v", u)
	}
}

func TestProxyInternalHost(t *testing.T) {
	_, _, purl, _ := newProxy(t, false)
	res, err := client(purl, "anything").Get("http://hoard.internal/kv/app/get")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "internal /kv/app/get" {
		t.Fatalf("internal: %q", b)
	}
}
