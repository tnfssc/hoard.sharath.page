package sysapps

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestServe(t *testing.T) {
	app := &App{Name: "admin", Prefix: "/admin", built: true, files: fstest.MapFS{
		"index.html":      {Data: []byte("<html>panel</html>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"theme-init.js":   {Data: []byte("x")},
		"api/should-hide": {Data: []byte("secret")},
	}}
	cases := []struct {
		path, method string
		status       int
		body, cache  string
	}{
		{"/admin/", "GET", 200, "panel", "no-cache"},
		{"/admin/users/usr_1", "GET", 200, "panel", "no-cache"},
		{"/admin/assets/app-1.js", "GET", 200, "console.log", "immutable"},
		{"/admin/theme-init.js", "GET", 200, "x", "no-cache"},
		{"/admin/assets/missing.js", "GET", 404, "", ""},
		{"/admin/api/should-hide", "GET", 501, "no_runtime", ""},
		{"/admin/../../etc/passwd", "GET", 400, "", ""}, // ServeFileFS refuses ".."
		{"/admin/", "POST", 405, "", ""},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.status {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, rec.Code, c.status)
		}
		if !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s body %q missing %q", c.path, rec.Body.String(), c.body)
		}
		if c.cache != "" && !strings.Contains(rec.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s cache %q, want %q", c.path, rec.Header().Get("Cache-Control"), c.cache)
		}
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/admin/", nil))
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Error("html served without CSP")
	}
}

func TestUnbuiltPanel(t *testing.T) {
	app := &App{Name: "console", files: fstest.MapFS{}}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "pnpm build") {
		t.Fatalf("unbuilt = %d %q", rec.Code, rec.Body.String())
	}
}
