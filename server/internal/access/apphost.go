package access

import (
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// Identity headers the gateway sets on requests it lets through to a
// protected app. Client-sent Hoard-Access-* headers are stripped first.
const (
	HeaderAssertion = "Hoard-Access-Jwt-Assertion"
	HeaderEmail     = "Hoard-Access-Authenticated-User-Email"
	HeaderUserID    = "Hoard-Access-Authenticated-User-Id"
)

// ReservedPrefix is the path space on app hosts that never reaches tenant
// files or functions.
const ReservedPrefix = "/.hoard/"

// stateTTL bounds how long a sign-in may take between leaving the app host
// and coming back (includes typing a password on the control host).
const stateTTL = 10 * time.Minute

// Check implements Checker for app hosts.
func (s *Service) Check(w http.ResponseWriter, r *http.Request, app App) bool {
	if strings.HasPrefix(r.URL.Path, ReservedPrefix) {
		s.serveReserved(w, r, app)
		return false
	}
	pol := PolicyOf(app.Policy)
	if pol.Public() {
		return true
	}
	sec := s.secure(r)
	if c, err := r.Cookie(cookieName(appCookie, sec)); err == nil && c.Value != "" {
		id, ok, err := s.identity(r.Context(), c.Value, app)
		if err != nil {
			slog.Error("access: resolve app session", "app", app.ID, "err", err)
			page(w, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.", nil)
			return false
		}
		if ok && pol.Allows(id) {
			s.attach(r, app, id)
			return true
		}
	}
	s.challenge(w, r, app, sec)
	return false
}

// attach adds the identity headers for tenant code.
func (s *Service) attach(r *http.Request, app App, id Identity) {
	now := s.now()
	r.Header.Set(HeaderAssertion, s.keys.sign(Claims{
		Iss: s.cfg.BaseURL.String(), Aud: app.ID, Sub: id.UserID, Email: id.Email, Org: app.OrgID,
		App: app.ID, Host: s.appHost(app.Label), Role: id.OrgRole,
		Iat: now.Unix(), Exp: now.Add(AssertionTTL).Unix(),
	}))
	r.Header.Set(HeaderEmail, id.Email)
	r.Header.Set(HeaderUserID, id.UserID)
}

// navigation reports whether r is a top-level page load that can follow a
// cross-origin redirect chain. fetch/XHR/SSE/WebSocket get 401 instead.
func navigation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	mode := r.Header.Get("Sec-Fetch-Mode")
	return mode == "" || mode == "navigate"
}

// safeReturn keeps a same-host path (with query) or falls back to "/".
func safeReturn(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n\x00") ||
		strings.HasPrefix(p, ReservedPrefix) || len(p) > 2048 {
		return "/"
	}
	return p
}

func validState(st string) bool {
	if len(st) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(st)
	return err == nil
}

// challenge starts the handshake: state cookie on this host, redirect to the
// control host's authorize step.
func (s *Service) challenge(w http.ResponseWriter, r *http.Request, app App, sec bool) {
	if !navigation(r) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintln(w, `{"error":{"code":"access_required","message":"Sign-in required: reload the page to sign in."}}`)
		return
	}
	state := auth.NewToken()
	exp := strconv.FormatInt(s.now().Add(stateTTL).Unix(), 10)
	ret := base64.RawURLEncoding.EncodeToString([]byte(safeReturn(r.URL.RequestURI())))
	val := strings.Join([]string{state, exp, ret, s.keys.mac("state", app.ID, state, exp, ret)}, ".")
	http.SetCookie(w, &http.Cookie{
		Name: cookieName(stateCookie+state[:12], sec), Value: val, Path: "/", MaxAge: int(stateTTL.Seconds()),
		HttpOnly: true, Secure: sec, SameSite: http.SameSiteLaxMode,
	})
	q := url.Values{"host": {s.appHost(app.Label)}, "state": {state}}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, s.cfg.BaseURL.String()+AuthorizePath+"?"+q.Encode(), http.StatusFound)
}

// readState verifies the state cookie for state and returns the return path.
func (s *Service) readState(r *http.Request, app App, state string, sec bool) (string, bool) {
	c, err := r.Cookie(cookieName(stateCookie+state[:12], sec))
	if err != nil {
		return "", false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 4 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(state)) != 1 {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(parts[3]), []byte(s.keys.mac("state", app.ID, parts[0], parts[1], parts[2]))) != 1 {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || s.now().Unix() > exp {
		return "", false
	}
	ret, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", false
	}
	return safeReturn(string(ret)), true
}

func (s *Service) serveReserved(w http.ResponseWriter, r *http.Request, app App) {
	switch r.URL.Path {
	case ReservedPrefix + "callback":
		if r.Method != http.MethodGet {
			page(w, http.StatusMethodNotAllowed, "Method not allowed", "", nil)
			return
		}
		s.callback(w, r, app)
	case ReservedPrefix + "logout":
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			page(w, http.StatusMethodNotAllowed, "Method not allowed", "", nil)
			return
		}
		s.appLogout(w, r, app)
	case ReservedPrefix + "certs":
		s.keys.serveJWKS(w, r)
	default:
		page(w, http.StatusNotFound, "Not found", "", nil)
	}
}

func (s *Service) callback(w http.ResponseWriter, r *http.Request, app App) {
	q := r.URL.Query()
	state, raw := q.Get("state"), q.Get("code")
	sec := s.secure(r)
	if !validState(state) || raw == "" {
		page(w, http.StatusBadRequest, "Invalid sign-in link", "Open the app again to sign in.", &link{"Open the app", "/"})
		return
	}
	ret, ok := s.readState(r, app, state, sec)
	if !ok {
		// No state cookie: the link was opened in another browser, took too
		// long, or was planted (login CSRF). Never redeem it.
		page(w, http.StatusBadRequest, "Sign-in expired",
			"This sign-in link doesn't belong to this browser or took too long. Open the app again to sign in.",
			&link{"Open the app", "/"})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName(stateCookie+state[:12], sec), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: sec, SameSite: http.SameSiteLaxMode})
	c, ok := s.codes.redeem(raw, app.ID, state, s.now())
	if !ok {
		page(w, http.StatusBadRequest, "Sign-in expired", "That sign-in code was already used or has expired.",
			&link{"Try again", ret})
		return
	}
	now := s.now()
	token := auth.NewToken()
	sess := &AppSession{ID: auth.NewID("aps"), UserID: c.userID, AppID: app.ID, CreatedAt: now.UnixMilli(),
		ExpiresAt: now.Add(SessionTTL).UnixMilli(), IP: s.clientIP(r), UserAgent: truncate(r.UserAgent(), 512)}
	if _, err := s.st.Write(r.Context(), func(tx store.Tx) error {
		return insertAppSession(r.Context(), tx, sess, auth.HashToken(token))
	}); err != nil {
		slog.Error("access: create app session", "app", app.ID, "err", err)
		page(w, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.", &link{"Try again", ret})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName(appCookie, sec), Value: token, Path: "/", Expires: time.UnixMilli(sess.ExpiresAt),
		HttpOnly: true, Secure: sec, SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, ret, http.StatusFound)
}

// appLogout ends this browser's session on this app, then shows the control
// host's signed-out page, which offers signing out of hoard everywhere.
func (s *Service) appLogout(w http.ResponseWriter, r *http.Request, app App) {
	sec := s.secure(r)
	if c, err := r.Cookie(cookieName(appCookie, sec)); err == nil && c.Value != "" {
		if _, err := s.st.Write(r.Context(), func(tx store.Tx) error {
			return deleteAppSessionByToken(r.Context(), tx, auth.HashToken(c.Value))
		}); err != nil {
			slog.Error("access: app logout", "app", app.ID, "err", err)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName(appCookie, sec), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: sec, SameSite: http.SameSiteLaxMode})
	w.Header().Set("Cache-Control", "no-store")
	q := url.Values{"host": {s.appHost(app.Label)}}
	http.Redirect(w, r, s.cfg.BaseURL.String()+SignedOutPath+"?"+q.Encode(), http.StatusSeeOther)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
