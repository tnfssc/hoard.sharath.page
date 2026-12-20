// Command hoard is a self-hosted file and media host in one binary:
// core API, auth, orgs, quotas, embedded console/admin panels, and CLI.
//
//	hoard              serve (default)
//	hoard healthcheck  exit 0 if the local server answers /healthz (for Docker)
//	hoard version
//	hoard login|upload|files|...  client commands (hoard help; internal/cli)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/files"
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
	case "version":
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, os.Getenv, nil)
}

func run(ctx context.Context, getenv func(string) string, ready func(addr string)) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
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
	filesSvc, err := files.NewService(st, filepath.Join(cfg.DataDir, "files"), cfg.Files, cfg.QuotaDefaults, cfg.FileURL)
	if err != nil {
		return err
	}
	core.Mount(files.NewAPI(filesSvc).Routes()...)

	console, err := sysapps.Load("console", "", getenv("HOARD_DEV_CONSOLE_URL"))
	if err != nil {
		return err
	}
	if cfg.Files.Domain != "" {
		console.MediaOrigin = cfg.FilesBaseURL()
	}
	admin, err := sysapps.Load("admin", "/admin", getenv("HOARD_DEV_ADMIN_URL"))
	if err != nil {
		return err
	}

	controlMux := http.NewServeMux()
	controlMux.Handle(api.Prefix+"/", core.Handler())
	controlMux.HandleFunc("GET /healthz", core.Healthz)
	controlMux.HandleFunc("GET /_hoard/healthz", core.Healthz)
	controlMux.Handle("/_hoard/", http.NotFoundHandler())
	controlMux.Handle("/admin/", admin)
	controlMux.Handle("/admin", http.RedirectHandler("/admin/", http.StatusMovedPermanently))
	controlMux.Handle("/", console)

	// Public /f/... file serving sets its own anti-XSS & CORP headers.
	publicFiles := filesSvc.PublicHandler(cfg.Files.Domain)
	controlWithFiles := http.NewServeMux()
	controlWithFiles.Handle("/f/", publicFiles)
	controlWithFiles.Handle("/", securityHeaders(cfg, controlMux))

	rootHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := hostOnly(r.Host)
		if cfg.Files.Domain != "" && h == cfg.Files.Domain {
			if strings.HasPrefix(r.URL.Path, "/f/") {
				publicFiles.ServeHTTP(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}
		if h == cfg.ControlHost || r.URL.Path == "/healthz" || r.URL.Path == "/_hoard/healthz" {
			controlWithFiles.ServeHTTP(w, r)
			return
		}
		if _, err := netip.ParseAddr(h); err == nil {
			controlWithFiles.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           rootHandler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	srv.RegisterOnShutdown(core.Sync().Close)

	var loops sync.WaitGroup
	defer func() {
		cancelBg()
		loops.Wait()
	}()
	loops.Go(func() { janitor(bg, st) })
	loops.Go(func() { filesSvc.Run(bg) })
	loops.Go(func() { core.Sync().Run(bg) })

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	slog.Info("hoard listening", "addr", ln.Addr().String(), "base_url", cfg.BaseURL.String(),
		"db", driver, "files_default_ttl", cfg.Files.DefaultTTLSpec, "version", version)
	if ready != nil {
		ready(ln.Addr().String())
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			return fmt.Errorf("http shutdown: %w", err)
		}
		return nil
	}
}

func hostOnly(hostport string) string {
	h := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
}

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
