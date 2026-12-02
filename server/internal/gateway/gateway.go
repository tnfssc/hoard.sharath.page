// Package gateway is the data plane's front door: it splits requests by Host
// between the control plane and tenant apps, serves app static files from the
// active deployment, dispatches api/* to the function runtime with quotas and
// metering, and serves the runtime's internal endpoints (KV, events) behind
// the egress proxy.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/access"
	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/edge"
	"hoard.sharath.page/server/internal/egress"
	"hoard.sharath.page/server/internal/fnlogs"
	"hoard.sharath.page/server/internal/metering"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

// Gateway wires the data plane together.
type Gateway struct {
	Cfg     config.Config
	Apps    *apps.Service
	Runtime *edge.Runtime
	Meter   *metering.Meter
	Access  access.Checker
	Signer  *egress.Signer
	// Logs records function logs for apps that turned them on (nil = off).
	Logs *fnlogs.Service
	// Viewers mints the per-request token that lets connectors act as the
	// signed-in visitor (connectors.Service; nil = never).
	Viewers ViewerTokens

	limitsMu sync.Mutex
	limits   map[string]cachedLimits
}

// ViewerTokens mints a token naming the visitor of one function request,
// valid until end is called.
type ViewerTokens interface {
	BeginViewer(appID, deployID, userID string) (token string, end func())
}

type cachedLimits struct {
	l   quota.Limits
	exp time.Time
}

// hostname lowercases r.Host and strips the port and a trailing dot.
func hostname(hostport string) string {
	h := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
}

// Router sends app hosts (config.ParseAppHost: <label>.<org>.<APPS_DOMAIN>, or
// <label>--<org>.<APPS_DOMAIN> with HOSTNAME_SCHEME=flat) to the data plane and
// the control host (or a bare IP, for direct access by address) to control.
// Unknown names, including names of the other scheme, get 404.
func (g *Gateway) Router(control http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := hostname(r.Host)
		if host == g.Cfg.ControlHost {
			control.ServeHTTP(w, r)
			return
		}
		if label, org, ok := g.Cfg.ParseAppHost(host); ok {
			g.serveApp(w, r, label, org)
			return
		}
		if _, err := netip.ParseAddr(host); err == nil {
			control.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/healthz" || r.URL.Path == "/_hoard/healthz" {
			control.ServeHTTP(w, r)
			return
		}
		plain(w, http.StatusNotFound, "No site is configured for this hostname.")
	})
}

// TLSAskPath is the on-demand TLS permission check on the control host.
const TLSAskPath = "/_hoard/tls/ask"

// TLSAsk answers a TLS terminator's "may I get a certificate for this name?"
// (Caddy's on_demand_tls ask; ?domain=<host>): 200 for the control host and
// for hosts of existing apps, 404 for anything else. Without it, random SNI or
// a stranger's DNS pointed at the server would spend the CA's rate limits.
// Apps get their certificate before their first deploy.
func (g *Gateway) TLSAsk(w http.ResponseWriter, r *http.Request) {
	ok, err := g.ServesHost(r.Context(), hostname(r.URL.Query().Get("domain")))
	if err != nil {
		slog.Error("tls ask", "err", err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	if !ok {
		plain(w, http.StatusNotFound, "No certificate for this name.")
		return
	}
	plain(w, http.StatusOK, "ok")
}

// ServesHost reports whether hoard serves host: the control host, or an
// existing app. TLSAsk and the ACME HostPolicy both ask this, so only served
// names ever get certificates.
func (g *Gateway) ServesHost(ctx context.Context, host string) (bool, error) {
	if host != "" && host == g.Cfg.ControlHost {
		return true, nil
	}
	label, org, isApp := g.Cfg.ParseAppHost(host)
	if !isApp {
		return false, nil
	}
	_, err := g.Apps.SiteByHost(ctx, label, org)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func plain(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	io.WriteString(w, msg+"\n")
}

func jsonErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, "{\"error\":{\"code\":%q,\"message\":%q}}\n", code, msg)
}

// stripHeaders drops client-sent internal and identity headers before the
// access check, which may then set trusted Hoard-Access-* headers itself.
func stripHeaders(r *http.Request) {
	for k := range r.Header {
		l := strings.ToLower(k)
		if strings.HasPrefix(l, "x-hoard-") || strings.HasPrefix(l, "hoard-access-") {
			delete(r.Header, k)
		}
	}
}

// stripCookies drops hoard's own cookies (control session, app session,
// handshake state) from a request bound for tenant code or files. Runs after
// the access check, which reads the app session cookie.
func stripCookies(r *http.Request) {
	cs := r.Cookies()
	if len(cs) == 0 {
		return
	}
	var keep []string
	for _, c := range cs {
		if !access.IsHoardCookie(c.Name) {
			keep = append(keep, c.Name+"="+c.Value)
		}
	}
	r.Header.Del("Cookie")
	if len(keep) > 0 {
		r.Header.Set("Cookie", strings.Join(keep, "; "))
	}
}

// cookieGuard drops Set-Cookie headers for hoard's cookie names from tenant
// responses, so an app can't plant or fixate its own visitors' sessions.
type cookieGuard struct {
	http.ResponseWriter
	wrote bool
}

func (c *cookieGuard) filter() {
	if c.wrote {
		return
	}
	c.wrote = true
	h := c.ResponseWriter.Header()
	vs := h.Values("Set-Cookie")
	if len(vs) == 0 {
		return
	}
	h.Del("Set-Cookie")
	for _, v := range vs {
		name, _, _ := strings.Cut(v, "=")
		if !access.IsHoardCookie(strings.TrimSpace(name)) {
			h.Add("Set-Cookie", v)
		}
	}
}

func (c *cookieGuard) WriteHeader(code int) {
	c.filter()
	c.ResponseWriter.WriteHeader(code)
}

func (c *cookieGuard) Write(b []byte) (int, error) {
	c.filter()
	return c.ResponseWriter.Write(b)
}

func (c *cookieGuard) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// countingWriter counts response body bytes for egress metering.
type countingWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

func (c *countingWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (g *Gateway) serveApp(w http.ResponseWriter, r *http.Request, label, org string) {
	stripHeaders(r)
	site, err := g.Apps.SiteByHost(r.Context(), label, org)
	if errors.Is(err, store.ErrNotFound) {
		plain(w, http.StatusNotFound, "No app is deployed at this address.")
		return
	}
	if err != nil {
		slog.Error("resolve app", "label", label, "org", org, "err", err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	a := site.App
	if !g.Access.Check(w, r, AccessApp(a)) {
		return
	}
	stripCookies(r)
	if site.DeployDir == "" {
		plain(w, http.StatusNotFound, "This app has no deployment yet.")
		return
	}
	segs, err := apps.PathSegments(strings.TrimPrefix(r.URL.Path, "/"))
	if err != nil {
		plain(w, http.StatusNotFound, "Not found.")
		return
	}
	cw := &countingWriter{ResponseWriter: &cookieGuard{ResponseWriter: w}}
	if len(segs) > 0 && segs[0] == "api" {
		g.serveFunction(cw, r, site, segs[1:])
		return
	}
	g.serveStatic(cw, r, site, segs)
	g.Meter.Add(a.OrgID, a.ID, metering.Counters{StaticRequests: 1, EgressBytes: cw.n})
}

// AccessApp is what the access gateway needs to know about an app.
func AccessApp(a *apps.App) access.App {
	return access.App{ID: a.ID, OrgID: a.OrgID, OrgSlug: a.OrgSlug, Label: a.Label, Name: a.Name, Policy: a.AccessPolicy}
}

func (g *Gateway) serveStatic(w http.ResponseWriter, r *http.Request, site *apps.Site, segs []string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		plain(w, http.StatusMethodNotAllowed, "Static files accept GET and HEAD only; use api/ functions for writes.")
		return
	}
	if apps.Private(segs) {
		g.notFound(w, r, site)
		return
	}
	p, info, err := apps.Resolve(site.DeployDir, segs)
	if err == nil && info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			// Relative URLs inside index.html need the trailing slash.
			target := r.URL.EscapedPath() + "/"
			if q := r.URL.RawQuery; q != "" {
				target += "?" + q
			}
			http.Redirect(w, r, target, http.StatusPermanentRedirect)
			return
		}
		p, info, err = apps.Resolve(site.DeployDir, append(append([]string{}, segs...), "index.html"))
	}
	if err != nil || !info.Mode().IsRegular() {
		g.notFound(w, r, site)
		return
	}
	serveFile(w, r, p, info, http.StatusOK, protected(site))
}

// notFound serves the app's own /404.html when it has one.
func (g *Gateway) notFound(w http.ResponseWriter, r *http.Request, site *apps.Site) {
	if p, info, err := apps.Resolve(site.DeployDir, []string{"404.html"}); err == nil && info.Mode().IsRegular() {
		serveFile(w, r, p, info, http.StatusNotFound, protected(site))
		return
	}
	plain(w, http.StatusNotFound, "Not found.")
}

// protected reports whether the app needs sign-in. Its files must never sit
// in a shared cache: Cloudflare stores static file types by default, and would
// otherwise answer later visitors without asking hoard's Access gate.
func protected(site *apps.Site) bool {
	p, err := access.ParsePolicy(site.App.AccessPolicy)
	return err != nil || p.Mode != access.ModePublic
}

func serveFile(w http.ResponseWriter, r *http.Request, p string, info os.FileInfo, status int, private bool) {
	f, err := os.Open(p)
	if err != nil {
		plain(w, http.StatusNotFound, "Not found.")
		return
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		plain(w, http.StatusInternalServerError, "Could not read file.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", apps.ContentType(info.Name(), head[:n]))
	h.Set("Cache-Control", "no-cache")
	if private {
		h.Set("Cache-Control", "private, no-cache")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	if status != http.StatusOK {
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			io.Copy(w, f)
		}
		return
	}
	// Deployment files are immutable and hardlinked across deployments, so
	// size+mtime identifies content; a changed file is a new inode.
	h.Set("ETag", fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UnixNano()))
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// functionScript maps api/<rel> to api/<rel>.js or api/<rel>/index.js.
func functionScript(deployDir string, rel []string) []string {
	var candidates [][]string
	if len(rel) == 0 {
		candidates = [][]string{{"api", "index.js"}}
	} else {
		last := rel[len(rel)-1]
		candidates = [][]string{
			append(append([]string{"api"}, rel[:len(rel)-1]...), last+".js"),
			append(append([]string{"api"}, rel...), "index.js"),
		}
	}
	for _, c := range candidates {
		if apps.Hidden(c) {
			continue
		}
		if _, info, err := apps.Resolve(deployDir, c); err == nil && info.Mode().IsRegular() {
			return c
		}
	}
	return nil
}

func (g *Gateway) orgLimits(ctx context.Context, orgID string) (quota.Limits, error) {
	g.limitsMu.Lock()
	if g.limits == nil {
		g.limits = map[string]cachedLimits{}
	}
	c, ok := g.limits[orgID]
	g.limitsMu.Unlock()
	if ok && time.Now().Before(c.exp) {
		return c.l, nil
	}
	l, _, err := g.Apps.Limits(ctx, g.Apps.DB(), orgID)
	if err != nil {
		return quota.Limits{}, err
	}
	g.limitsMu.Lock()
	if len(g.limits) > 10000 {
		g.limits = map[string]cachedLimits{}
	}
	g.limits[orgID] = cachedLimits{l, time.Now().Add(5 * time.Second)}
	g.limitsMu.Unlock()
	return l, nil
}

func untilMidnightUTC(now time.Time) time.Duration {
	n := now.UTC()
	return time.Date(n.Year(), n.Month(), n.Day()+1, 0, 0, 0, 0, time.UTC).Sub(n)
}

func (g *Gateway) serveFunction(w *countingWriter, r *http.Request, site *apps.Site, rel []string) {
	a := site.App
	script := functionScript(site.DeployDir, rel)
	if script == nil {
		jsonErr(w, http.StatusNotFound, "not_found", "No function at this path: api/<name> runs api/<name>.js or api/<name>/index.js.")
		return
	}
	ctx := r.Context()
	limits, err := g.orgLimits(ctx, a.OrgID)
	if err != nil {
		slog.Error("org limits", "org", a.OrgID, "err", err)
		jsonErr(w, http.StatusInternalServerError, "internal", "Something went wrong.")
		return
	}
	if limits.CPUMsPerRequest <= 0 || limits.FnRequestsPerDay <= 0 {
		jsonErr(w, http.StatusForbidden, "functions_disabled", "Functions are disabled for this app's organization.")
		return
	}
	ok, err := g.Meter.AllowRequest(ctx, a.OrgID, a.ID, limits.FnRequestsPerDay)
	if err != nil {
		slog.Error("request quota", "org", a.OrgID, "err", err)
		jsonErr(w, http.StatusInternalServerError, "internal", "Something went wrong.")
		return
	}
	logs := g.Logs != nil && a.LogsEnabled
	if !ok {
		if logs {
			g.Logs.Request(fnlogs.RequestRecord{AppID: a.ID, OrgID: a.OrgID, DeploymentID: *a.ActiveDeploymentID,
				Method: r.Method, Path: r.URL.Path, Status: http.StatusTooManyRequests, Start: time.Now(),
				Outcome: fnlogs.OutcomeQuotaExceeded, Message: "The organization's daily function request quota is used up."})
		}
		wait := untilMidnightUTC(time.Now())
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		jsonErr(w, http.StatusTooManyRequests, "quota_exceeded",
			fmt.Sprintf("This app's organization has used its daily quota of %d function requests. It resets at 00:00 UTC.", limits.FnRequestsPerDay))
		return
	}
	hard := limits.CPUMsPerRequest
	soft := max(1, hard*3/4)
	wall := g.Cfg.FnWallTimeout
	lifetime := max(edge.WorkerLifetime, wall+5*time.Second)
	depID := *a.ActiveDeploymentID
	layout := g.Apps.Layout()
	call := edge.Call{
		OrgID: a.OrgID, AppID: a.ID, DeployID: depID,
		AppDir:     layout.AppDir(a.ID),
		DeployDir:  site.DeployDir,
		EntriesDir: layout.EntriesDir(a.ID, depID),
		Script:     script,
		PublicURL:  g.Cfg.BaseURL.Scheme + "://" + r.Host + r.URL.RequestURI(),
		Ref:        g.Signer.Ref(a.ID),
		KVToken:    g.Signer.KVToken(a.ID),
		Limits: edge.Limits{CPUSoftMs: soft, CPUHardMs: hard, MemoryMB: g.Cfg.FnMemoryMB,
			WorkerTimeoutMs: lifetime.Milliseconds(), Wall: wall},
	}
	call.ConnectorsToken = g.Signer.ConnectorsToken(a.ID, depID)
	// Set by the access check (client-sent copies were stripped), so only
	// for signed-in visitors of protected apps. The token dies with this
	// request.
	if uid := r.Header.Get(access.HeaderUserID); uid != "" && g.Viewers != nil {
		tok, end := g.Viewers.BeginViewer(a.ID, depID, uid)
		defer end()
		call.ViewerToken = tok
	}
	if logs {
		// Visitors get the id back to look the request up in the logs.
		call.RequestID = fnlogs.NewRequestID()
		w.Header().Set("Hoard-Request-Id", call.RequestID)
	}
	start := time.Now()
	res := g.Runtime.Serve(w, r, call)
	wallMs := time.Since(start).Milliseconds()
	g.Meter.Add(a.OrgID, a.ID, metering.Counters{WallMs: max(wallMs, 1), EgressBytes: w.n})
	if logs {
		g.Logs.Request(fnlogs.RequestRecord{AppID: a.ID, OrgID: a.OrgID, DeploymentID: depID, RequestID: call.RequestID,
			Method: r.Method, Path: r.URL.Path, Status: res.Status, Start: start, WallMs: wallMs,
			Outcome: outcome(res.ErrorCode), Message: res.ErrorMessage})
	}
	if res.ErrorCode != "" {
		slog.Info("function error", "app", a.ID, "script", strings.Join(script, "/"), "code", res.ErrorCode, "status", res.Status, "wall_ms", wallMs)
	}
}

// outcome maps the runtime's error codes to function log outcomes.
func outcome(code string) string {
	switch code {
	case "":
		return fnlogs.OutcomeOK
	case "exception":
		return fnlogs.OutcomeException
	case "limit_exceeded":
		return fnlogs.OutcomeLimitExceeded
	case "wall_timeout":
		return fnlogs.OutcomeTimeout
	case "boot_error":
		return fnlogs.OutcomeBootError
	case "canceled":
		return fnlogs.OutcomeCanceled
	}
	return fnlogs.OutcomeError
}

// Internal serves InternalHost behind the egress proxy: the event worker's
// usage reports and the KV API used by the function shim.
func (g *Gateway) Internal() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /events", g.Runtime.EventsHandler(g.onEvent))
	mux.HandleFunc("/kv/{app}/{op}", g.serveKV)
	return mux
}

func (g *Gateway) onEvent(e edge.Event) {
	if e.CPUMs > 0 && e.Org != "" && e.App != "" {
		g.Meter.Add(e.Org, e.App, metering.Counters{CPUMs: e.CPUMs})
	}
	switch e.Type {
	case "Log":
		if g.Logs != nil {
			g.Logs.Console(context.Background(), fnlogs.Line{AppID: e.App, DeploymentID: e.Deploy,
				RequestID: e.RequestID, Level: e.Level, Message: e.Message, TS: e.TS})
		}
	case "BootFailure", "UncaughtException":
		slog.Info("function event", "type", e.Type, "app", e.App, "detail", e.Detail)
		// Errors thrown outside a request (timers, unawaited promises) only
		// show up here. A worker stopped for exceeding a limit also reports
		// "Uncaught null"; its request record already says why. Boot
		// failures are on the request record too.
		if g.Logs != nil && e.Type == "UncaughtException" && !strings.HasSuffix(e.Detail, "Uncaught null") {
			g.Logs.Console(context.Background(), fnlogs.Line{AppID: e.App, DeploymentID: e.Deploy,
				Level: fnlogs.LevelError, Message: e.Detail, TS: e.TS})
		}
	}
}

// OnEgress attributes proxied traffic to the app's org.
func (g *Gateway) OnEgress(appID string, bytes, n int64) {
	site, err := g.Apps.SiteByID(context.Background(), appID)
	if err != nil {
		return
	}
	g.Meter.Add(site.App.OrgID, appID, metering.Counters{EgressBytes: bytes, Subrequests: n})
}

func (g *Gateway) serveKV(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("app")
	if !g.Signer.CheckKVToken(appID, r.Header.Get("X-Hoard-KV-Token")) {
		jsonErr(w, http.StatusForbidden, "forbidden", "Invalid KV token.")
		return
	}
	site, err := g.Apps.SiteByID(r.Context(), appID)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "not_found", "App not found.")
		return
	}
	ctx := r.Context()
	key := r.URL.Query().Get("key")
	switch op := r.PathValue("op"); {
	case op == "get" && r.Method == http.MethodGet:
		v, ok, err := g.Apps.KVGet(ctx, appID, key)
		if err != nil {
			kvErr(w, err)
			return
		}
		if !ok {
			jsonErr(w, http.StatusNotFound, "not_found", "No such key.")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(v)
	case op == "put" && r.Method == http.MethodPut:
		body, err := io.ReadAll(io.LimitReader(r.Body, apps.KVMaxValueBytes+1))
		if err != nil {
			jsonErr(w, http.StatusBadRequest, "bad_request", "Could not read value.")
			return
		}
		if err := g.Apps.KVPut(ctx, site.App.OrgID, appID, key, body); err != nil {
			kvErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case op == "delete" && r.Method == http.MethodDelete:
		if err := g.Apps.KVDelete(ctx, site.App.OrgID, appID, key); err != nil {
			kvErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case op == "list" && r.Method == http.MethodGet:
		keys, err := g.Apps.KVList(ctx, appID, r.URL.Query().Get("prefix"))
		if err != nil {
			kvErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSONArray(w, keys)
	default:
		jsonErr(w, http.StatusNotFound, "not_found", "Unknown KV operation.")
	}
}

func kvErr(w http.ResponseWriter, err error) {
	var ue *apps.UserError
	var qe *quota.ExceededError
	switch {
	case errors.As(err, &ue):
		jsonErr(w, http.StatusBadRequest, ue.Code, ue.Msg)
	case errors.As(err, &qe):
		jsonErr(w, http.StatusForbidden, "quota_exceeded", "KV write would exceed the organization's storage quota.")
	default:
		slog.Error("kv", "err", err)
		jsonErr(w, http.StatusInternalServerError, "internal", "KV operation failed.")
	}
}

func writeJSONArray(w io.Writer, items []string) {
	b, _ := json.Marshal(items)
	w.Write(b)
}
