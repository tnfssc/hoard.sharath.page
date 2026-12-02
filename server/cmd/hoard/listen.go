package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/gateway"
	"hoard.sharath.page/server/internal/relay"
	"hoard.sharath.page/server/internal/tlsserve"
)

// relayRoots loads the PEM bundle trusted for the relay's control cert.
// Empty path: nil, which means system roots.
func relayRoots(path string) (*x509.CertPool, error) {
	if path == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("RELAY_CA_FILE: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("RELAY_CA_FILE %s holds no certificates", path)
	}
	return pool, nil
}

// errNotServed is what TLS issuance answers for names hoard doesn't serve.
var errNotServed = errors.New("hoard does not serve this hostname")

// transport is the set of listeners run() serves on.
type transport struct {
	// serve blocks until its listener stops; each one returns when srv shuts down.
	serve []func() error
	// addr is the address reported as ready (the one clients connect to).
	addr string
	// agent connects this hoard to a relay (RELAY_URL), nil when not relayed.
	agent *relay.Agent
}

// openTransport listens according to TLS_MODE. off: plain HTTP on ADDR, as
// before. acme: HTTPS on HTTPS_ADDR with on-demand certificates, optionally
// also reached through a relay, and HTTP_ADDR for HTTP-01 and redirects.
func openTransport(cfg config.Config, srv *http.Server, gw *gateway.Gateway, health http.HandlerFunc) (*transport, error) {
	if !cfg.TLS.ACME() {
		ln, err := net.Listen("tcp", cfg.Addr)
		if err != nil {
			return nil, err
		}
		return &transport{serve: []func() error{func() error { return srv.Serve(ln) }}, addr: ln.Addr().String()}, nil
	}

	mgr, err := tlsserve.New(tlsserve.Options{
		Email:        cfg.TLS.ACMEEmail,
		DirectoryURL: cfg.TLS.ACMEDirectory,
		CertDir:      cfg.TLS.CertDir,
		HostPolicy: func(ctx context.Context, host string) error {
			ok, err := gw.ServesHost(ctx, host)
			if err != nil {
				return err
			}
			if !ok {
				return errNotServed
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	srv.TLSConfig = mgr.TLSConfig()
	t := &transport{}
	if cfg.TLS.HTTPSAddr != "" {
		ln, err := net.Listen("tcp", cfg.TLS.HTTPSAddr)
		if err != nil {
			return nil, err
		}
		t.addr = ln.Addr().String()
		t.serve = append(t.serve, func() error { return srv.ServeTLS(ln, "", "") })
	}
	if cfg.TLS.Relay() {
		roots, err := relayRoots(cfg.TLS.RelayCAFile)
		if err != nil {
			return nil, err
		}
		agent, err := relay.NewAgent(relay.AgentOptions{URL: cfg.TLS.RelayURL, Token: cfg.TLS.RelayToken, RootCAs: roots})
		if err != nil {
			return nil, err
		}
		t.agent = agent
		t.serve = append(t.serve, func() error { return srv.ServeTLS(agent.Listener(), "", "") })
		if t.addr == "" {
			t.addr = cfg.TLS.RelayURL
		}
	}
	if cfg.TLS.HTTPAddr != "" {
		ln, err := net.Listen("tcp", cfg.TLS.HTTPAddr)
		if err != nil {
			return nil, err
		}
		plain := &http.Server{Handler: plainHandler(mgr, health), ReadHeaderTimeout: 10 * time.Second}
		srv.RegisterOnShutdown(func() { plain.Close() })
		t.serve = append(t.serve, func() error { return plain.Serve(ln) })
	}
	return t, nil
}

// plainHandler answers ACME HTTP-01 and health checks on the port-80 listener;
// everything else is redirected to https.
func plainHandler(mgr *autocert.Manager, health http.HandlerFunc) http.Handler {
	redirect := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health)
	mux.HandleFunc("GET /_hoard/healthz", health)
	mux.Handle("/", mgr.HTTPHandler(redirect))
	return mux
}
