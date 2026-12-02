package relay

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/config"
)

// pki is a throwaway CA that issues leaf certs for tests.
type pki struct {
	ca    *x509.Certificate
	caKey *ecdsa.PrivateKey
	roots *x509.CertPool
}

func newPKI(t *testing.T) *pki {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "relay test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return &pki{ca: ca, caKey: key, roots: roots}
}

// leaf issues a server cert for names (DNS) and 127.0.0.1.
func (p *pki) leaf(t *testing.T, names ...string) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: names[0]},
		DNSNames:     names,
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.ca, &key.PublicKey, p.caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const (
	tokOne = "tok-one-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tokTwo = "tok-two-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// rig is a relay on loopback with its control link TLS'd by a test cert.
type rig struct {
	t        *testing.T
	pki      *pki
	srv      *Server
	pubAddr  string
	ctlAddr  string
	cancel   context.CancelFunc
	maxConns int
}

type rigOpts struct {
	tokens      []config.RelayToken
	maxStreams  int
	idle, hello time.Duration
	helloMax    int
}

func newRig(t *testing.T, o rigOpts) *rig {
	t.Helper()
	p := newPKI(t)
	if o.tokens == nil {
		o.tokens = []config.RelayToken{
			{Token: tokOne, Suffixes: []string{"hoard.test"}},
			{Token: tokTwo, Suffixes: []string{"other.test"}},
		}
	}
	if o.maxStreams == 0 {
		o.maxStreams = 16
	}
	if o.idle == 0 {
		o.idle = 5 * time.Second
	}
	if o.hello == 0 {
		o.hello = 2 * time.Second
	}
	if o.helloMax == 0 {
		o.helloMax = 64 << 10
	}
	pub, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(Options{Tokens: o.tokens, MaxStreams: o.maxStreams, IdleTimeout: o.idle,
		HelloTimeout: o.hello, HelloMax: o.helloMax, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	ctlTLS := tls.NewListener(ctl, &tls.Config{Certificates: []tls.Certificate{p.leaf(t, "relay.test")}, MinVersion: tls.VersionTLS12})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = srv.Serve(ctx, pub, ctlTLS); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return &rig{t: t, pki: p, srv: srv, pubAddr: pub.Addr().String(), ctlAddr: ctl.Addr().String(), cancel: cancel}
}

// agent starts a home agent with token that serves handler over TLS for names.
func (r *rig) agent(token string, names []string, handler http.Handler) (*Agent, context.CancelFunc) {
	r.t.Helper()
	a, err := NewAgent(AgentOptions{URL: r.ctlAddr, Token: token, RootCAs: r.pki.roots,
		MinBackoff: 10 * time.Millisecond, MaxBackoff: 50 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		r.t.Fatal(err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{r.pki.leaf(r.t, names...)}}}
	ctx, cancel := context.WithCancel(context.Background())
	go a.Run(ctx)
	go srv.ServeTLS(a.Listener(), "", "")
	r.t.Cleanup(func() { cancel(); srv.Close() })
	return a, cancel
}

// client dials the relay's public port for host and returns an HTTP client
// that records its local address.
func (r *rig) client(host string) (*http.Client, *string) {
	local := new(string)
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, "tcp", r.pubAddr)
			if err == nil {
				*local = c.LocalAddr().String()
			}
			return c, err
		},
		TLSClientConfig:   &tls.Config{RootCAs: r.pki.roots, ServerName: host, MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}, local
}

func echoHandler(label string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Agent", label)
		io.WriteString(w, "hello "+label+" from "+r.RemoteAddr+" host "+r.Host+"\n")
	})
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestEndToEndTLSThroughRelay(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.agent(tokOne, []string{"hoard.test", "app.hoard.test"}, echoHandler("home"))
	waitFor(t, "agent connected", func() bool { return r.srv.Agents() == 1 })

	client, local := r.client("app.hoard.test")
	res, err := client.Get("https://app.hoard.test/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.Header.Get("X-Agent") != "home" {
		t.Fatalf("not served by home agent: %v", res.Header)
	}
	// The home server sees the real client address from the PROXY header,
	// not the relay's.
	want := *local
	if !strings.Contains(string(body), "from "+want) {
		t.Fatalf("client address not propagated: body %q, want %s", body, want)
	}
	if !strings.Contains(string(body), "host app.hoard.test") {
		t.Fatalf("host header: %q", body)
	}
}

func TestRoutingBySuffixAcrossAgents(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.agent(tokOne, []string{"hoard.test"}, echoHandler("one"))
	r.agent(tokTwo, []string{"other.test", "a.other.test"}, echoHandler("two"))
	waitFor(t, "both agents", func() bool { return r.srv.Agents() == 2 })

	for host, want := range map[string]string{"hoard.test": "one", "a.other.test": "two"} {
		client, _ := r.client(host)
		res, err := client.Get("https://" + host + "/")
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		res.Body.Close()
		if got := res.Header.Get("X-Agent"); got != want {
			t.Fatalf("%s served by %q, want %q", host, got, want)
		}
	}
}

func TestUnknownHostIsClosed(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.agent(tokOne, []string{"hoard.test"}, echoHandler("home"))
	waitFor(t, "agent connected", func() bool { return r.srv.Agents() == 1 })
	client, _ := r.client("evil.test")
	if _, err := client.Get("https://evil.test/"); err == nil {
		t.Fatal("unrouted host got a response")
	}
}

func TestBadTokenNeverRoutes(t *testing.T) {
	r := newRig(t, rigOpts{})
	a, _ := NewAgent(AgentOptions{URL: r.ctlAddr, Token: "tok-wrong-zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz",
		RootCAs: r.pki.roots, MinBackoff: 10 * time.Millisecond, MaxBackoff: 20 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.Run(ctx)
	time.Sleep(100 * time.Millisecond)
	if r.srv.Agents() != 0 {
		t.Fatal("unauthorized agent registered")
	}
}

func TestAgentReconnectsAfterRelayDropsLink(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.agent(tokOne, []string{"hoard.test"}, echoHandler("home"))
	waitFor(t, "agent connected", func() bool { return r.srv.Agents() == 1 })

	// Drop the control link from the relay side; the agent must come back as
	// a new session (the old one is no longer the route).
	old := r.srv.reg.route("hoard.test")
	old.mux.Close()
	waitFor(t, "agent reconnected", func() bool {
		s := r.srv.reg.route("hoard.test")
		return s != nil && s != old
	})

	client, _ := r.client("hoard.test")
	res, err := client.Get("https://hoard.test/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestNewerAgentReplacesOlderWithSameToken(t *testing.T) {
	r := newRig(t, rigOpts{})
	// Long backoff so the displaced agent doesn't immediately reconnect and
	// displace the new one in turn.
	first, err := NewAgent(AgentOptions{URL: r.ctlAddr, Token: tokOne, RootCAs: r.pki.roots,
		MinBackoff: time.Hour, MaxBackoff: time.Hour, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	go first.Run(ctx1)
	go (&http.Server{Handler: echoHandler("old"), TLSConfig: &tls.Config{Certificates: []tls.Certificate{r.pki.leaf(t, "hoard.test")}}}).ServeTLS(first.Listener(), "", "")
	waitFor(t, "first connected", func() bool { return r.srv.Agents() == 1 })

	r.agent(tokOne, []string{"hoard.test"}, echoHandler("new"))
	waitFor(t, "replacement", func() bool {
		client, _ := r.client("hoard.test")
		res, err := client.Get("https://hoard.test/")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.Header.Get("X-Agent") == "new"
	})
	if r.srv.Agents() != 1 {
		t.Fatalf("agents = %d, want 1 after replacement", r.srv.Agents())
	}
}

func TestStreamLimitRejectsExtraConnections(t *testing.T) {
	r := newRig(t, rigOpts{maxStreams: 1})
	r.agent(tokOne, []string{"hoard.test"}, echoHandler("home"))
	waitFor(t, "agent connected", func() bool { return r.srv.Agents() == 1 })

	// Occupy the single slot with a hello that never completes.
	hold, err := net.Dial("tcp", r.pubAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	if _, err := hold.Write(clientHello(t, "hoard.test")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "slot taken", func() bool {
		s := r.srv.reg.route("hoard.test")
		return s != nil && s.active.Load() == 1
	})

	extra, err := net.Dial("tcp", r.pubAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	_, _ = extra.Write(clientHello(t, "hoard.test"))
	_ = extra.SetReadDeadline(time.Now().Add(3 * time.Second))
	if n, err := extra.Read(make([]byte, 1)); err == nil || n > 0 {
		t.Fatalf("over-limit connection was served (n=%d err=%v)", n, err)
	}
}

func TestIdleConnectionIsClosed(t *testing.T) {
	r := newRig(t, rigOpts{idle: 300 * time.Millisecond})
	r.agent(tokOne, []string{"hoard.test"}, echoHandler("home"))
	waitFor(t, "agent connected", func() bool { return r.srv.Agents() == 1 })

	c, err := net.Dial("tcp", r.pubAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write(clientHello(t, "hoard.test")); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err = io.ReadAll(c) // the home TLS server waits for the rest of the handshake
	if time.Since(start) > 4*time.Second {
		t.Fatalf("idle connection kept for %s (err %v)", time.Since(start), err)
	}
}

func TestHelloTimeoutAndSizeCap(t *testing.T) {
	r := newRig(t, rigOpts{hello: 300 * time.Millisecond, helloMax: 200})
	r.agent(tokOne, []string{"hoard.test"}, echoHandler("home"))
	waitFor(t, "agent connected", func() bool { return r.srv.Agents() == 1 })

	// A partial hello that stalls must be dropped at the hello timeout.
	stall, _ := net.Dial("tcp", r.pubAddr)
	defer stall.Close()
	_, _ = stall.Write(clientHello(t, "hoard.test")[:20])
	_ = stall.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := stall.Read(make([]byte, 1)); err == nil {
		t.Fatal("stalled hello kept open")
	}

	// A hello over the cap is refused without opening a stream.
	big, _ := net.Dial("tcp", r.pubAddr)
	defer big.Close()
	_, _ = big.Write(clientHello(t, "hoard.test"))
	_ = big.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := big.Read(make([]byte, 1)); err == nil {
		t.Fatal("oversized hello was forwarded")
	}
}

func TestNonTLSAndNoSNIAreClosed(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.agent(tokOne, []string{"hoard.test"}, echoHandler("home"))
	waitFor(t, "agent connected", func() bool { return r.srv.Agents() == 1 })
	for name, payload := range map[string][]byte{
		"plain http": []byte("GET / HTTP/1.1\r\nHost: hoard.test\r\n\r\n"),
		"no sni":     clientHello(t, ""),
	} {
		c, err := net.Dial("tcp", r.pubAddr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write(payload)
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil {
			t.Errorf("%s: connection answered", name)
		}
		c.Close()
	}
}

// Tokens and a hello built by hand keep the test honest about relay token
// parsing too: a config with the same token twice is an error.
func TestRelayTokenParsing(t *testing.T) {
	toks, err := config.ParseRelayTokens(tokOne + "=Example.com,other.dev;" + tokTwo + "=x.test # comment\n")
	if err != nil || len(toks) != 2 || toks[0].Suffixes[0] != "example.com" {
		t.Fatalf("toks=%+v err=%v", toks, err)
	}
	if _, err := config.ParseRelayTokens(tokOne + "=a.test " + tokOne + "=b.test"); err == nil {
		t.Fatal("duplicate token accepted")
	}
}
