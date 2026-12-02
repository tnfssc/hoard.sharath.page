// Package dataplane assembles tenant app hosting (apps service, metering,
// egress proxy, function runtime, host gateway) and mounts its core-API routes,
// so cmd/hoard only needs a few lines to wire it in.
package dataplane

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/access"
	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/connectors"
	"hoard.sharath.page/server/internal/edge"
	"hoard.sharath.page/server/internal/egress"
	"hoard.sharath.page/server/internal/fnlogs"
	"hoard.sharath.page/server/internal/gateway"
	"hoard.sharath.page/server/internal/metering"
	"hoard.sharath.page/server/internal/store"
)

// DataPlane is the running data plane.
type DataPlane struct {
	Gateway *gateway.Gateway
	Runtime *edge.Runtime
	Meter   *metering.Meter
	Access  *access.Service
	Logs    *fnlogs.Service
	proxyLn net.Listener
	loops   sync.WaitGroup
}

// Setup builds the data plane and mounts /apps and /usage routes on core.
// Call before core.Handler(). Background work stops when ctx ends; Close waits
// for it, so cancel ctx first.
func Setup(ctx context.Context, cfg config.Config, st *store.Store, core *api.Server) (*DataPlane, error) {
	d := &DataPlane{}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	signer := egress.NewSigner(key)
	gw := &gateway.Gateway{Cfg: cfg, Signer: signer}
	svc, err := apps.NewService(st, filepath.Join(cfg.DataDir, "apps"), cfg.QuotaDefaults, cfg.AppHostProblem)
	if err != nil {
		return nil, err
	}
	secret, err := access.LoadSecret(os.Getenv("HOARD_SECRET"), cfg.DataDir)
	if err != nil {
		return nil, err
	}
	acc, err := access.New(access.Options{
		Cfg: cfg, Store: st, Core: core, Secret: secret,
		LookupHost: func(ctx context.Context, label, org string) (access.App, error) {
			site, err := svc.SiteByHost(ctx, label, org)
			if err != nil {
				return access.App{}, err
			}
			return gateway.AccessApp(site.App), nil
		},
	})
	if err != nil {
		return nil, err
	}
	gw.Access = acc
	d.loops.Go(func() { acc.Run(ctx) })
	meter := metering.New(st)
	d.loops.Go(func() { meter.Run(ctx, 5*time.Second) })
	logs, err := fnlogs.New(ctx, st, func(ctx context.Context, appID string) (string, bool, error) {
		site, err := svc.SiteByID(ctx, appID)
		if err != nil {
			return "", false, err
		}
		return site.App.OrgID, site.App.LogsEnabled, nil
	})
	if err != nil {
		return nil, err
	}
	gw.Logs = logs
	d.loops.Go(func() { logs.Run(ctx) })

	// The egress proxy listens on loopback; it is the only address the
	// function runtime may connect to.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	rt := edge.New(edge.Options{DataDir: cfg.DataDir, Bin: cfg.EdgeRuntimeBin, ProxyAddr: ln.Addr().String(),
		RequireSandbox: cfg.FnSandboxRequired})
	gw.Apps, gw.Runtime, gw.Meter = svc, rt, meter
	conns, err := connectors.Setup(cfg, st, svc, core, signer, func(org, app string, bytes int64) {
		meter.Add(org, app, metering.Counters{Subrequests: 1, EgressBytes: bytes})
	})
	if err != nil {
		ln.Close()
		return nil, err
	}
	gw.Viewers = conns
	proxy := &egress.Proxy{Signer: signer, Internal: conns.WithInternal(gw.Internal()), OnUsage: gw.OnEgress}
	d.loops.Go(func() {
		if err := proxy.Serve(ln); err != nil && ctx.Err() == nil {
			slog.Error("egress proxy stopped", "err", err)
		}
	})

	core.Mount(apps.NewAPI(svc, cfg.AppURL).Routes()...)
	core.Mount(meter.Routes()...)
	core.Mount(acc.Routes()...)
	core.Mount(logs.Routes(core.Resolve)...)

	fn := "available (starts on first call)"
	if err := rt.Available(); err != nil {
		fn = err.Error()
	}
	slog.Info("data plane ready", "apps_domain", cfg.AppsDomain, "control_host", cfg.ControlHost,
		"egress_proxy", ln.Addr().String(), "functions", fn)
	d.Gateway, d.Runtime, d.Meter, d.Access, d.Logs, d.proxyLn = gw, rt, meter, acc, logs, ln
	return d, nil
}

// Handler routes app hosts to the data plane and everything else to control,
// with the access gateway's /_hoard/access/* pages and the on-demand TLS
// check on the control host.
func (d *DataPlane) Handler(control http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/_hoard/access/", d.Access.ControlHandler())
	mux.HandleFunc("GET "+gateway.TLSAskPath, d.Gateway.TLSAsk)
	mux.Handle("/", control)
	return d.Gateway.Router(mux)
}

// Close stops the runtime and the proxy, waits for the background loops (ctx
// passed to Setup must have ended) and flushes usage and logs. Call it before
// closing the database.
func (d *DataPlane) Close() {
	d.Runtime.Close()
	d.proxyLn.Close()
	d.loops.Wait()
	if err := d.Meter.Flush(context.Background()); err != nil {
		slog.Warn("flush usage", "err", err)
	}
	if err := d.Logs.Flush(context.Background()); err != nil {
		slog.Warn("flush function logs", "err", err)
	}
}
