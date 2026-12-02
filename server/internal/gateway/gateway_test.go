package gateway

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/access"
	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/edge"
	"hoard.sharath.page/server/internal/egress"
	"hoard.sharath.page/server/internal/fnlogs"
	"hoard.sharath.page/server/internal/metering"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

func bundle(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

type env struct {
	gw    *Gateway
	h     http.Handler
	meter *metering.Meter
	appID string
	st    *store.Store
}

func setup(t *testing.T) *env { return setupScheme(t, config.SchemeNested) }

func setupScheme(t *testing.T, scheme string) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(ctx, db.DriverSQLite, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	st.Write(ctx, func(tx store.Tx) error {
		return store.CreateOrg(ctx, tx, &store.Org{ID: "org_1", Slug: "acme", Name: "Acme"}, "u", "m", 1)
	})
	cfg, err := config.Load(func(k string) string {
		return map[string]string{"BASE_URL": "http://hoard.localhost:3000", "DATA_DIR": dir, "HOSTNAME_SCHEME": scheme}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	gw := &Gateway{Cfg: cfg, Access: access.AllowAll{}, Signer: egress.NewSigner([]byte("k"))}
	svc, err := apps.NewService(st, filepath.Join(dir, "apps"), quota.BuiltinDefaults, cfg.AppHostProblem)
	if err != nil {
		t.Fatal(err)
	}
	gw.Apps, gw.Meter = svc, metering.New(st)
	gw.Runtime = edge.New(edge.Options{DataDir: dir, ProxyAddr: "127.0.0.1:1"})
	a, _, err := svc.Create(ctx, "org_1", "u", "todo", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeployBundle(ctx, "org_1", "u", a.ID, bytes.NewReader(bundle(t, map[string]string{
		"index.html":      "<h1>home</h1>",
		"docs/index.html": "<h1>docs</h1>",
		"404.html":        "custom 404",
		"api/hello.js":    "export default () => new Response('hi')",
		"style.css":       "body{}",
	}))); err != nil {
		t.Fatal(err)
	}
	control := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "control") })
	return &env{gw: gw, h: gw.Router(control), meter: gw.Meter, appID: a.ID, st: st}
}

func (e *env) get(t *testing.T, host, path string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	r.Host = host
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestRouting(t *testing.T) {
	e := setup(t)
	if w := e.get(t, "hoard.localhost:3000", "/"); w.Body.String() != "control" {
		t.Fatalf("control host: %q", w.Body.String())
	}
	if w := e.get(t, "127.0.0.1:3000", "/"); w.Body.String() != "control" {
		t.Fatalf("IP host: %q", w.Body.String())
	}
	if w := e.get(t, "evil.example", "/"); w.Code != 404 {
		t.Fatalf("unknown host: %d", w.Code)
	}
	if w := e.get(t, "evil.example", "/healthz"); w.Body.String() != "control" {
		t.Fatalf("healthz on unknown host: %q", w.Body.String())
	}
	// Apps live at <label>.<org>.<APPS_DOMAIN>; nothing else under APPS_DOMAIN
	// is an app: not the flat form, not the org's own name, not deeper names,
	// not the label under another org.
	e.notApps(t, "nope.acme.hoard.localhost:3000", "todo--acme.hoard.localhost:3000", "todo.hoard.localhost",
		"acme.hoard.localhost", "a.todo.acme.hoard.localhost", "todo.beta.hoard.localhost", ".acme.hoard.localhost")
	if w := e.get(t, "TODO.Acme.hoard.localhost.:3000", "/"); !strings.Contains(w.Body.String(), "home") {
		t.Fatalf("case/trailing dot: %d %q", w.Code, w.Body.String())
	}
	if u := e.gw.Cfg.AppURL("todo", "acme"); u != "http://todo.acme.hoard.localhost:3000/" {
		t.Fatal(u)
	}
}

// The flat scheme serves the same app at todo--acme.<APPS_DOMAIN> and
// nothing at the nested name.
func TestFlatRouting(t *testing.T) {
	e := setupScheme(t, config.SchemeFlat)
	if w := e.get(t, "Todo--Acme.hoard.localhost:3000", "/"); !strings.Contains(w.Body.String(), "home") {
		t.Fatalf("flat app host: %d %q", w.Code, w.Body.String())
	}
	e.notApps(t, "todo.acme.hoard.localhost:3000", "todo-acme.hoard.localhost", "nope--acme.hoard.localhost",
		"todo--beta.hoard.localhost", "a.todo--acme.hoard.localhost", "todo--acme--x.hoard.localhost")
	if u := e.gw.Cfg.AppURL("todo", "acme"); u != "http://todo--acme.hoard.localhost:3000/" {
		t.Fatal(u)
	}
	w := httptest.NewRecorder()
	e.gw.TLSAsk(w, httptest.NewRequest("GET", TLSAskPath+"?domain=todo--acme.hoard.localhost", nil))
	if w.Code != 200 {
		t.Fatalf("tls ask flat: %d", w.Code)
	}
}

func (e *env) notApps(t *testing.T, hosts ...string) {
	t.Helper()
	for _, host := range hosts {
		if w := e.get(t, host, "/"); w.Code != 404 || w.Body.String() == "control" {
			t.Fatalf("%s: %d %q", host, w.Code, w.Body.String())
		}
	}
}

func TestTLSAsk(t *testing.T) {
	e := setup(t)
	for domain, want := range map[string]int{
		"hoard.localhost":           200,
		"todo.acme.hoard.localhost": 200,
		"TODO.acme.hoard.localhost": 200,
		"nope.acme.hoard.localhost": 404,
		"todo.hoard.localhost":      404,
		"acme.hoard.localhost":      404,
		"evil.example":              404,
		"":                          404,
	} {
		w := httptest.NewRecorder()
		e.gw.TLSAsk(w, httptest.NewRequest("GET", TLSAskPath+"?domain="+domain, nil))
		if w.Code != want {
			t.Errorf("ask %q = %d, want %d", domain, w.Code, want)
		}
	}
}

func TestStatic(t *testing.T) {
	e := setup(t)
	host := "todo.acme.hoard.localhost:3000"
	w := e.get(t, host, "/")
	if w.Code != 200 || w.Body.String() != "<h1>home</h1>" || w.Header().Get("Cache-Control") != "no-cache" ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("index: %d %v %q", w.Code, w.Header(), w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if w := e.get(t, host, "/", "If-None-Match", etag); w.Code != 304 {
		t.Fatalf("revalidate: %d", w.Code)
	}
	if w := e.get(t, host, "/docs"); w.Code != 308 || w.Header().Get("Location") != "/docs/" {
		t.Fatalf("dir redirect: %d %v", w.Code, w.Header())
	}
	if w := e.get(t, host, "/docs/"); w.Body.String() != "<h1>docs</h1>" {
		t.Fatalf("dir index: %q", w.Body.String())
	}
	if w := e.get(t, host, "/missing"); w.Code != 404 || w.Body.String() != "custom 404" {
		t.Fatalf("404 page: %d %q", w.Code, w.Body.String())
	}
	if w := e.get(t, host, "/api/hello.js"); w.Code != 404 || strings.Contains(w.Body.String(), "Response") {
		t.Fatalf("function source served: %d %q", w.Code, w.Body.String())
	}
	if w := e.get(t, host, "/%2e%2e/%2e%2e/etc/passwd"); w.Code != 404 {
		t.Fatalf("traversal: %d", w.Code)
	}
	r := httptest.NewRequest("POST", "/", nil)
	r.Host = host
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 405 {
		t.Fatalf("POST static: %d", rec.Code)
	}
	e.meter.Flush(context.Background())
	rows, _ := metering.Daily(context.Background(), e.gw.Apps.DB(), "org_1", e.appID, "2000-01-01")
	if len(rows) != 1 || rows[0].StaticRequests < 6 || rows[0].EgressBytes == 0 {
		t.Fatalf("static usage: %+v", rows)
	}
}

func TestFunctionsWithoutRuntime(t *testing.T) {
	e := setup(t)
	w := e.get(t, "todo.acme.hoard.localhost:3000", "/api/hello")
	var body struct {
		Error struct{ Code, Message string }
	}
	json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 503 || body.Error.Code != "functions_unavailable" || !strings.Contains(body.Error.Message, "EDGE_RUNTIME_BIN") {
		t.Fatalf("no runtime: %d %s", w.Code, w.Body.String())
	}
	if w := e.get(t, "todo.acme.hoard.localhost:3000", "/api/missing"); w.Code != 404 {
		t.Fatalf("missing function: %d", w.Code)
	}
}

func TestFunctionLogs(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	logs, err := fnlogs.New(ctx, e.st, func(ctx context.Context, appID string) (string, bool, error) {
		site, err := e.gw.Apps.SiteByID(ctx, appID)
		if err != nil {
			return "", false, err
		}
		return site.App.OrgID, site.App.LogsEnabled, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e.gw.Logs = logs
	host := "todo.acme.hoard.localhost:3000"
	if w := e.get(t, host, "/api/hello"); w.Header().Get("Hoard-Request-Id") != "" {
		t.Fatal("request id while logs are off")
	}
	if _, err := e.gw.Apps.SetLogsEnabled(ctx, "org_1", e.appID, true); err != nil {
		t.Fatal(err)
	}
	w := e.get(t, host, "/api/hello?token=secret")
	rid := w.Header().Get("Hoard-Request-Id")
	if len(rid) != 16 {
		t.Fatalf("request id %q", rid)
	}
	e.gw.onEvent(edge.Event{App: e.appID, Type: "Log", Level: "warn", RequestID: rid, Message: "careful", TS: 1})
	e.gw.onEvent(edge.Event{App: e.appID, Type: "UncaughtException", Detail: "event loop error: Uncaught null"})
	e.gw.onEvent(edge.Event{App: e.appID, Type: "UncaughtException", Detail: "event loop error: Error: from a timer"})
	// Use up the day's quota in memory.
	for {
		if ok, _ := e.meter.AllowRequest(ctx, "org_1", e.appID, quota.BuiltinDefaults.FnRequestsPerDay); !ok {
			break
		}
	}
	if w := e.get(t, host, "/api/hello"); w.Code != 429 {
		t.Fatalf("quota: %d", w.Code)
	}
	got, _, err := logs.Query(ctx, e.appID, fnlogs.Filter{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("entries: %+v", got)
	}
	req := got[0]
	if req.Kind != fnlogs.KindRequest || req.RequestID != rid || req.Path != "/api/hello" || req.Status != 503 ||
		req.Outcome != fnlogs.OutcomeError || !strings.Contains(req.Message, "EDGE_RUNTIME_BIN") || req.DeploymentID == "" {
		t.Fatalf("request record: %+v", req)
	}
	if l := got[1]; l.Kind != fnlogs.KindLog || l.RequestID != rid || l.Level != fnlogs.LevelWarn || l.Message != "careful" {
		t.Fatalf("console line: %+v", l)
	}
	if l := got[2]; l.Level != fnlogs.LevelError || !strings.Contains(l.Message, "from a timer") {
		t.Fatalf("uncaught: %+v", l)
	}
	if q := got[3]; q.Outcome != fnlogs.OutcomeQuotaExceeded || q.Status != 429 {
		t.Fatalf("quota record: %+v", q)
	}
	for code, want := range map[string]string{"": "ok", "exception": "exception", "limit_exceeded": "limit_exceeded",
		"wall_timeout": "timeout", "boot_error": "boot_error", "canceled": "canceled", "runtime_error": "error"} {
		if got := outcome(code); got != want {
			t.Errorf("outcome(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestDailyQuota(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		ok, err := e.meter.AllowRequest(ctx, "org_1", e.appID, 3)
		if err != nil || !ok {
			t.Fatalf("request %d refused: %v", i, err)
		}
	}
	if ok, _ := e.meter.AllowRequest(ctx, "org_1", e.appID, 3); ok {
		t.Fatal("4th request allowed")
	}
	if untilMidnightUTC(time.Date(2026, 1, 1, 23, 0, 0, 0, time.UTC)) != time.Hour {
		t.Fatal("midnight")
	}
}

func TestSanitize(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Hoard-Secret", "x")
	r.Header.Set("X-Hoard-KV-Token", "y")
	r.Header.Set("Hoard-Access-Authenticated-User-Email", "spoof@example.com")
	r.Header.Set("Hoard-Access-Jwt-Assertion", "forged")
	r.Header.Set("Cookie", "hoard_session=a; __Host-hoard_session=b; theme=dark; hoard_app=c; __Host-hoard_app=d; hoard_state_abc=e; __Host-hoard_state_x=f; hoardish=g")
	stripHeaders(r)
	stripCookies(r)
	for _, h := range []string{"X-Hoard-Secret", "X-Hoard-KV-Token", "Hoard-Access-Authenticated-User-Email", "Hoard-Access-Jwt-Assertion"} {
		if r.Header.Get(h) != "" {
			t.Fatalf("%s kept", h)
		}
	}
	if c := r.Header.Get("Cookie"); c != "theme=dark; hoardish=g" {
		t.Fatalf("cookie = %q", c)
	}
}

func TestCookieGuard(t *testing.T) {
	rec := httptest.NewRecorder()
	g := &cookieGuard{ResponseWriter: rec}
	g.Header().Add("Set-Cookie", "__Host-hoard_app=planted; Path=/; Secure")
	g.Header().Add("Set-Cookie", "hoard_session=x")
	g.Header().Add("Set-Cookie", "cart=1; Path=/")
	g.WriteHeader(200)
	if got := rec.Result().Header.Values("Set-Cookie"); len(got) != 1 || got[0] != "cart=1; Path=/" {
		t.Fatalf("Set-Cookie = %q", got)
	}
}

func TestProtectedNeverShared(t *testing.T) {
	for policy, want := range map[string]bool{
		`{"mode":"public"}`:                        false,
		`{"mode":"org"}`:                           true,
		`{"mode":"allowlist","emails":["a@b.io"]}`: true,
		`garbage`: true,
	} {
		site := &apps.Site{App: &apps.App{AccessPolicy: json.RawMessage(policy)}}
		if got := protected(site); got != want {
			t.Errorf("protected(%s) = %v, want %v", policy, got, want)
		}
	}
}
