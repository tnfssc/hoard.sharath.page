package relay

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
)

const (
	defaultMinBackoff = time.Second
	defaultMaxBackoff = time.Minute
	agentDialTimeout  = 15 * time.Second
	proxyReadTimeout  = 10 * time.Second
)

// AgentOptions configure the home side of the relay link.
type AgentOptions struct {
	// URL is the relay's control address, host:port. Its host is the TLS
	// server name, so the relay's control cert must cover it.
	URL   string
	Token string
	// RootCAs trusts the relay's control cert; nil uses system roots.
	RootCAs *x509.CertPool
	// MinBackoff and MaxBackoff bound reconnect delays. Zero: 1s and 1m.
	MinBackoff, MaxBackoff time.Duration
	Log                    *slog.Logger
}

// Agent keeps a control link to a relay and turns the streams it opens into
// connections for Listener. The listener survives reconnects, so the TLS
// server on top of it never has to restart.
type Agent struct {
	opts       AgentOptions
	serverName string
	conns      chan net.Conn
	closed     chan struct{}
	closeOnce  sync.Once
	log        *slog.Logger
}

// NewAgent validates opts and returns an agent. Call Run to connect.
func NewAgent(opts AgentOptions) (*Agent, error) {
	host, _, err := net.SplitHostPort(opts.URL)
	if err != nil || host == "" {
		return nil, fmt.Errorf("relay URL must be host:port, got %q", opts.URL)
	}
	if opts.Token == "" {
		return nil, errors.New("relay token is required")
	}
	if opts.MinBackoff <= 0 {
		opts.MinBackoff = defaultMinBackoff
	}
	if opts.MaxBackoff <= 0 {
		opts.MaxBackoff = defaultMaxBackoff
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	return &Agent{
		opts:       opts,
		serverName: host,
		conns:      make(chan net.Conn),
		closed:     make(chan struct{}),
		log:        opts.Log.With("relay", opts.URL),
	}, nil
}

// Listener returns the connections the relay forwards, with the client's
// real address as RemoteAddr. Only relay streams carry that address.
func (a *Agent) Listener() net.Listener { return agentListener{a} }

// Run connects, serves, and reconnects with jittered exponential backoff
// until ctx ends. Then it closes the listener.
func (a *Agent) Run(ctx context.Context) {
	defer a.Close()
	backoff := a.opts.MinBackoff
	for {
		up, err := a.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if up {
			backoff = a.opts.MinBackoff
		}
		wait := backoff/2 + rand.N(backoff/2+1)
		a.log.Warn("relay link down, retrying", "err", err, "in", wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		backoff = min(backoff*2, a.opts.MaxBackoff)
	}
}

// Close stops accepting and makes Accept return net.ErrClosed.
func (a *Agent) Close() error {
	a.closeOnce.Do(func() { close(a.closed) })
	return nil
}

// session runs one control link. up reports whether the handshake succeeded.
func (a *Agent) session(ctx context.Context) (up bool, err error) {
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: agentDialTimeout},
		Config:    &tls.Config{ServerName: a.serverName, RootCAs: a.opts.RootCAs, MinVersion: tls.VersionTLS12},
	}
	c, err := d.DialContext(ctx, "tcp", a.opts.URL)
	if err != nil {
		return false, err
	}
	_ = c.SetDeadline(time.Now().Add(controlHandshakeTimeout))
	if _, err := io.WriteString(c, helloPrefix+a.opts.Token+"\n"); err != nil {
		c.Close()
		return false, err
	}
	reply, err := readLine(c, 512)
	if err != nil {
		c.Close()
		return false, err
	}
	if reply != "ok" {
		c.Close()
		return false, fmt.Errorf("relay refused the link: %s", reply)
	}
	_ = c.SetDeadline(time.Time{})
	mux, err := yamux.Client(c, yamuxConfig())
	if err != nil {
		c.Close()
		return false, err
	}
	defer mux.Close()
	stop := context.AfterFunc(ctx, func() { mux.Close() })
	defer stop()
	a.log.Info("connected to relay")
	for {
		st, err := mux.AcceptStream()
		if err != nil {
			return true, err
		}
		go a.accept(st)
	}
}

// accept reads the PROXY header from a relay stream and hands the connection
// to the listener. Streams that fail the header are closed.
func (a *Agent) accept(st *yamux.Stream) {
	_ = st.SetReadDeadline(time.Now().Add(proxyReadTimeout))
	src, err := ReadProxyHeader(st)
	if err != nil {
		a.log.Debug("bad stream header", "err", err)
		st.Close()
		return
	}
	_ = st.SetReadDeadline(time.Time{})
	if src == nil {
		src = st.RemoteAddr()
	}
	conn := &relayedConn{Stream: st, remote: src}
	select {
	case a.conns <- conn:
	case <-a.closed:
		st.Close()
	}
}

// relayedConn is a yamux stream whose RemoteAddr is the client's address.
type relayedConn struct {
	*yamux.Stream
	remote net.Addr
}

func (c *relayedConn) RemoteAddr() net.Addr { return c.remote }

type agentListener struct{ a *Agent }

func (l agentListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.a.conns:
		return c, nil
	case <-l.a.closed:
		return nil, net.ErrClosed
	}
}

func (l agentListener) Close() error { return l.a.Close() }

func (l agentListener) Addr() net.Addr { return relayAddr{l.a.opts.URL} }

type relayAddr struct{ s string }

func (relayAddr) Network() string  { return "tcp" }
func (a relayAddr) String() string { return a.s }
