// Package sysapps serves hoard's own panels (console, admin) as "system
// apps": each is an app directory in the same shape tenant apps use —
// static files plus an optional api/ functions dir — embedded at build time.
// Panels talk to the core API over HTTP only, so they can later move onto
// the real app runtime and their own hostnames unchanged.
package sysapps

import (
	"embed"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
)

// dist/<name>/ is filled by `pnpm build` (scripts/embed-panels.mjs). Only a
// .gitkeep is committed, so `go build` works before the panels are built.
//
//go:embed all:dist
var dist embed.FS

// App serves one system app mounted at Prefix ("" for the host root).
type App struct {
	Name        string
	Prefix      string
	MediaOrigin string
	files       fs.FS
	built       bool
	proxy       http.Handler
}

// Load returns the embedded app, or a reverse proxy to devURL (a Vite dev
// server) when devURL is set, so `pnpm dev` keeps HMR behind one origin.
func Load(name, prefix, devURL string) (*App, error) {
	a := &App{Name: name, Prefix: prefix}
	if devURL != "" {
		u, err := url.Parse(devURL)
		if err != nil {
			return nil, err
		}
		a.proxy = httputil.NewSingleHostReverseProxy(u)
		return a, nil
	}
	sub, err := fs.Sub(dist, "dist/"+name)
	if err != nil {
		return nil, err
	}
	a.files = sub
	_, err = fs.Stat(sub, "index.html")
	a.built = err == nil
	return a, nil
}

// Dev reports whether the app is proxied to a dev server.
func (a *App) Dev() bool { return a.proxy != nil }

func (a *App) cspHeader() string {
	extra := ""
	if a.MediaOrigin != "" {
		extra = " " + a.MediaOrigin
	}
	return "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:" + extra + "; media-src 'self' blob:" + extra + "; " +
		"font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if a.proxy != nil {
		a.proxy.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(r.URL.Path, a.Prefix)), "/")

	// Tenant-app convention: api/ holds functions, never static files. The
	// runtime isn't built yet; panels have no functions.
	if rel == "api" || strings.HasPrefix(rel, "api/") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(`{"error":{"code":"no_runtime","message":"App functions are not available yet."}}`))
		return
	}
	if !a.built {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("The " + a.Name + " panel is not built into this binary. Run `pnpm build` and rebuild hoard.\n"))
		return
	}

	name := rel
	if name == "" || strings.HasSuffix(r.URL.Path, "/") {
		name = path.Join(name, "index.html")
	}
	f, err := fs.Stat(a.files, name)
	if err == nil && f.IsDir() {
		name = path.Join(name, "index.html")
		_, err = fs.Stat(a.files, name)
	}
	if err != nil {
		// SPA fallback for client routes; real missing assets stay 404.
		if path.Ext(rel) != "" {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}

	h := w.Header()
	if strings.HasPrefix(name, "assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	if strings.HasSuffix(name, ".html") {
		h.Set("Content-Security-Policy", a.cspHeader())
	}
	http.ServeFileFS(w, r, a.files, name)
}
