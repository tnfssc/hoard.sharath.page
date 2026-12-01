package egress

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"
)

// InternalHost is the reserved hostname routed to Proxy.Internal.
const InternalHost = "hoard.internal"

// Signer makes and checks per-app credentials. edge-runtime stamps a worker's
// context.projectRef into the User-Agent of every outbound request, after any
// user-supplied UA, including on CONNECT. The ref is "<appID>-<hmac>", so a
// function can neither forge another app's identity nor drop its own (the
// proxy refuses requests without one).
type Signer struct{ key []byte }

func NewSigner(key []byte) *Signer { return &Signer{key: key} }

func (s *Signer) sig(purpose, appID string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(purpose + "\x00" + appID))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// Ref returns the projectRef for an app: "<appID>-<24 hex>". edge-runtime
// only stamps refs of at most 64 characters from [A-Za-z0-9_-].
func (s *Signer) Ref(appID string) string { return appID + "-" + s.sig("ref", appID)[:24] }

// KVToken returns the KV credential for an app.
func (s *Signer) KVToken(appID string) string { return s.sig("kv", appID) }

// CheckKVToken verifies a KV credential in constant time.
func (s *Signer) CheckKVToken(appID, token string) bool {
	return hmac.Equal([]byte(token), []byte(s.KVToken(appID)))
}

// ConnectorsToken returns the credential a deployment's functions use for
// env.CONNECTORS: "<appID>.<deployID>.<hmac>". It names the deployment so the
// connector service applies that deployment's hoard.json bindings (and its
// deployer's owner connections), even while an older version still runs.
func (s *Signer) ConnectorsToken(appID, deployID string) string {
	return appID + "." + deployID + "." + s.sig("connectors", appID+"\x00"+deployID)
}

// CheckConnectorsToken verifies a ConnectorsToken in constant time.
func (s *Signer) CheckConnectorsToken(token string) (appID, deployID string, ok bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	if !hmac.Equal([]byte(parts[2]), []byte(s.sig("connectors", parts[0]+"\x00"+parts[1]))) {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// AppFromUA returns the app named by the last "ref=" in a User-Agent, if its
// signature verifies. The runtime appends its stamp after user text, so the
// last occurrence is the trustworthy one.
func (s *Signer) AppFromUA(ua string) (string, bool) {
	i := strings.LastIndex(ua, "ref=")
	if i < 0 {
		return "", false
	}
	ref := ua[i+len("ref="):]
	if j := strings.IndexAny(ref, ");, "); j >= 0 {
		ref = ref[:j]
	}
	k := strings.LastIndexByte(ref, '-')
	if k <= 0 {
		return "", false
	}
	app, sig := ref[:k], ref[k+1:]
	if !hmac.Equal([]byte(sig), []byte(s.sig("ref", app)[:24])) {
		return "", false
	}
	return app, true
}

// Proxy is an HTTP forward proxy (absolute-form requests and CONNECT).
type Proxy struct {
	Signer *Signer
	// Internal serves requests for InternalHost (plain http only).
	Internal http.Handler
	// OnUsage reports traffic per app: bytes moved in both directions and the
	// number of subrequests (one per HTTP request or CONNECT tunnel).
	OnUsage func(appID string, bytes, subrequests int64)
	// Allow decides whether an address may be dialed; nil means Allowed.
	Allow func(netip.Addr) bool
	// Resolver resolves hostnames; nil means net.DefaultResolver.
	Resolver *net.Resolver

	transport *http.Transport
}

// ErrBlocked is returned when a destination resolves to a forbidden address.
var ErrBlocked = errors.New("destination address not allowed")

func (p *Proxy) allow(ip netip.Addr) bool {
	if p.Allow != nil {
		return p.Allow(ip)
	}
	return Allowed(ip)
}

// dial resolves host itself and connects to the first address only if every
// resolved address is allowed, so DNS answers mixing public and private
// addresses (rebinding tricks) are refused outright.
func (p *Proxy) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		ips = []netip.Addr{ip}
	} else {
		r := p.Resolver
		if r == nil {
			r = net.DefaultResolver
		}
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		addrs, err := r.LookupNetIP(rctx, "ip", host)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", host, err)
		}
		ips = addrs
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("resolve %s: no addresses", host)
	}
	for _, ip := range ips {
		if !p.allow(ip) {
			return nil, fmt.Errorf("%w: %s resolves to %s", ErrBlocked, host, ip.Unmap())
		}
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	var lastErr error
	for _, ip := range ips {
		c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func (p *Proxy) usage(app string, bytes, n int64) {
	if p.OnUsage != nil && app != "" {
		p.OnUsage(app, bytes, n)
	}
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect && r.URL.Host == "" {
		http.Error(w, "hoard egress: not a proxy request", http.StatusBadRequest)
		return
	}
	host := strings.ToLower(r.URL.Hostname())
	if r.Method == http.MethodConnect {
		host = strings.ToLower(hostOnly(r.Host))
	}
	if host == InternalHost {
		if r.Method == http.MethodConnect || p.Internal == nil {
			http.Error(w, "hoard egress: internal host is plain http only", http.StatusBadRequest)
			return
		}
		r.Header.Del("Proxy-Authorization")
		r.Header.Del("Proxy-Connection")
		p.Internal.ServeHTTP(w, r)
		return
	}
	app, ok := p.Signer.AppFromUA(r.Header.Get("User-Agent"))
	if !ok {
		http.Error(w, "hoard egress: unattributed request", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodConnect {
		p.connect(w, r, app)
		return
	}
	p.forward(w, r, app)
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func (p *Proxy) blockedResponse(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrBlocked) {
		http.Error(w, "hoard egress: "+err.Error()+" (functions may only reach public internet addresses)", http.StatusForbidden)
		return
	}
	http.Error(w, "hoard egress: "+err.Error(), http.StatusBadGateway)
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request, app string) {
	if _, _, err := net.SplitHostPort(r.Host); err != nil {
		http.Error(w, "hoard egress: CONNECT needs host:port", http.StatusBadRequest)
		return
	}
	upstream, err := p.dial(r.Context(), "tcp", r.Host)
	if err != nil {
		p.usage(app, 0, 1)
		p.blockedResponse(w, err)
		return
	}
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	if _, err := brw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err == nil {
		err = brw.Flush()
	}
	if err != nil {
		conn.Close()
		upstream.Close()
		return
	}
	var n atomic.Int64
	done := make(chan struct{}, 2)
	pipe := func(dst io.Writer, src io.Reader) {
		c, _ := io.Copy(dst, src)
		n.Add(c)
		done <- struct{}{}
	}
	// Bytes the client already sent past the CONNECT headers sit in brw.
	go pipe(upstream, brw.Reader)
	go pipe(conn, upstream)
	<-done
	conn.Close()
	upstream.Close()
	<-done
	p.usage(app, n.Load(), 1)
}

var hopHeaders = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func (p *Proxy) roundTripper() *http.Transport {
	if p.transport == nil {
		p.transport = &http.Transport{
			Proxy:                 nil,
			DialContext:           p.dial,
			DisableCompression:    true,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       30 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
		}
	}
	return p.transport
}

// Init prepares the shared transport; call once before serving.
func (p *Proxy) Init() { p.roundTripper() }

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, app string) {
	if r.URL.Scheme != "http" {
		http.Error(w, "hoard egress: only http:// may be proxied without CONNECT", http.StatusBadRequest)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	var sent countingReader
	if r.Body != nil && r.Body != http.NoBody {
		sent.r = r.Body
		out.Body = io.NopCloser(&sent)
	}
	res, err := p.transport.RoundTrip(out)
	if err != nil {
		p.usage(app, sent.n, 1)
		p.blockedResponse(w, err)
		return
	}
	defer res.Body.Close()
	for _, h := range hopHeaders {
		res.Header.Del(h)
	}
	for k, vs := range res.Header {
		w.Header()[k] = vs
	}
	w.WriteHeader(res.StatusCode)
	got, _ := io.Copy(w, res.Body)
	p.usage(app, sent.n+got, 1)
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.n += int64(n)
	return n, err
}

// Serve runs the proxy on ln until it is closed.
func (p *Proxy) Serve(ln net.Listener) error {
	p.Init()
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second,
		ErrorLog: slogErrorLog()}
	return srv.Serve(ln)
}

func slogErrorLog() *log.Logger {
	return slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug)
}
