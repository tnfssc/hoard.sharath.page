// Command hoard is a self-hosted file and media host in one static binary.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

var version = "dev"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch {
	case cmd == "serve":
		err = serve()
	case cmd == "healthcheck":
		err = healthcheck()
	case cmd == "version" || cmd == "--version" || cmd == "-v":
		fmt.Println(version)
	case CLICommands[cmd] || cmd == "-h" || cmd == "--help":
		os.Exit(RunCLI(os.Args[1:], CLIEnv{
			Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Version: version,
		}))
	default:
		err = fmt.Errorf("unknown command %q (want serve, healthcheck, version, or hoard help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hoard:", err)
		os.Exit(1)
	}
}

func healthcheck() error {
	cfg, err := LoadConfig(os.Getenv)
	if err != nil {
		return err
	}
	addr := cfg.Addr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	res, err := (&http.Client{Timeout: 3 * time.Second}).Get("http://" + addr + "/healthz")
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
	cfg, err := LoadConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	db, err := OpenDB(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	srvObj, err := NewServer(cfg, db, os.Getenv("HOARD_DEV_CONSOLE_URL"))
	if err != nil {
		return err
	}
	srvObj.ImportLegacyFiles(ctx)
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	httpSrv := &http.Server{
		Addr: cfg.Addr, Handler: srvObj.Handler(),
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second,
	}

	bg, cancelBg := context.WithCancel(ctx)
	defer cancelBg()
	doneSweep := make(chan struct{})
	go func() {
		defer close(doneSweep)
		srvObj.RunSweeper(bg)
	}()

	errc := make(chan error, 1)
	go func() { errc <- httpSrv.Serve(ln) }()
	slog.Info("hoard listening", "addr", ln.Addr().String(), "base_url", cfg.BaseURL.String(), "version", version)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		cancelBg()
		<-doneSweep
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shCtx)
	}
}
