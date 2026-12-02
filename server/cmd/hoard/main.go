// Command hoard is the self-hostable platform: core API, auth, orgs, quotas,
// and the embedded console/admin panels, in one binary.
//
//	hoard              serve (default)
//	hoard healthcheck  exit 0 if the local server answers /healthz (for Docker)
//	hoard version
//	hoard login|deploy|apps|...  client commands (hoard help; internal/cli)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/dataplane"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/relay"
	"hoard.sharath.page/server/internal/store"
	"hoard.sharath.page/server/internal/sysapps"
)

// version is set with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "healthcheck":
		err = healthcheck()
	case "relay":
		err = relayCmd()
	case "version", "--version", "-v":
		fmt.Println(version)
	default:
		if isClientCommand(cmd) {
			os.Exit(runClient(os.Args[1:]))
		}
		err = fmt.Errorf("unknown command %q (want serve, healthcheck, relay, version, or a client command: hoard help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hoard:", err)
		os.Exit(1)
	}
}

func healthcheck() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	addr := cfg.Addr
	if cfg.TLS.ACME() {
		// Plain HTTP listener answers /healthz; HTTPS needs SNI to hand out a cert.
		if cfg.TLS.HTTPAddr == "" {
			return fmt.Errorf("healthcheck with TLS_MODE=acme needs HTTP_ADDR")
		}
		addr = cfg.TLS.HTTPAddr
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned %s", res.Status)
	}
	return nil
}

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, os.Getenv, nil)
}

// relayCmd is `hoard relay`: the public TLS passthrough on a VPS. It needs
// only its own config, no database or data directory beyond the cert cache.
func relayCmd() error {
	cfg, err := config.LoadRelay(os.Getenv)
	if err != nil {
		return fmt.Errorf("invalid relay configuration:\n%w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return relay.Run(ctx, cfg, slog.Default())
}

// run serves until ctx ends or the listener fails, then shuts down in
// dependency order: drain HTTP, stop background loops and wait for them, stop
// the data plane (edge-runtime, egress proxy, final usage flush), and only then
// close the database. ready, if set, receives the bound address.
func run(ctx context.Context, getenv func(string) string, ready func(addr string)) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	// bg scopes background work; it also ends when the listener fails.
	bg, cancelBg := context.WithCancel(ctx)
	defer cancelBg()

	driver := getenv("DB_DRIVER")
	if driver == "" {
		driver = db.DriverSQLite
	}
	conn, err := db.Open(bg, driver, cfg.DatabaseURL, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() {
		if err := conn.Close(); err != nil {
			slog.Warn("close database", "err", err)
		}
	}()
	st := store.New(conn)
	core := api.New(cfg, st)
	dp, err := dataplane.Setup(bg, cfg, st, core)
	if err != nil {
		return err
	}
	// Deferred after conn.Close, so it runs first; cancelBg before it.
	defer func() {
		cancelBg()
		dp.Close()
	}()

	console, err := sysapps.Load("console", "", getenv("HOARD_DEV_CONSOLE_URL"))
	if err != nil {
		return err
	}
	admin, err := sysapps.Load("admin", "/admin", getenv("HOARD_DEV_ADMIN_URL"))
	if err != nil {
		return err
	}

	// Control-plane routes. The data plane's host router sits in front:
	// app hosts (config.ParseAppHost) go to tenant apps, CONTROL_HOST here.
	mux := http.NewServeMux()
	apiHandler := core.Handler()
	mux.Handle(api.Prefix+"/", apiHandler)
	mux.HandleFunc("GET /healthz", core.Healthz)
	mux.HandleFunc("GET /_hoard/healthz", core.Healthz)
	mux.Handle("/_hoard/", http.NotFoundHandler())
	mux.Handle("/admin/", admin)
	mux.Handle("/admin", http.RedirectHandler("/admin/", http.StatusMovedPermanently))
	mux.Handle("/", console)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           dp.Handler(securityHeaders(cfg, mux)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	// Live sync streams never end on their own; close them as shutdown starts.
	srv.RegisterOnShutdown(core.Sync().Close)

	tr, err := openTransport(cfg, srv, dp.Gateway, core.Healthz)
	if err != nil {
		return err
	}
	var loops sync.WaitGroup
	defer func() {
		cancelBg()
		loops.Wait()
	}()
	loops.Go(func() { janitor(bg, st) })
	loops.Go(func() { core.Sync().Run(bg) })
	if tr.agent != nil {
		loops.Go(func() { tr.agent.Run(bg) })
	}

	errc := make(chan error, len(tr.serve))
	for _, serve := range tr.serve {
		go func() { errc <- serve() }()
	}
	slog.Info("hoard listening", "addr", tr.addr, "base_url", cfg.BaseURL.String(), "db", driver,
		"tls", cfg.TLS.Mode, "relay", cfg.TLS.Relay(), "version", version, "dev_console", console.Dev(),
		"dev_admin", admin.Dev())
	if ready != nil {
		ready(tr.addr)
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// In-flight requests finish against an open database; the deferred
		// steps above then stop background work and close it.
		if err := srv.Shutdown(shutdown); err != nil {
			return fmt.Errorf("http shutdown: %w", err)
		}
		return nil
	}
}

// securityHeaders applies response headers every control-plane response
// carries. Per-panel CSP is set by sysapps on HTML documents.
func securityHeaders(cfg config.Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(), payment=(), usb=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if cfg.Secure() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func janitor(ctx context.Context, st *store.Store) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if _, err := st.Write(ctx, func(tx store.Tx) error {
			if err := store.DeleteExpiredSessions(ctx, tx, st.Now()); err != nil {
				return err
			}
			return store.DeleteExpiredPasswordResets(ctx, tx, st.Now())
		}); err != nil && ctx.Err() == nil {
			slog.Warn("janitor", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
