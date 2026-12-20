// Package sysapps serves hoard's embedded SPA (or proxies to Vite in dev).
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

//go:embed all:dist
var dist embed.FS

// App serves the embedded web console (including /admin routes).
type App struct {
	MediaOrigin string
	files       fs.FS
	built       bool
	proxy       http.Handler
}

// Load returns the embedded console SPA, or a reverse proxy to devURL when set.
func Load(devURL string) (*App, error) {
	a := &App{}
	if devURL != "" {
		u, err := url.Parse(devURL)
		if err != nil {
			return nil, err
		}
		a.proxy = httputil.NewSingleHostReverseProxy(u)
		return a, nil
	}
	sub, err := fs.Sub(dist, "dist/console")
	if err != nil {
		return nil, err
	}
	a.files = sub
	_, err = fs.Stat(sub, "index.html")
	a.built = err == nil
	return a, nil
}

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
	if !a.built {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("The console is not built into this binary. Run `pnpm build` and rebuild hoard.\n"))
		return
	}

	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	name := rel
	if name == "" || strings.HasSuffix(r.URL.Path, "/") {
		name = path.Join(name, "index.html")
	}
	if f, err := fs.Stat(a.files, name); err == nil && f.IsDir() {
		name = path.Join(name, "index.html")
	}
	if _, err := fs.Stat(a.files, name); err != nil {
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
