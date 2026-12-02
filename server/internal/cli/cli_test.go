package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/dataplane"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

func TestParseArgs(t *testing.T) {
	spec := flagSpec{"app": true, "create": false, "name": true}
	cases := []struct {
		args  []string
		flags map[string]string
		pos   []string
		err   string
	}{
		{[]string{"./app", "--app", "todo", "--create"}, map[string]string{"app": "todo", "create": "true"}, []string{"./app"}, ""},
		{[]string{"--app=todo", "dir"}, map[string]string{"app": "todo"}, []string{"dir"}, ""},
		{[]string{"-create", "dir", "--", "--app"}, map[string]string{"create": "true"}, []string{"dir", "--app"}, ""},
		{[]string{"-"}, map[string]string{}, []string{"-"}, ""},
		{[]string{"--app"}, nil, nil, "needs a value"},
		{[]string{"--create=yes"}, nil, nil, "takes no value"},
		{[]string{"--nope"}, nil, nil, "unknown flag"},
	}
	for _, c := range cases {
		f, pos, err := parseArgs(c.args, spec)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%v: err = %v, want %q", c.args, err, c.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(f, c.flags) || !reflect.DeepEqual(pos, c.pos) {
			t.Errorf("%v: got %v %v %v", c.args, f, pos, err)
		}
	}
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"hoard.example.com":                       "https://hoard.example.com",
		"http://localhost:3000/":                  "http://localhost:3000",
		"https://h.example.com/_hoard/api/v1/":    "https://h.example.com",
		"https://h.example.com/sub?x=1#frag":      "https://h.example.com/sub",
		"  http://127.0.0.1:8080/_hoard/api/v1  ": "http://127.0.0.1:8080",
	} {
		if got, err := normalizeURL(in); err != nil || got != want {
			t.Errorf("normalizeURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := normalizeURL("ftp://x"); err == nil {
		t.Error("ftp URL accepted")
	}
}

// harness runs a real core API + data plane (no function runtime) and the
// CLI against it.
type harness struct {
	t      *testing.T
	srv    *httptest.Server
	key    string
	env    map[string]string
	stdout bytes.Buffer
	stderr bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	conn, err := db.Open(ctx, db.DriverSQLite, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	cfg, err := config.Load(func(k string) string {
		return map[string]string{"DATA_DIR": dir, "BASE_URL": "http://localhost:3999", "APPS_DOMAIN": "apps.test"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(conn)
	core := api.New(cfg, st)
	dp, err := dataplane.Setup(ctx, cfg, st, core)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); dp.Close() }) // Close waits for loops that stop on ctx
	mux := http.NewServeMux()
	mux.Handle(api.Prefix+"/", core.Handler())
	srv := httptest.NewServer(dp.Handler(mux))
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}
	post := func(path, body string) map[string]any {
		req, _ := http.NewRequest("POST", srv.URL+api.Prefix+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Hoard-CSRF", "1")
		res, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		json.NewDecoder(res.Body).Decode(&out)
		if res.StatusCode >= 300 {
			t.Fatalf("%s: %d %v", path, res.StatusCode, out)
		}
		return out
	}
	post("/auth/sign-up", `{"name":"A","email":"a@example.com","password":"correct horse battery"}`)
	post("/orgs", `{"name":"Acme","slug":"acme"}`)
	key := post("/org/api-keys", `{"name":"cli"}`)["key"].(string)
	return &harness{t: t, srv: srv, key: key, env: map[string]string{"HOARD_CONFIG": filepath.Join(dir, "cfg", "config.json")}}
}

func (h *harness) run(stdin string, args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	return Main(args, Env{Stdout: &h.stdout, Stderr: &h.stderr, Stdin: strings.NewReader(stdin),
		Getenv: func(k string) string { return h.env[k] }, Version: "test"})
}

func (h *harness) must(want int, args ...string) map[string]any {
	h.t.Helper()
	if code := h.run("", args...); code != want {
		h.t.Fatalf("hoard %v: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, want, h.stdout.String(), h.stderr.String())
	}
	var out map[string]any
	if strings.Contains(strings.Join(args, " "), "--json") {
		if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
			h.t.Fatalf("hoard %v: stdout is not JSON: %v\n%s", args, err, h.stdout.String())
		}
	}
	return out
}

// appGet fetches a path from an app host through the gateway.
func (h *harness) appGet(label, path string) (int, string) {
	req, _ := http.NewRequest("GET", h.srv.URL+path, nil)
	req.Host = label + ".acme.apps.test"
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		full := filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIAgainstServer(t *testing.T) {
	h := newHarness(t)

	// Not logged in yet.
	if code := h.run("", "apps", "list"); code != ExitAuth || !strings.Contains(h.stderr.String(), "hoard login") {
		t.Fatalf("apps before login: %d %s", code, h.stderr.String())
	}
	// Bad key is rejected before anything is saved.
	if code := h.run("", "login", "--url", h.srv.URL, "--token", "hrd_nope"); code != ExitAuth {
		t.Fatalf("bad key: exit %d %s", code, h.stderr.String())
	}
	// Token on stdin; the config file is private.
	if code := h.run(h.key+"\n", "login", "--url", h.srv.URL); code != 0 {
		t.Fatalf("login: %d %s", code, h.stderr.String())
	}
	if st, err := os.Stat(h.env["HOARD_CONFIG"]); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("config perms: %v %v", st, err)
	}
	me := h.must(0, "whoami", "--json")
	if me["email"] != "a@example.com" {
		t.Fatalf("whoami: %v", me)
	}

	app := t.TempDir()
	writeFiles(t, app, map[string]string{
		"index.html":   "<h1>v1</h1>",
		"api/todos.js": "import { json } from './_lib.js';\nexport default () => json([]);",
		"api/_lib.js":  "export const json = (d) => Response.json(d);",
	})
	// Invalid bundle: nothing uploaded, exit 3, report in JSON.
	writeFiles(t, app, map[string]string{"api/bad.js": "import x from 'lodash';\nexport default () => x;"})
	bad := h.must(ExitInvalid, "deploy", app, "--app", "todo", "--create", "--json")
	if !strings.Contains(h.stdout.String(), "bare_import") || bad["ok"] != false {
		t.Fatalf("invalid deploy output: %s", h.stdout.String())
	}
	os.Remove(filepath.Join(app, "api/bad.js"))

	// Unknown app without --create.
	h.must(ExitNotFound, "deploy", app, "--app", "todo")

	dep := h.must(0, "deploy", app, "--app", "todo", "--create", "--json")
	if dep["url"] != "http://todo.acme.apps.test:3999/" || dep["created"] != true {
		t.Fatalf("deploy: %v", dep)
	}
	if fns := dep["functions"].([]any); len(fns) != 1 || fns[0] != "/api/todos" {
		t.Fatalf("functions: %v", fns)
	}
	if code, body := h.appGet("todo", "/"); code != 200 || body != "<h1>v1</h1>" {
		t.Fatalf("served: %d %q", code, body)
	}
	// .hoard.json remembers the app; the second deploy needs no --app.
	if b, _ := os.ReadFile(filepath.Join(app, ".hoard.json")); !strings.Contains(string(b), `"app": "todo"`) {
		t.Fatalf(".hoard.json: %s", b)
	}
	h.must(0, "deploy", app)
	if !strings.Contains(h.stdout.String(), "Deployed todo") {
		t.Fatalf("redeploy output: %s", h.stdout.String())
	}

	// Label taken (by this org) -> conflict when creating explicitly.
	h.must(ExitConflict, "apps", "create", "todo")

	// Single-file update, then validation of a put.
	writeFiles(t, app, map[string]string{"index.html": "<h1>v2</h1>"})
	h.must(0, "put", "todo", "index.html", filepath.Join(app, "index.html"))
	if _, body := h.appGet("todo", "/"); body != "<h1>v2</h1>" {
		t.Fatalf("after put: %q", body)
	}
	writeFiles(t, app, map[string]string{"api/x.js": "import { z } from './nope.js';\nexport default () => z;"})
	h.must(ExitInvalid, "put", "todo", "api/x.js", filepath.Join(app, "api/x.js"))
	h.must(ExitUsage, "put", "todo", "../etc/passwd", filepath.Join(app, "index.html"))

	list := h.must(0, "deployments", "todo", "--json")
	if n := len(list["deployments"].([]any)); n != 3 {
		t.Fatalf("deployments: %d", n)
	}
	h.must(0, "rollback", "todo")
	if _, body := h.appGet("todo", "/"); body != "<h1>v1</h1>" {
		t.Fatalf("after rollback: %q", body)
	}
	h.must(0, "rm", "todo", "index.html")
	if code, _ := h.appGet("todo", "/"); code != 404 {
		t.Fatalf("after rm: %d", code)
	}
	h.must(ExitNotFound, "rm", "todo", "missing.html")
	h.must(ExitNotFound, "rollback", "nope")

	apps := h.must(0, "apps", "--json")
	if len(apps["apps"].([]any)) != 1 {
		t.Fatalf("apps: %v", apps)
	}
	h.must(0, "usage", "--json")
	pol := h.must(0, "access", "todo", "allowlist", "--emails", "ana@example.com,@example.org", "--json")
	if !strings.Contains(h.stdout.String(), "ana@example.com") || pol["ok"] != true {
		t.Fatalf("access: %s", h.stdout.String())
	}
	h.must(ExitUsage, "access", "todo", "allowlist")
	h.must(0, "access", "todo", "public")
	h.must(ExitUsage, "apps", "delete", "todo")
	h.must(0, "apps", "delete", "todo", "--yes")
	if code, _ := h.appGet("todo", "/"); code != 404 {
		t.Fatalf("deleted app still served: %d", code)
	}

	// Env overrides the stored login.
	h.env["HOARD_TOKEN"] = "hrd_revoked"
	h.must(ExitAuth, "apps")
	delete(h.env, "HOARD_TOKEN")

	// Wrong URL (not a hoard API) gets a clear message naming the env var.
	h.env["HOARD_URL"] = h.srv.URL + "/somewhere"
	if code := h.run("", "apps"); code == 0 || !strings.Contains(h.stderr.String(), "control plane") ||
		!strings.Contains(h.stderr.String(), "HOARD_URL="+h.srv.URL+"/somewhere from the environment") {
		t.Fatalf("wrong URL: %d %s", code, h.stderr.String())
	}
	delete(h.env, "HOARD_URL")

	// A stale token from the old file host (a JWT) is never sent: with a
	// stored login both variables are ignored, without one it's an error.
	h.env["HOARD_TOKEN"] = "eyJhbGciOi.x.y"
	h.env["HOARD_URL"] = "https://old-host.invalid"
	if code := h.run("", "apps"); code != 0 || !strings.Contains(h.stderr.String(), "ignoring HOARD_URL/HOARD_TOKEN") {
		t.Fatalf("legacy env with stored login: %d %s", code, h.stderr.String())
	}
	delete(h.env, "HOARD_URL")
	cfgPath := h.env["HOARD_CONFIG"]
	h.env["HOARD_CONFIG"] = cfgPath + ".missing"
	if code := h.run("", "apps"); code != ExitAuth || !strings.Contains(h.stderr.String(), "old hoard file host") {
		t.Fatalf("legacy token without login: %d %s", code, h.stderr.String())
	}
	h.env["HOARD_CONFIG"] = cfgPath
	// Piped stdin beats the environment at login.
	if code := h.run(h.key+"\n", "login", "--url", h.srv.URL); code != 0 {
		t.Fatalf("login with stale env: %d %s", code, h.stderr.String())
	}
	// A real hrd_ key in the env does override the login, and login says so.
	h.env["HOARD_TOKEN"] = "hrd_other"
	if code := h.run(h.key+"\n", "login", "--url", h.srv.URL); code != 0 || !strings.Contains(h.stderr.String(), "HOARD_TOKEN set in the environment override") {
		t.Fatalf("login shadowed by env: %d %s", code, h.stderr.String())
	}
}
