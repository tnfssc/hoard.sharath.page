package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const APIPrefix = "/_hoard/api/v1"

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

type Server struct {
	cfg                    Config
	db                     *DB
	filesRoot              string
	limiter                *rateLimiter
	now                    func() time.Time
	spa                    http.Handler
	oauthHTTP              *http.Client
	googleAuthEndpoint     string
	googleTokenEndpoint    string
	googleUserInfoEndpoint string
}

func NewServer(cfg Config, db *DB, devConsoleURL string) (*Server, error) {
	root := filepath.Join(cfg.DataDir, "files")
	for _, sub := range []string{"blobs", "thumbs", "tmp", "uploads"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o750); err != nil {
			return nil, err
		}
	}
	mediaOrigin := ""
	if cfg.FilesDomain != "" {
		mediaOrigin = cfg.FilesBaseURL()
	}
	spa, err := newSPAHandler(devConsoleURL, mediaOrigin)
	if err != nil {
		return nil, err
	}
	return &Server{
		cfg: cfg, db: db, filesRoot: root,
		limiter: newLimiter(15, time.Minute),
		now:     time.Now,
		spa:     spa,
	}, nil
}

func (s *Server) Handler() http.Handler {
	apiMux := http.NewServeMux()
	route := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		method, p, _ := strings.Cut(pattern, " ")
		apiMux.HandleFunc(method+" "+APIPrefix+p, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				s.writeErr(w, r, err)
			}
		})
	}

	route("GET /config", s.handleConfig)
	route("GET /auth/google/start", s.handleGoogleStart)
	route("GET /auth/google/callback", s.handleGoogleCallback)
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
	route("GET /thumbs/{id}", s.handleGetThumb)
	route("PUT /thumbs/{id}", s.handlePutThumb)

	apiMux.HandleFunc(APIPrefix+"/", func(w http.ResponseWriter, r *http.Request) {
		s.writeErr(w, r, &apiError{http.StatusNotFound, "not_found", "Unknown API route."})
	})

	apiHandler := http.NewCrossOriginProtection().Handler(s.withAuth(apiMux))

	controlMux := http.NewServeMux()
	controlMux.Handle(APIPrefix+"/", apiHandler)
	controlMux.HandleFunc("GET /healthz", s.handleHealthz)
	controlMux.HandleFunc("GET /_hoard/healthz", s.handleHealthz)
	controlMux.Handle("/_hoard/", http.NotFoundHandler())
	controlMux.Handle("/", s.spa)

	publicFiles := http.NewServeMux()
	publicFiles.HandleFunc("GET /f/{id}", s.servePublicFile)
	publicFiles.HandleFunc("GET /f/{id}/{filename...}", s.servePublicFile)
	publicFiles.HandleFunc("GET /t/{tenant}/f/{id}", s.serveLegacyTenantFile)
	publicFiles.HandleFunc("GET /t/{tenant}/f/{id}/{filename...}", s.serveLegacyTenantFile)

	controlWithFiles := http.NewServeMux()
	controlWithFiles.Handle("/f/", publicFiles)
	controlWithFiles.Handle("/t/", publicFiles)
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

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(), payment=(), usb=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if s.cfg.Secure() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) cookieName() string {
	if s.cfg.Secure() {
		return "__Host-hoard_session"
	}
	return "hoard_session"
}

func (s *Server) setCookie(w http.ResponseWriter, token string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: token, Path: "/", Expires: exp,
		HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode,
	})
}

type ctxKey struct{}

func principalOf(r *http.Request) *Principal {
	p, _ := r.Context().Value(ctxKey{}).(*Principal)
	return p
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		authHdr := r.Header.Get("Authorization")
		if !safe && !strings.HasPrefix(authHdr, "Bearer ") && r.Header.Get(CSRFHeader) == "" {
			s.writeErr(w, r, &apiError{http.StatusForbidden, "csrf", "Missing " + CSRFHeader + " header."})
			return
		}
		w.Header().Set("Cache-Control", "no-store")

		var p *Principal
		if authHdr != "" {
			tok, ok := parseBearer(authHdr)
			if !ok {
				s.writeErr(w, r, &apiError{http.StatusUnauthorized, "unauthenticated", "Invalid API key."})
				return
			}
			var keyID string
			var u User
			var lastUsed sql.NullInt64
			err := s.db.sql.QueryRowContext(r.Context(), `SELECT k.id, k.last_used_at, u.id, u.email, u.name, u.default_file_ttl
				FROM api_keys k JOIN users u ON u.id = k.user_id WHERE k.key_hash = ?`, hashToken(tok)).
				Scan(&keyID, &lastUsed, &u.ID, &u.Email, &u.Name, &u.DefaultFileTTL)
			if err != nil {
				s.writeErr(w, r, &apiError{http.StatusUnauthorized, "unauthenticated", "Invalid API key."})
				return
			}
			nowMs := s.now().UnixMilli()
			if !lastUsed.Valid || nowMs-lastUsed.Int64 > time.Minute.Milliseconds() {
				_ = s.db.Write(r.Context(), func(tx *sql.Tx) error {
					_, err := tx.ExecContext(r.Context(), `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, nowMs, keyID)
					return err
				})
			}
			p = &Principal{User: u, Via: "api_key"}
		} else if c, err := r.Cookie(s.cookieName()); err == nil && c.Value != "" {
			now := s.now()
			var sessID string
			var exp int64
			var u User
			err := s.db.sql.QueryRowContext(r.Context(), `SELECT s.id, s.expires_at, u.id, u.email, u.name, u.default_file_ttl
				FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = ? AND s.expires_at > ?`,
				hashToken(c.Value), now.UnixMilli()).
				Scan(&sessID, &exp, &u.ID, &u.Email, &u.Name, &u.DefaultFileTTL)
			if errors.Is(err, sql.ErrNoRows) {
				s.clearCookie(w)
			} else if err != nil {
				s.writeErr(w, r, err)
				return
			} else {
				ttl := s.cfg.SessionTTL.Milliseconds()
				if exp-now.UnixMilli() < ttl/2 {
					nextExp := now.UnixMilli() + ttl
					_ = s.db.Write(r.Context(), func(tx *sql.Tx) error {
						_, err := tx.ExecContext(r.Context(), `UPDATE sessions SET expires_at = ? WHERE id = ?`, nextExp, sessID)
						return err
					})
					s.setCookie(w, c.Value, time.UnixMilli(nextExp))
				}
				p = &Principal{User: u, Via: "session", SessionID: sessID}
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

func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, ErrNotFound):
		ae = &apiError{http.StatusNotFound, "not_found", "Not found."}
	case errors.Is(err, ErrConflict):
		ae = &apiError{http.StatusConflict, "conflict", "Already exists."}
	default:
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		ae = &apiError{http.StatusInternalServerError, "internal", "Something went wrong. Try again."}
	}
	writeJSON(w, ae.Status, map[string]any{"error": ae})
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.sql.PingContext(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) error {
	var n int
	if err := s.db.sql.QueryRowContext(r.Context(), `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return err
	}
	maxTTL := ""
	if s.cfg.MaxTTL > 0 {
		maxTTL = FormatTTL(s.cfg.MaxTTL)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"signupMode":         s.cfg.SignupMode,
		"needsBootstrap":     n == 0,
		"googleEnabled":      s.cfg.GoogleEnabled(),
		"defaultFileTtl":     s.cfg.DefaultTTLSpec,
		"maxFileTtl":         maxTTL,
		"allowNeverExpire":   s.cfg.AllowNeverExpire,
		"maxFileUploadBytes": s.cfg.MaxUploadBytes,
		"maxChunkBytes":      s.cfg.MaxChunkBytes,
		"chunkSizeBytes":     min(int64(DefaultChunkSizeBytes), s.cfg.MaxChunkBytes),
		"maxStorageBytes":    s.cfg.MaxStorageBytes,
	})
	return nil
}

func validEmail(e string) bool {
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && len(e) <= 254 && strings.Contains(e, "@")
}

func (s *Server) handleSignUp(w http.ResponseWriter, r *http.Request) error {
	if s.cfg.GoogleEnabled() {
		return &apiError{http.StatusForbidden, "forbidden", "Sign in with Google on this server."}
	}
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
	if !s.limiter.allow("signup:"+clientIP(r), s.now()) {
		return &apiError{http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again."}
	}
	hash, err := hashPassword(b.Password)
	if err != nil {
		return errBad("invalid", err.Error())
	}

	now := s.now()
	u := User{ID: newID("usr"), Email: b.Email, Name: b.Name}
	tok := newToken()
	exp := now.Add(s.cfg.SessionTTL)
	var bootstrapped bool
	if err := s.db.Write(r.Context(), func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(r.Context(), `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 && s.cfg.SignupMode != "open" {
			return &apiError{http.StatusForbidden, "forbidden", "Sign-ups are closed on this server."}
		}
		bootstrapped = n == 0
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO users (id, email, name, password_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
			u.ID, u.Email, u.Name, hash, now.UnixMilli()); err != nil {
			if errors.Is(mapDBErr(err), ErrConflict) {
				return &apiError{http.StatusConflict, "conflict", "An account with this email already exists."}
			}
			return err
		}
		_, err := tx.ExecContext(r.Context(), `INSERT INTO sessions (id, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
			hashToken(tok), u.ID, now.UnixMilli(), exp.UnixMilli())
		return err
	}); err != nil {
		return err
	}
	if bootstrapped {
		s.ImportLegacyFiles(r.Context())
	}
	s.setCookie(w, tok, exp)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
	return nil
}

func (s *Server) handleSignIn(w http.ResponseWriter, r *http.Request) error {
	if s.cfg.GoogleEnabled() {
		return &apiError{http.StatusForbidden, "forbidden", "Sign in with Google on this server."}
	}
	var b struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &b); err != nil {
		return err
	}
	b.Email = strings.ToLower(strings.TrimSpace(b.Email))
	if !s.limiter.allow("signin:"+clientIP(r)+":"+b.Email, s.now()) {
		return &apiError{http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again."}
	}
	var u User
	err := s.db.sql.QueryRowContext(r.Context(), `SELECT id, email, name, default_file_ttl, password_hash FROM users WHERE email = ?`, b.Email).
		Scan(&u.ID, &u.Email, &u.Name, &u.DefaultFileTTL, &u.passwordHash)
	if errors.Is(err, sql.ErrNoRows) {
		verifyPassword(dummyHash, b.Password)
		return &apiError{http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect."}
	}
	if err != nil {
		return err
	}
	if !verifyPassword(u.passwordHash, b.Password) {
		return &apiError{http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect."}
	}
	now := s.now()
	tok := newToken()
	exp := now.Add(s.cfg.SessionTTL)
	if err := s.db.Write(r.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(r.Context(), `INSERT INTO sessions (id, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
			hashToken(tok), u.ID, now.UnixMilli(), exp.UnixMilli())
		return err
	}); err != nil {
		return err
	}
	s.setCookie(w, tok, exp)
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
	return nil
}

func (s *Server) handleSignOut(w http.ResponseWriter, r *http.Request) error {
	if p := principalOf(r); p != nil && p.SessionID != "" {
		_ = s.db.Write(r.Context(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(r.Context(), `DELETE FROM sessions WHERE id = ?`, p.SessionID)
			return err
		})
	}
	s.clearCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		writeJSON(w, http.StatusOK, map[string]any{"user": nil})
		return nil
	}
	used, err := s.storageUsed(r.Context(), s.db.sql, p.User.ID, s.now().UnixMilli())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":         p.User,
		"via":          p.Via,
		"storageBytes": used,
		"limitBytes":   s.cfg.MaxStorageBytes,
	})
	return nil
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) error {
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
	if err := s.db.Write(r.Context(), func(tx *sql.Tx) error {
		return execOne(r.Context(), tx, `UPDATE users SET default_file_ttl = ? WHERE id = ?`, spec, p.User.ID)
	}); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"defaultFileTtl": spec})
	return nil
}

type APIKey struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt *int64 `json:"lastUsedAt"`
}

func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	rows, err := s.db.sql.QueryContext(r.Context(), `SELECT id, name, prefix, created_at, last_used_at FROM api_keys WHERE user_id = ? ORDER BY created_at DESC`, p.User.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	keys := []APIKey{}
	for rows.Next() {
		var k APIKey
		var used sql.NullInt64
		if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &k.CreatedAt, &used); err != nil {
			return err
		}
		if used.Valid {
			k.LastUsedAt = &used.Int64
		}
		keys = append(keys, k)
	}
	writeJSON(w, http.StatusOK, map[string]any{"apiKeys": keys})
	return nil
}

func (s *Server) handleCreateKey(w http.ResponseWriter, r *http.Request) error {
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
	raw := APIKeyPrefix + newToken()
	k := APIKey{ID: newID("key"), Name: b.Name, Prefix: raw[:len(APIKeyPrefix)+6], CreatedAt: s.now().UnixMilli()}
	if err := s.db.Write(r.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(r.Context(), `INSERT INTO api_keys (id, user_id, name, prefix, key_hash, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			k.ID, p.User.ID, k.Name, k.Prefix, hashToken(raw), k.CreatedAt)
		return err
	}); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]any{"apiKey": k, "key": raw})
	return nil
}

func (s *Server) handleRevokeKey(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	if err := s.db.Write(r.Context(), func(tx *sql.Tx) error {
		return execOne(r.Context(), tx, `DELETE FROM api_keys WHERE id = ? AND user_id = ?`, r.PathValue("id"), p.User.ID)
	}); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func writeUploadRes(w http.ResponseWriter, r *http.Request, f *File) {
	if r.URL.Query().Get("format") == "text" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, f.URL+"\n")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"file": f})
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	nowMs := s.now().UnixMilli()
	rows, err := s.db.sql.QueryContext(r.Context(), `SELECT id, filename, content_type, size, sha256, expires_at, created_at
		FROM files WHERE user_id = ? AND (expires_at IS NULL OR expires_at > ?) ORDER BY created_at DESC, id DESC`, p.User.ID, nowMs)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []File{}
	var used int64
	for rows.Next() {
		var f File
		var exp sql.NullInt64
		if err := rows.Scan(&f.ID, &f.Filename, &f.ContentType, &f.Size, &f.SHA256, &exp, &f.CreatedAt); err != nil {
			return err
		}
		if exp.Valid {
			f.ExpiresAt = &exp.Int64
		}
		f.URL = s.cfg.FileURL(f.ID, f.Filename)
		f.ThumbURL = s.thumbURL(f.ID)
		used += f.Size
		out = append(out, f)
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": out, "storageBytes": used, "limitBytes": s.cfg.MaxStorageBytes})
	return nil
}

func (s *Server) handleUploadDirect(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	maxSingle := s.cfg.MaxChunkBytes
	if r.ContentLength > maxSingle {
		return errTooLarge
	}
	now := s.now()
	exp, err := s.resolveExpiry(p.User.DefaultFileTTL, r.URL.Query().Get("ttl"), now)
	if err != nil {
		return err
	}
	name := CleanFilename(r.PathValue("filename"))
	tmpPath, size, sum, head, err := s.spoolReader(http.MaxBytesReader(w, r.Body, maxSingle), maxSingle)
	if err != nil {
		return err
	}
	f, err := s.commitStaged(r.Context(), p.User.ID, name, detectContentType(name, r.Header.Get("Content-Type"), head), size, sum, exp, tmpPath, now)
	if err != nil {
		return err
	}
	writeUploadRes(w, r, f)
	return nil
}

func (s *Server) handleChunkedInit(w http.ResponseWriter, r *http.Request) error {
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
	if b.Size > 0 {
		if err := s.checkStorage(r.Context(), s.db.sql, p.User.ID, b.Size, now.UnixMilli()); err != nil {
			return err
		}
	}
	sess := uploadSession{
		UploadID: "upl_" + randomFileID() + randomFileID(), UserID: p.User.ID,
		Filename: CleanFilename(b.Filename), ContentType: strings.TrimSpace(b.ContentType),
		TTLSpec: strings.TrimSpace(b.TTL), DeclaredSize: b.Size,
		ChunkSize: min(int64(DefaultChunkSizeBytes), s.cfg.MaxChunkBytes),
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

func (s *Server) handleChunkedPut(w http.ResponseWriter, r *http.Request) error {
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

func (s *Server) handleChunkedComplete(w http.ResponseWriter, r *http.Request) error {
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
	f, err := s.commitStaged(r.Context(), p.User.ID, sess.Filename, detectContentType(sess.Filename, sess.ContentType, head), total, sum, exp, tmpPath, now)
	if err != nil {
		return err
	}
	_ = os.RemoveAll(dir)
	writeUploadRes(w, r, f)
	return nil
}

func (s *Server) handleChunkedAbort(w http.ResponseWriter, r *http.Request) error {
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

func (s *Server) handleUpdateExpiry(w http.ResponseWriter, r *http.Request) error {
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
	if b.TTL == "" {
		return errBad("invalid", "Send ttl to update expiry.")
	}
	now := s.now()
	exp, err := s.resolveExpiry(p.User.DefaultFileTTL, b.TTL, now)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	var f File
	if err := s.db.Write(r.Context(), func(tx *sql.Tx) error {
		if err := execOne(r.Context(), tx, `UPDATE files SET expires_at = ? WHERE id = ? AND user_id = ? AND (expires_at IS NULL OR expires_at > ?)`,
			exp, id, p.User.ID, now.UnixMilli()); err != nil {
			return err
		}
		var e sql.NullInt64
		err := tx.QueryRowContext(r.Context(), `SELECT id, filename, content_type, size, sha256, expires_at, created_at FROM files WHERE id = ?`, id).
			Scan(&f.ID, &f.Filename, &f.ContentType, &f.Size, &f.SHA256, &e, &f.CreatedAt)
		if e.Valid {
			f.ExpiresAt = &e.Int64
		}
		return err
	}); err != nil {
		return err
	}
	f.URL = s.cfg.FileURL(f.ID, f.Filename)
	f.ThumbURL = s.thumbURL(f.ID)
	writeJSON(w, http.StatusOK, map[string]any{"file": f})
	return nil
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	id := r.PathValue("id")
	if err := s.db.Write(r.Context(), func(tx *sql.Tx) error {
		return execOne(r.Context(), tx, `DELETE FROM files WHERE id = ? AND user_id = ?`, id, p.User.ID)
	}); err != nil {
		return err
	}
	_ = os.Remove(s.blobPath(id))
	_ = os.Remove(s.thumbPath(id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func isAllowedThumbType(ct string) bool {
	return ct == "image/jpeg" || ct == "image/png" || ct == "image/webp"
}

func (s *Server) ownsActiveFile(ctx context.Context, userID, id string) bool {
	if !validID(id) {
		return false
	}
	var ok int
	return s.db.sql.QueryRowContext(ctx, `SELECT 1 FROM files WHERE id = ? AND user_id = ? AND (expires_at IS NULL OR expires_at > ?)`,
		id, userID, s.now().UnixMilli()).Scan(&ok) == nil
}

func (s *Server) handlePutThumb(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	id := r.PathValue("id")
	if !s.ownsActiveFile(r.Context(), p.User.ID, id) {
		return ErrNotFound
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxThumbBytes+1))
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errBad("invalid", "Thumbnail body is empty.")
	}
	if len(data) > maxThumbBytes {
		return errTooLarge
	}
	if ct := http.DetectContentType(data); !isAllowedThumbType(ct) {
		return errBad("invalid", "Thumbnail must be JPEG, PNG, or WebP.")
	}
	tmp, err := os.CreateTemp(s.tmpDir(), "thumb-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, s.thumbPath(id)); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"thumbUrl": APIPrefix + "/thumbs/" + id})
	return nil
}

func (s *Server) handleGetThumb(w http.ResponseWriter, r *http.Request) error {
	p := principalOf(r)
	if p == nil {
		return errUnauth
	}
	id := r.PathValue("id")
	if !s.ownsActiveFile(r.Context(), p.User.ID, id) {
		return ErrNotFound
	}
	fp, err := os.Open(s.thumbPath(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	defer fp.Close()
	info, err := fp.Stat()
	if err != nil {
		return err
	}
	var head [512]byte
	n, _ := fp.Read(head[:])
	if _, err := fp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	ct := http.DetectContentType(head[:n])
	if !isAllowedThumbType(ct) {
		return ErrNotFound
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, id, info.ModTime(), fp)
	return nil
}
