package files

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/store"
)

// PublicHandler returns an http.Handler serving GET/HEAD /f/{id} and
// /f/{id}/{filename...}. If dedicatedDomain is non-empty and the request arrived
// on another host (e.g. the control host), it redirects to the dedicated origin
// so untrusted files never share the console's session cookies.
func (s *Service) PublicHandler(dedicatedDomain string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /f/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.servePublic(w, r, dedicatedDomain)
	})
	mux.HandleFunc("GET /f/{id}/{filename...}", func(w http.ResponseWriter, r *http.Request) {
		s.servePublic(w, r, dedicatedDomain)
	})
	return mux
}

func reqHostname(hostport string) string {
	h := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
}

func (s *Service) servePublic(w http.ResponseWriter, r *http.Request, dedicatedDomain string) {
	id := r.PathValue("id")
	f, blob, err := s.GetPublic(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}

	// Redirect to the dedicated files origin when configured and requested via another host.
	if dedicatedDomain != "" && reqHostname(r.Host) != dedicatedDomain {
		target := f.URL
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}

	fp, err := os.Open(blob)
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

	download := r.URL.Query().Get("download") == "1"
	dispType := "inline"
	if download {
		dispType = "attachment"
	}

	// Same-origin cookie protection: when served on the control host (no
	// dedicated FILES_DOMAIN), scriptable documents (HTML, SVG, XML, JS) MUST
	// be sandboxed into a unique opaque origin without scripts so they can
	// never issue authenticated requests to /_hoard/api/v1.
	onControlOrigin := dedicatedDomain == ""
	if onControlOrigin {
		if isSafeInlineMedia(f.ContentType) {
			h.Set("Content-Security-Policy", safeMediaCSP(f.ContentType))
		} else {
			h.Set("Content-Security-Policy", "sandbox")
			if !isViewableSandboxed(f.ContentType) {
				dispType = "attachment"
			}
		}
	}

	h.Set("Content-Disposition", mime.FormatMediaType(dispType, map[string]string{"filename": f.Filename}))
	if f.SHA256 != "" {
		h.Set("ETag", fmt.Sprintf(`"%s"`, f.SHA256[:32]))
	}
	if f.ExpiresAt == nil {
		h.Set("Cache-Control", "public, max-age=3600")
	} else {
		rem := time.Until(time.UnixMilli(*f.ExpiresAt))
		if rem > 5*time.Minute {
			h.Set("Cache-Control", "public, max-age=300")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
	}

	http.ServeContent(w, r, f.Filename, info.ModTime(), fp)
}

func mediaBaseType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(ct))
	}
	return strings.ToLower(mt)
}

// isSafeInlineMedia reports whether browsers cannot execute JavaScript in ct
// when X-Content-Type-Options: nosniff is set.
func isSafeInlineMedia(ct string) bool {
	mt := mediaBaseType(ct)
	if strings.HasPrefix(mt, "video/") || strings.HasPrefix(mt, "audio/") {
		return true
	}
	switch mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif",
		"image/heic", "image/heif", "image/x-icon", "image/bmp",
		"application/pdf", "text/plain", "text/markdown", "text/csv", "application/json":
		return true
	}
	return false
}

func safeMediaCSP(ct string) string {
	if mediaBaseType(ct) == "application/pdf" {
		return "default-src 'none'; object-src 'self'; style-src 'unsafe-inline'"
	}
	return "default-src 'none'; media-src 'self'; img-src 'self'; style-src 'unsafe-inline'"
}

func isViewableSandboxed(ct string) bool {
	switch mediaBaseType(ct) {
	case "text/html", "image/svg+xml":
		return true
	}
	return false
}

// WritePlainNotFound writes a simple 404 for unknown hosts/paths on dedicated files domains.
func WritePlainNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "Not found.\n")
}
