package relay

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/tlsserve"
)

// Run is `hoard relay`: it listens on RELAY_LISTEN for public TLS, on
// RELAY_CONTROL_LISTEN for home agents (TLS, cert for RELAY_HOSTNAME from ACME
// or from RELAY_TLS_CERT/KEY), and optionally on RELAY_HTTP_LISTEN for
// redirects and HTTP-01. It returns when ctx ends.
func Run(ctx context.Context, cfg config.Relay, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	var controlTLS *tls.Config
	var plain http.Handler
	if cfg.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return err
		}
		controlTLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		plain = http.HandlerFunc(redirectHTTPS)
	} else {
		m, err := tlsserve.New(tlsserve.Options{
			Email:        cfg.ACMEEmail,
			DirectoryURL: cfg.ACMEDirectory,
			CertDir:      cfg.CertDir,
			HostPolicy: func(_ context.Context, host string) error {
				if host != cfg.Hostname {
					return errors.New("relay serves only " + cfg.Hostname)
				}
				return nil
			},
		})
		if err != nil {
			return err
		}
		controlTLS = m.TLSConfig()
		plain = m.HTTPHandler(http.HandlerFunc(redirectHTTPS))
	}

	public, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	control, err := net.Listen("tcp", cfg.ControlListen)
	if err != nil {
		public.Close()
		return err
	}
	var httpSrv *http.Server
	if cfg.HTTPListen != "" {
		hl, err := net.Listen("tcp", cfg.HTTPListen)
		if err != nil {
			public.Close()
			control.Close()
			return err
		}
		httpSrv = &http.Server{Handler: plain, ReadHeaderTimeout: 10 * time.Second}
		go httpSrv.Serve(hl)
	}

	srv := NewServer(Options{
		Tokens:       cfg.Tokens,
		MaxStreams:   cfg.MaxStreams,
		IdleTimeout:  cfg.IdleTimeout,
		HelloTimeout: cfg.HelloTimeout,
		HelloMax:     cfg.HelloMax,
		Log:          log,
	})
	log.Info("relay listening", "public", public.Addr().String(), "control", control.Addr().String(),
		"tokens", len(cfg.Tokens))
	err = srv.Serve(ctx, public, tls.NewListener(control, controlTLS))
	if httpSrv != nil {
		httpSrv.Close()
	}
	return err
}

// redirectHTTPS sends plain HTTP to the same host and path over https.
func redirectHTTPS(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
}
