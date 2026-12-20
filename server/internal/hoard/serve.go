package hoard

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

//go:embed all:dist
var spaDist embed.FS

func (s *Server) servePublicFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(id) {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	var f File
	var exp sql.NullInt64
	err := s.db.sql.QueryRowContext(r.Context(), `SELECT id, filename, content_type, size, sha256, expires_at, created_at FROM files WHERE id = ?`, id).
		Scan(&f.ID, &f.Filename, &f.ContentType, &f.Size, &f.SHA256, &exp, &f.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) || (exp.Valid && exp.Int64 <= s.now().UnixMilli()) {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	if exp.Valid {
		f.ExpiresAt = &exp.Int64
	}
	f.URL = s.cfg.FileURL(f.ID, f.Filename)

	if s.cfg.FilesDomain != "" && hostOnly(r.Host) != s.cfg.FilesDomain {
		target := f.URL
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}

	fp, err := os.Open(s.blobPath(f.ID))
	if err != nil {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	defer fp.Close()
	info, err := fp.Stat()
	if err != nil {
		http.Error(w, "Could not read file.", http.StatusInternalServerError)
		return
	}

	h := w.Header()
	h.Set("Content-Type", f.ContentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("X-Robots-Tag", "noindex, nofollow")

	disp := "inline"
	if r.URL.Query().Get("download") == "1" {
		disp = "attachment"
	}
	if s.cfg.FilesDomain == "" {
		mt := mediaBaseType(f.ContentType)
		if isSafeInlineMedia(mt) {
			if mt == "application/pdf" {
				h.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; style-src 'unsafe-inline'")
			} else {
				h.Set("Content-Security-Policy", "default-src 'none'; media-src 'self'; img-src 'self'; style-src 'unsafe-inline'")
			}
		} else {
			h.Set("Content-Security-Policy", "sandbox")
			if mt != "text/html" && mt != "image/svg+xml" {
				disp = "attachment"
			}
		}
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": f.Filename}))
	if len(f.SHA256) >= 32 {
		h.Set("ETag", fmt.Sprintf(`"%s"`, f.SHA256[:32]))
	}
	if f.ExpiresAt == nil {
		h.Set("Cache-Control", "public, max-age=3600")
	} else if time.Until(time.UnixMilli(*f.ExpiresAt)) > 5*time.Minute {
		h.Set("Cache-Control", "public, max-age=300")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, f.Filename, info.ModTime(), fp)
}

func mediaBaseType(ct string) string {
	if mt, _, err := mime.ParseMediaType(ct); err == nil {
		return strings.ToLower(mt)
	}
	return strings.ToLower(strings.TrimSpace(ct))
}

func isSafeInlineMedia(mt string) bool {
	if strings.HasPrefix(mt, "video/") || strings.HasPrefix(mt, "audio/") {
		return true
	}
	switch mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/heic", "image/heif", "image/x-icon", "image/bmp",
		"application/pdf", "text/plain", "text/markdown", "text/csv", "application/json":
		return true
	}
	return false
}

func newSPAHandler(devURL, mediaOrigin string) (http.Handler, error) {
	if devURL != "" {
		u, err := url.Parse(devURL)
		if err != nil {
			return nil, err
		}
		return httputil.NewSingleHostReverseProxy(u), nil
	}
	sub, err := fs.Sub(spaDist, "dist")
	if err != nil {
		return nil, err
	}
	_, statErr := fs.Stat(sub, "index.html")
	built := statErr == nil
	extra := ""
	if mediaOrigin != "" {
		extra = " " + mediaOrigin
	}
	csp := "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:" + extra + "; media-src 'self' blob:" + extra + "; " +
		"font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !built {
			http.Error(w, "Console is not built into this binary. Run `pnpm build`.", http.StatusServiceUnavailable)
			return
		}
		rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		name := rel
		if name == "" || strings.HasSuffix(r.URL.Path, "/") {
			name = path.Join(name, "index.html")
		}
		if info, err := fs.Stat(sub, name); err == nil && info.IsDir() {
			name = path.Join(name, "index.html")
		}
		if _, err := fs.Stat(sub, name); err != nil {
			if path.Ext(rel) != "" {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if strings.HasSuffix(name, ".html") {
			w.Header().Set("Content-Security-Policy", csp)
		}
		http.ServeFileFS(w, r, sub, name)
	}), nil
}
