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
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/dataplane"
	"hoard.sharath.page/server/internal/db"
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
	case "version", "--version", "-v":
		fmt.Println(version)
	default:
		if isClientCommand(cmd) {
			os.Exit(runClient(os.Args[1:]))
		}
		err = fmt.Errorf("unknown command %q (want serve, healthcheck, version, or a client command: hoard help)", cmd)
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
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	driver := os.Getenv("DB_DRIVER")
	if driver == "" {
		driver = db.DriverTurso
	}
	conn, err := db.Open(ctx, driver, cfg.DatabaseURL, cfg.DataDir)
	if err != nil {
		return err
	}
	defer conn.Close()
	st := store.New(conn)
	core := api.New(cfg, st)
	dp, err := dataplane.Setup(ctx, cfg, st, core)
	if err != nil {
		return err
	}
	defer dp.Close()

	console, err := sysapps.Load("console", "", os.Getenv("HOARD_DEV_CONSOLE_URL"))
	if err != nil {
		return err
	}
	admin, err := sysapps.Load("admin", "/admin", os.Getenv("HOARD_DEV_ADMIN_URL"))
	if err != nil {
		return err
	}

	// Control-plane routes. The data plane's host router sits in front:
	// <label>.<APPS_DOMAIN> goes to tenant apps, CONTROL_HOST here.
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
	go janitor(ctx, st)
	go core.Sync().Run(ctx)

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("hoard listening", "addr", cfg.Addr, "base_url", cfg.BaseURL.String(), "db", driver,
		"version", version, "dev_console", console.Dev(), "dev_admin", admin.Dev())

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		slog.Info("shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
	return nil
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
			return store.DeleteExpiredSessions(ctx, tx, st.Now())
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
