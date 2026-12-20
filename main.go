package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var version = "dev"

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch {
		case args[0] == "version" || args[0] == "--version" || args[0] == "-v":
			fmt.Println("hoard", version)
			return
		case args[0] == "healthcheck":
			os.Exit(runHealthcheck())
		case args[0] == "serve":
			args = args[1:]
		case cliCommands[args[0]] || args[0] == "-h" || args[0] == "--help":
			os.Exit(runCLI(args, cliEnv{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Version: version}))
		}
	}
	if err := runServer(); err != nil {
		slog.Error("server exited", "err", err)
		os.Exit(1)
	}
}

func runHealthcheck() int {
	port := envOr("PORT", "3000")
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func runServer() error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	st, err := openStore(cfg.DataDir)
	if err != nil {
		return err
	}
	srv, err := newServer(cfg, st)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go srv.runSweeper(ctx, 5*time.Minute)

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	httpSrv := &http.Server{
		Handler:           srv.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("hoard listening", "addr", ln.Addr().String(), "base_url", cfg.BaseURL, "version", version)
		errCh <- httpSrv.Serve(ln)
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		slog.Info("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}
	return nil
}
