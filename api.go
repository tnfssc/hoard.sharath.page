package main

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/mail"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed web
var webFS embed.FS

type apiError struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

var (
	errUnauth   = &apiError{http.StatusUnauthorized, "unauthenticated", "Sign in required."}
	errTooLarge = &apiError{http.StatusRequestEntityTooLarge, "too_large", "File or chunk exceeds the server upload limit."}
)

func errBad(code, msg string) error { return &apiError{http.StatusBadRequest, code, msg} }

type principal struct {
	User      userView
	Via       string
	SessionID string
}

type ctxKey struct{}

func principalOf(r *http.Request) *principal {
	p, _ := r.Context().Value(ctxKey{}).(*principal)
	return p
}

type uploadSession struct {
	UploadID     string `json:"uploadId"`
	UserID       string `json:"userId"`
	Filename     string `json:"filename"`
	ContentType  string `json:"contentType"`
	TTLSpec      string `json:"ttlSpec"`
	DeclaredSize int64  `json:"declaredSize"`
	ChunkSize    int64  `json:"chunkSize"`
	ExpiresAt    int64  `json:"expiresAt"`
}

type server struct {
	cfg       config
	st        *store
	filesRoot string
	limiter   *rateLimiter
	now       func() time.Time
	spa       http.Handler
}

func newServer(cfg config, st *store) (*server, error) {
	root := filepath.Join(cfg.DataDir, "files")
	for _, sub := range []string{"blobs", "tmp", "uploads"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o750); err != nil {
			return nil, err
		}
	}
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	mediaOrigin := ""
	if cfg.FilesDomain != "" {
		mediaOrigin = cfg.filesBaseURL()
	}
	return &server{
		cfg:       cfg,
		st:        st,
		filesRoot: root,
		limiter:   newLimiter(15, time.Minute),
		now:       time.Now,
		spa:       newSPAHandler(sub, mediaOrigin),
	}, nil
}

func (s *server) handler() http.Handler {
	apiMux := http.NewServeMux()
	route := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		method, p, _ := strings.Cut(pattern, " ")
		apiMux.HandleFunc(method+" "+apiPrefix+p, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				s.writeErr(w, r, err)
			}
		})
	}

	route("GET /config", s.handleConfig)
	route("POST /auth/sign-up", s.handleSignUp)
	route("POST /auth/sign-in", s.handleSignIn)
	route("POST /auth/sign-out", s.handleSignOut)
	route("GET /me", s.handleMe)
	route("PATCH /me/settings", s.handleUpdateSettings)
	route("GET /api-keys", s.handleListKeys)
	route("POST /api-keys", s.handleCreateKey)
	route("DELETE /api-keys/{id}", s.handleRevokeKey)

	route("GET /files", s.handleListFiles)
	route("PUT /files/upload/{filename}", s.handleUploadDirect)
	route("POST /files/uploads", s.handleChunkedInit)
	route("PUT /files/uploads/{id}/chunks/{index}", s.handleChunkedPut)
	route("POST /files/uploads/{id}/complete", s.handleChunkedComplete)
	route("DELETE /files/uploads/{id}", s.handleChunkedAbort)
	route("PATCH /files/{id}", s.handleUpdateExpiry)
	route("DELETE /files/{id}", s.handleDeleteFile)

	apiMux.HandleFunc(apiPrefix+"/", func(w http.ResponseWriter, r *http.Request) {
		s.writeErr(w, r, &apiError{http.StatusNotFound, "not_found", "Unknown API route."})
	})

	apiHandler := http.NewCrossOriginProtection().Handler(s.withAuth(apiMux))

	controlMux := http.NewServeMux()
	controlMux.Handle(apiPrefix+"/", apiHandler)
	controlMux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	controlMux.HandleFunc("GET /_hoard/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	controlMux.Handle("/_hoard/", http.NotFoundHandler())
	controlMux.Handle("/", s.spa)

	publicFiles := http.NewServeMux()
	publicFiles.HandleFunc("GET /f/{id}", s.servePublicFile)
	publicFiles.HandleFunc("GET /f/{id}/{filename...}", s.servePublicFile)

	controlWithFiles := http.NewServeMux()
	controlWithFiles.Handle("/f/", publicFiles)
	controlWithFiles.Handle("/", s.securityHeaders(controlMux))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := hostOnly(r.Host)
		if s.cfg.FilesDomain != "" && h == s.cfg.FilesDomain {
			if strings.HasPrefix(r.URL.Path, "/f/") {
				publicFiles.ServeHTTP(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}
		if h == s.cfg.ControlHost || r.URL.Path == "/healthz" || r.URL.Path == "/_hoard/healthz" {
			controlWithFiles.ServeHTTP(w, r)
			return
		}
		if _, err := netip.ParseAddr(h); err == nil {
			controlWithFiles.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
}

func (s *server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(), payment=(), usb=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if s.cfg.secure() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) cookieName() string {
	if s.cfg.secure() {
		return "__Host-hoard_session"
	}
	return "hoard_session"
}

func (s *server) setCookie(w http.ResponseWriter, token string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: token, Path: "/", Expires: exp,
		HttpOnly: true, Secure: s.cfg.secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.cfg.secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		authHdr := r.Header.Get("Authorization")
		if !safe && !strings.HasPrefix(authHdr, "Bearer ") && r.Header.Get(csrfHeader) == "" {
			s.writeErr(w, r, &apiError{http.StatusForbidden, "csrf", "Missing " + csrfHeader + " header."})
			return
		}
		w.Header().Set("Cache-Control", "no-store")

		var p *principal
		if authHdr != "" {
			tok, ok := parseBearer(authHdr)
			if !ok {
				s.writeErr(w, r, &apiError{http.StatusUnauthorized, "unauthenticated", "Invalid API key."})
				return
			}
			kh := hashToken(tok)
			var keyID string
			var u userRecord
			var found bool
			var needTouch bool
			nowMs := s.now().UnixMilli()
			s.st.read(func(d *stateData) {
				for _, k := range d.APIKeys {
					if k.KeyHash == kh {
						if usr, ok := d.Users[k.UserID]; ok {
							keyID, u, found = k.ID, usr, true
							needTouch = k.LastUsedAt == nil || nowMs-*k.LastUsedAt > time.Minute.Milliseconds()
						}
						break
					}
				}
			})
			if !found {
				s.writeErr(w, r, &apiError{http.StatusUnauthorized, "unauthenticated", "Invalid API key."})
				return
			}
			if needTouch {
				_ = s.st.write(func(d *stateData) error {
					if k, ok := d.APIKeys[keyID]; ok {
						k.LastUsedAt = &nowMs
						d.APIKeys[keyID] = k
					}
					return nil
				})
			}
			p = &principal{User: u.view(), Via: "api_key"}
		} else if c, err := r.Cookie(s.cookieName()); err == nil && c.Value != "" {
			now := s.now()
			nowMs := now.UnixMilli()
			sid := hashToken(c.Value)
			var sess sessionRecord
			var u userRecord
			var found bool
			s.st.read(func(d *stateData) {
				if sr, ok := d.Sessions[sid]; ok && sr.ExpiresAt > nowMs {
					if usr, ok := d.Users[sr.UserID]; ok {
						sess, u, found = sr, usr, true
					}
				}
			})
			if !found {
				s.clearCookie(w)
			} else {
				ttl := s.cfg.SessionTTL.Milliseconds()
				if sess.ExpiresAt-nowMs < ttl/2 {
					nextExp := nowMs + ttl
					_ = s.st.write(func(d *stateData) error {
						if sr, ok := d.Sessions[sid]; ok {
							sr.ExpiresAt = nextExp
							d.Sessions[sid] = sr
						}
						return nil
					})
					s.setCookie(w, c.Value, time.UnixMilli(nextExp))
				}
				p = &principal{User: u.view(), Via: "session", SessionID: sid}
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errBad("invalid", "Request body must be valid JSON: "+err.Error())
	}
	return nil
}

func (s *server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, errNotFound):
		ae = &apiError{http.StatusNotFound, "not_found", "Not found."}
	case errors.Is(err, errConflict):
		ae = &apiError{http.StatusConflict, "conflict", "Already exists."}
	default:
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		ae = &apiError{http.StatusInternalServerError, "internal", "Something went wrong. Try again."}
	}
	writeJSON(w, ae.Status, map[string]any{"error": ae})
}

func (s *server) handleConfig(w http.ResponseWriter, _ *http.Request) error {
	var n int
	s.st.read(func(d *stateData) { n = len(d.Users) })
	maxTTL := ""
	if s.cfg.MaxTTL > 0 {
		maxTTL = formatTTL(s.cfg.MaxTTL)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"signupMode":         s.cfg.SignupMode,
		"needsBootstrap":     n == 0,
		"defaultFileTtl":     s.cfg.DefaultTTLSpec,
		"maxFileTtl":         maxTTL,
		"allowNeverExpire":   s.cfg.AllowNeverExpire,
		"maxFileUploadBytes": s.cfg.MaxUploadBytes,
		"maxChunkBytes":      s.cfg.MaxChunkBytes,
		"chunkSizeBytes":     min(int64(defaultChunkBytes), s.cfg.MaxChunkBytes),
		"maxStorageBytes":    s.cfg.MaxStorageBytes,
	})
	return nil
}

func validEmail(e string) bool {
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && len(e) <= 254 && strings.Contains(e, "@")
}

func (s *server) handleSignUp(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &b); err != nil {
		return err
	}
	b.Name = strings.TrimSpace(b.Name)
	b.Email = strings.ToLower(strings.TrimSpace(b.Email))
	if b.Name == "" || utf8.RuneCountInString(b.Name) > 100 {
		return errBad("invalid", "Enter your name (up to 100 characters).")
	}
	if !validEmail(b.Email) {
		return errBad("invalid", "Enter a valid email address.")
	}
	if !s.limiter.allow("signup:"+clientIP(r, s.cfg.TrustedProxies), s.now()) {
		return &apiError{http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again."}
	}
	hash, err := hashPassword(b.Password)
	if err != nil {
		return errBad("invalid", err.Error())
	}
	now := s.now()
	u := userRecord{ID: newID("usr"), Email: b.Email, Name: b.Name, PasswordHash: hash, CreatedAt: now.UnixMilli()}
	tok := newToken()
	exp := now.Add(s.cfg.SessionTTL)
	if err := s.st.write(func(d *stateData) error {
		if len(d.Users) > 0 && s.cfg.SignupMode != "open" {
			return &apiError{http.StatusForbidden, "forbidden", "Sign-ups are closed on this server."}
		}
		for _, existing := range d.Users {
			if existing.Email == u.Email {
				return &apiError{http.StatusConflict, "conflict", "An account with this email already exists."}
			}
		}
		d.Users[u.ID] = u
		d.Sessions[hashToken(tok)] = sessionRecord{ID: hashToken(tok), UserID: u.ID, CreatedAt: now.UnixMilli(), ExpiresAt: exp.UnixMilli()}
		return nil
	}); err != nil {
		return err
	}
	s.setCookie(w, tok, exp)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u.view()})
	return nil
}

func (s *server) handleSignIn(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &b); err != nil {
		return err
	}
	b.Email = strings.ToLower(strings.TrimSpace(b.Email))
	if !s.limiter.allow("signin:"+clientIP(r, s.cfg.TrustedProxies)+":"+b.Email, s.now()) {
		return &apiError{http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again."}
	}
	var u userRecord
	var found bool
	s.st.read(func(d *stateData) {
		for _, usr := range d.Users {
			if usr.Email == b.Email {
				u, found = usr, true
				break
			}
		}
	})
	if !found {
		verifyPassword(dummyHash, b.Password)
		return &apiError{http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect."}
	}
	if !verifyPassword(u.PasswordHash, b.Password) {
		return &apiError{http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect."}
	}
	now := s.now()
	tok := newToken()
	exp := now.Add(s.cfg.SessionTTL)
	if err := s.st.write(func(d *stateData) error {
		d.Sessions[hashToken(tok)] = sessionRecord{ID: hashToken(tok), UserID: u.ID, CreatedAt: now.UnixMilli(), ExpiresAt: exp.UnixMilli()}
		return nil
	}); err != nil {
		return err
	}
	s.setCookie(w, tok, exp)
	writeJSON(w, http.StatusOK, map[string]any{"user": u.view()})
	return nil
}

func (s *server) handleSignOut(w http.ResponseWriter, r *http.Request) error {
	if p := principalOf(r); p != nil && p.SessionID != "" {
		_ = s.st.write(func(d *stateData) error {
			delete(d.Sessions, p.SessionID)
			return nil
		})
	}
	s.clearCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		writeJSON(w, http.StatusOK, map[string]any{"user": nil})
		return nil
	}
	var used int64
	s.st.read(func(_ *stateData) { used = s.st.storageUsedLocked(p.User.ID, s.now().UnixMilli()) })
	writeJSON(w, http.StatusOK, map[string]any{
		"user":         p.User,
		"via":          p.Via,
		"storageBytes": used,
		"limitBytes":   s.cfg.MaxStorageBytes,
	})
	return nil
}

func (s *server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	var b struct {
		DefaultFileTTL string `json:"defaultFileTtl"`
	}
	if err := decodeJSON(r, &b); err != nil {
		return err
	}
	spec := strings.TrimSpace(b.DefaultFileTTL)
	if spec != "" {
		_, norm, err := s.validateTTL(spec)
		if err != nil {
			return err
		}
		spec = norm
	}
	if err := s.st.write(func(d *stateData) error {
		u, ok := d.Users[p.User.ID]
		if !ok {
			return errNotFound
		}
		u.DefaultFileTTL = spec
		d.Users[p.User.ID] = u
		return nil
	}); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"defaultFileTtl": spec})
	return nil
}

func (s *server) handleListKeys(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	keys := []apiKeyView{}
	s.st.read(func(d *stateData) {
		for _, k := range d.APIKeys {
			if k.UserID == p.User.ID {
				keys = append(keys, apiKeyView{ID: k.ID, Name: k.Name, Prefix: k.Prefix, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt})
			}
		}
	})
	sort.Slice(keys, func(i, j int) bool { return keys[i].CreatedAt > keys[j].CreatedAt })
	writeJSON(w, http.StatusOK, map[string]any{"apiKeys": keys})
	return nil
}

func (s *server) handleCreateKey(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	if p.Via != "session" {
		return &apiError{http.StatusForbidden, "forbidden", "Create API keys from the web console."}
	}
	var b struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &b); err != nil {
		return err
	}
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || utf8.RuneCountInString(b.Name) > 100 {
		return errBad("invalid", "Name the key (up to 100 characters).")
	}
	raw := apiKeyPrefix + newToken()
	k := apiKeyRecord{
		ID: newID("key"), UserID: p.User.ID, Name: b.Name,
		Prefix: raw[:len(apiKeyPrefix)+6], KeyHash: hashToken(raw), CreatedAt: s.now().UnixMilli(),
	}
	if err := s.st.write(func(d *stateData) error {
		d.APIKeys[k.ID] = k
		return nil
	}); err != nil {
		return err
	}
	view := apiKeyView{ID: k.ID, Name: k.Name, Prefix: k.Prefix, CreatedAt: k.CreatedAt}
	writeJSON(w, http.StatusCreated, map[string]any{"apiKey": view, "key": raw})
	return nil
}

func (s *server) handleRevokeKey(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	id := r.PathValue("id")
	if err := s.st.write(func(d *stateData) error {
		k, ok := d.APIKeys[id]
		if !ok || k.UserID != p.User.ID {
			return errNotFound
		}
		delete(d.APIKeys, id)
		return nil
	}); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

// --- Files, chunked uploads, sweeper, public serving ---

func (s *server) blobPath(id string) string  { return filepath.Join(s.filesRoot, "blobs", id) }
func (s *server) uploadDir(id string) string { return filepath.Join(s.filesRoot, "uploads", id) }

func cleanFilename(raw string) string {
	s := strings.TrimSpace(raw)
	if i := strings.LastIndexAny(s, "/\\"); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '"' {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(strings.TrimSpace(b.String()), ".")
	if out == "" {
		return "file"
	}
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

func detectContentType(filename, headerCT string, head []byte) string {
	if ext := strings.ToLower(filepath.Ext(filename)); ext != "" {
		switch ext {
		case ".mp4", ".m4v":
			return "video/mp4"
		case ".webm":
			return "video/webm"
		case ".mov":
			return "video/quicktime"
		case ".mkv":
			return "video/x-matroska"
		case ".mp3":
			return "audio/mpeg"
		case ".wav":
			return "audio/wav"
		case ".m4a":
			return "audio/mp4"
		case ".ogg":
			return "audio/ogg"
		case ".webp":
			return "image/webp"
		case ".avif":
			return "image/avif"
		case ".svg":
			return "image/svg+xml"
		case ".md":
			return "text/markdown; charset=utf-8"
		case ".json":
			return "application/json; charset=utf-8"
		case ".csv":
			return "text/csv; charset=utf-8"
		}
		if ct := mime.TypeByExtension(ext); ct != "" {
			return ct
		}
	}
	if ct := strings.TrimSpace(headerCT); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/octet-stream") {
		if mt, _, err := mime.ParseMediaType(ct); err == nil && mt != "" {
			return ct
		}
	}
	if len(head) > 0 {
		return http.DetectContentType(head)
	}
	return "application/octet-stream"
}

func (s *server) validateTTL(spec string) (time.Duration, string, error) {
	d, err := parseTTL(spec)
	if err != nil {
		return 0, "", errBad("invalid_ttl", "Invalid expiry duration (use e.g. 1h, 24h, 3d, 7d, 30d, or never).")
	}
	if d == 0 {
		if !s.cfg.AllowNeverExpire {
			return 0, "", errBad("never_disabled", "Permanent uploads are disabled on this server.")
		}
		return 0, "never", nil
	}
	if s.cfg.MaxTTL > 0 && d > s.cfg.MaxTTL {
		return 0, "", errBad("ttl_too_long", fmt.Sprintf("Expiry exceeds server maximum (%s).", formatTTL(s.cfg.MaxTTL)))
	}
	return d, formatTTL(d), nil
}

func (s *server) resolveExpiry(userDefault, reqTTL string, now time.Time) (*int64, error) {
	spec := strings.TrimSpace(reqTTL)
	if spec == "" {
		spec = strings.TrimSpace(userDefault)
	}
	if spec == "" {
		spec = s.cfg.DefaultTTLSpec
	}
	d, _, err := s.validateTTL(spec)
	if err != nil {
		return nil, err
	}
	if d == 0 {
		return nil, nil
	}
	exp := now.Add(d).UnixMilli()
	return &exp, nil
}

func (s *server) spoolReader(r io.Reader, limit int64) (string, int64, string, []byte, error) {
	tmp, err := os.CreateTemp(filepath.Join(s.filesRoot, "tmp"), "stage-*")
	if err != nil {
		return "", 0, "", nil, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	h := sha256.New()
	var head []byte
	buf := make([]byte, 32*1024)
	var total int64
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > limit {
				_ = tmp.Close()
				return "", 0, "", nil, errTooLarge
			}
			if len(head) < 512 {
				head = append(head, buf[:min(n, 512-len(head))]...)
			}
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				_ = tmp.Close()
				return "", 0, "", nil, werr
			}
			_, _ = h.Write(buf[:n])
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = tmp.Close()
			var mbe *http.MaxBytesError
			if errors.As(rerr, &mbe) {
				return "", 0, "", nil, errTooLarge
			}
			return "", 0, "", nil, rerr
		}
	}
	if err := tmp.Close(); err != nil {
		return "", 0, "", nil, err
	}
	cleanup = false
	return tmpPath, total, hex.EncodeToString(h.Sum(nil)), head, nil
}

func (s *server) commitStaged(userID, filename, ct string, size int64, sum string, exp *int64, tmpPath string, now time.Time) (*fileRecord, error) {
	id := randomFileID()
	dest := s.blobPath(id)
	moved := false
	defer func() {
		if !moved {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := os.Rename(tmpPath, dest); err != nil {
		return nil, err
	}
	moved = true

	rec := fileRecord{
		ID: id, UserID: userID, Filename: filename, ContentType: ct,
		Size: size, SHA256: sum, ExpiresAt: exp, CreatedAt: now.UnixMilli(),
	}
	if err := s.st.write(func(d *stateData) error {
		if s.cfg.MaxStorageBytes > 0 && s.st.storageUsedLocked(userID, now.UnixMilli())+size > s.cfg.MaxStorageBytes {
			return &apiError{http.StatusInsufficientStorage, "quota_exceeded", "Storage limit exceeded. Delete old files to free space."}
		}
		d.Files[id] = rec
		return nil
	}); err != nil {
		_ = os.Remove(dest)
		return nil, err
	}
	out := rec
	out.UserID = ""
	out.URL = s.cfg.fileURL(out.ID, out.Filename)
	return &out, nil
}

func (s *server) loadUploadSession(userID, uploadID string) (*uploadSession, string, error) {
	if !strings.HasPrefix(uploadID, "upl_") || strings.ContainsAny(uploadID, "/\\.") {
		return nil, "", errNotFound
	}
	dir := s.uploadDir(uploadID)
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", errNotFound
		}
		return nil, "", err
	}
	var sess uploadSession
	if err := json.Unmarshal(raw, &sess); err != nil {
		return nil, "", errNotFound
	}
	if sess.UserID != userID {
		return nil, "", errNotFound
	}
	if sess.ExpiresAt <= s.now().UnixMilli() {
		_ = os.RemoveAll(dir)
		return nil, "", errNotFound
	}
	return &sess, dir, nil
}

func writeUploadRes(w http.ResponseWriter, r *http.Request, f *fileRecord) {
	if r.URL.Query().Get("format") == "text" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, f.URL+"\n")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"file": f})
}

func (s *server) handleListFiles(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	files, used := s.st.listFiles(p.User.ID, s.now().UnixMilli(), s.cfg.fileURL)
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "storageBytes": used, "limitBytes": s.cfg.MaxStorageBytes})
	return nil
}

func (s *server) handleUploadDirect(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	if r.ContentLength > s.cfg.MaxChunkBytes {
		return errTooLarge
	}
	now := s.now()
	exp, err := s.resolveExpiry(p.User.DefaultFileTTL, r.URL.Query().Get("ttl"), now)
	if err != nil {
		return err
	}
	name := cleanFilename(r.PathValue("filename"))
	tmpPath, size, sum, head, err := s.spoolReader(http.MaxBytesReader(w, r.Body, s.cfg.MaxChunkBytes), s.cfg.MaxChunkBytes)
	if err != nil {
		return err
	}
	f, err := s.commitStaged(p.User.ID, name, detectContentType(name, r.Header.Get("Content-Type"), head), size, sum, exp, tmpPath, now)
	if err != nil {
		return err
	}
	writeUploadRes(w, r, f)
	return nil
}

func (s *server) handleChunkedInit(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	var b struct {
		Filename    string `json:"filename"`
		Size        int64  `json:"size"`
		ContentType string `json:"contentType"`
		TTL         string `json:"ttl"`
	}
	if err := decodeJSON(r, &b); err != nil {
		return err
	}
	if b.Size < 0 {
		return errBad("invalid", "File size must be non-negative.")
	}
	if b.Size > s.cfg.MaxUploadBytes {
		return errTooLarge
	}
	now := s.now()
	if _, err := s.resolveExpiry(p.User.DefaultFileTTL, b.TTL, now); err != nil {
		return err
	}
	if s.cfg.MaxStorageBytes > 0 && b.Size > 0 {
		var over bool
		s.st.read(func(_ *stateData) {
			over = s.st.storageUsedLocked(p.User.ID, now.UnixMilli())+b.Size > s.cfg.MaxStorageBytes
		})
		if over {
			return &apiError{http.StatusInsufficientStorage, "quota_exceeded", "Storage limit exceeded. Delete old files to free space."}
		}
	}
	sess := uploadSession{
		UploadID: "upl_" + randomFileID() + randomFileID(), UserID: p.User.ID,
		Filename: cleanFilename(b.Filename), ContentType: strings.TrimSpace(b.ContentType),
		TTLSpec: strings.TrimSpace(b.TTL), DeclaredSize: b.Size,
		ChunkSize: min(int64(defaultChunkBytes), s.cfg.MaxChunkBytes),
		ExpiresAt: now.Add(uploadSessionTTL).UnixMilli(),
	}
	dir := s.uploadDir(sess.UploadID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	data, _ := json.Marshal(sess)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), data, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]any{"uploadId": sess.UploadID, "chunkSize": sess.ChunkSize, "expiresAt": sess.ExpiresAt})
	return nil
}

func (s *server) handleChunkedPut(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	idx, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || idx < 0 || idx >= maxChunkCount {
		return errBad("invalid", "Chunk index out of range.")
	}
	if r.ContentLength > s.cfg.MaxChunkBytes {
		return errTooLarge
	}
	_, dir, err := s.loadUploadSession(p.User.ID, r.PathValue("id"))
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".chunk-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	n, err := io.Copy(tmp, io.LimitReader(http.MaxBytesReader(w, r.Body, s.cfg.MaxChunkBytes), s.cfg.MaxChunkBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return errTooLarge
		}
		return err
	}
	if n > s.cfg.MaxChunkBytes {
		return errTooLarge
	}
	if err := os.Rename(tmpName, filepath.Join(dir, fmt.Sprintf("chunk-%06d", idx))); err != nil {
		return err
	}
	cleanup = false
	writeJSON(w, http.StatusOK, map[string]any{"index": idx, "bytes": n})
	return nil
}

func (s *server) handleChunkedComplete(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	var b struct {
		Chunks int `json:"chunks"`
	}
	if err := decodeJSON(r, &b); err != nil {
		return err
	}
	if b.Chunks <= 0 || b.Chunks > maxChunkCount {
		return errBad("invalid", "Chunk count out of range.")
	}
	sess, dir, err := s.loadUploadSession(p.User.ID, r.PathValue("id"))
	if err != nil {
		return err
	}
	readers := make([]io.Reader, 0, b.Chunks)
	opened := make([]*os.File, 0, b.Chunks)
	defer func() {
		for _, f := range opened {
			_ = f.Close()
		}
	}()
	for i := 0; i < b.Chunks; i++ {
		fp, err := os.Open(filepath.Join(dir, fmt.Sprintf("chunk-%06d", i)))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return errBad("missing_chunk", fmt.Sprintf("Missing chunk %d of %d.", i, b.Chunks))
			}
			return err
		}
		opened = append(opened, fp)
		readers = append(readers, fp)
	}
	tmpPath, total, sum, head, err := s.spoolReader(io.MultiReader(readers...), s.cfg.MaxUploadBytes)
	if err != nil {
		return err
	}
	now := s.now()
	exp, err := s.resolveExpiry(p.User.DefaultFileTTL, sess.TTLSpec, now)
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	f, err := s.commitStaged(p.User.ID, sess.Filename, detectContentType(sess.Filename, sess.ContentType, head), total, sum, exp, tmpPath, now)
	if err != nil {
		return err
	}
	_ = os.RemoveAll(dir)
	writeUploadRes(w, r, f)
	return nil
}

func (s *server) handleChunkedAbort(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	_, dir, err := s.loadUploadSession(p.User.ID, r.PathValue("id"))
	if err != nil {
		return err
	}
	_ = os.RemoveAll(dir)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func (s *server) handleUpdateExpiry(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	var b struct {
		TTL string `json:"ttl"`
	}
	if err := decodeJSON(r, &b); err != nil {
		return err
	}
	d, _, err := s.validateTTL(b.TTL)
	if err != nil {
		return err
	}
	now := s.now()
	var exp *int64
	if d > 0 {
		v := now.Add(d).UnixMilli()
		exp = &v
	}
	id := r.PathValue("id")
	var updated fileRecord
	if err := s.st.write(func(d *stateData) error {
		f, ok := d.Files[id]
		if !ok || f.UserID != p.User.ID {
			return errNotFound
		}
		f.ExpiresAt = exp
		d.Files[id] = f
		updated = f
		return nil
	}); err != nil {
		return err
	}
	updated.UserID = ""
	updated.URL = s.cfg.fileURL(updated.ID, updated.Filename)
	writeJSON(w, http.StatusOK, map[string]any{"file": updated})
	return nil
}

func (s *server) handleDeleteFile(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	id := r.PathValue("id")
	if err := s.st.write(func(d *stateData) error {
		f, ok := d.Files[id]
		if !ok || f.UserID != p.User.ID {
			return errNotFound
		}
		delete(d.Files, id)
		return nil
	}); err != nil {
		return err
	}
	_ = os.Remove(s.blobPath(id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func (s *server) sweep() {
	nowMs := s.now().UnixMilli()
	var expiredIDs []string
	_ = s.st.write(func(d *stateData) error {
		for id, f := range d.Files {
			if f.ExpiresAt != nil && *f.ExpiresAt <= nowMs {
				delete(d.Files, id)
				expiredIDs = append(expiredIDs, id)
			}
		}
		for sid, sess := range d.Sessions {
			if sess.ExpiresAt <= nowMs {
				delete(d.Sessions, sid)
			}
		}
		return nil
	})
	for _, id := range expiredIDs {
		_ = os.Remove(s.blobPath(id))
	}
	if entries, err := os.ReadDir(filepath.Join(s.filesRoot, "uploads")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(s.filesRoot, "uploads", e.Name())
			raw, rerr := os.ReadFile(filepath.Join(dir, "meta.json"))
			var sess uploadSession
			if rerr != nil || json.Unmarshal(raw, &sess) != nil || sess.ExpiresAt <= nowMs {
				_ = os.RemoveAll(dir)
			}
		}
	}
}

func (s *server) runSweeper(ctx context.Context, every time.Duration) {
	s.sweep()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweep()
		}
	}
}

func isScriptable(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(ct))
	}
	switch mt {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml", "application/javascript", "text/javascript":
		return true
	}
	return strings.HasSuffix(mt, "+xml")
}

func isSafeInline(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	if strings.HasPrefix(mt, "video/") || strings.HasPrefix(mt, "audio/") {
		return true
	}
	if strings.HasPrefix(mt, "image/") && mt != "image/svg+xml" {
		return true
	}
	switch mt {
	case "application/pdf", "text/plain", "text/markdown", "text/csv", "application/json":
		return true
	}
	return false
}

func (s *server) servePublicFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if len(id) < 6 || len(id) > 32 || strings.ContainsAny(id, "/\\.") {
		http.NotFound(w, r)
		return
	}
	if s.cfg.FilesDomain != "" && hostOnly(r.Host) != s.cfg.FilesDomain {
		target := s.cfg.filesBaseURL() + r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	var f fileRecord
	var found bool
	s.st.read(func(d *stateData) {
		f, found = d.Files[id]
	})
	if !found || (f.ExpiresAt != nil && *f.ExpiresAt <= s.now().UnixMilli()) {
		http.NotFound(w, r)
		return
	}
	fp, err := os.Open(s.blobPath(f.ID))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer fp.Close()

	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("Content-Type", f.ContentType)
	if f.SHA256 != "" {
		h.Set("ETag", `"`+f.SHA256+`"`)
	}
	if r.URL.Query().Get("download") == "1" {
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Filename}))
	} else if s.cfg.FilesDomain == "" {
		if isScriptable(f.ContentType) {
			h.Set("Content-Security-Policy", "sandbox")
			h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": f.Filename}))
		} else if isSafeInline(f.ContentType) {
			h.Set("Content-Security-Policy", "default-src 'none'; media-src 'self'; img-src 'self'; style-src 'unsafe-inline'")
			h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": f.Filename}))
		} else {
			h.Set("Content-Security-Policy", "sandbox")
			h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Filename}))
		}
	} else {
		h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": f.Filename}))
	}
	http.ServeContent(w, r, f.Filename, time.UnixMilli(f.CreatedAt), fp)
}

func newSPAHandler(dist fs.FS, mediaOrigin string) http.Handler {
	imgSrc := "'self' data: blob:"
	mediaSrc := "'self' blob:"
	if mediaOrigin != "" {
		imgSrc += " " + mediaOrigin
		mediaSrc += " " + mediaOrigin
	}
	csp := "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src " + imgSrc + "; media-src " + mediaSrc + "; font-src 'self'; " +
		"connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
	indexHTML, _ := fs.ReadFile(dist, "index.html")
	fileSrv := http.FileServerFS(dist)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp)
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if info, err := fs.Stat(dist, p); err == nil && !info.IsDir() {
				w.Header().Set("Cache-Control", "no-cache")
				fileSrv.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexHTML)
	})
}
