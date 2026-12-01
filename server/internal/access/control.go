package access

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// Control-host paths.
const (
	AuthorizePath = "/_hoard/access/authorize"
	SignOutPath   = "/_hoard/access/sign-out"
	SignedOutPath = "/_hoard/access/signed-out"
	CertsPath     = "/_hoard/access/certs"
)

// signInPath is the console's sign-in route; it honours ?redirect=<path>.
const signInPath = "/sign-in"

// ControlHandler serves /_hoard/access/* on the control host. Form posts are
// guarded by Go's cross-origin protection (Sec-Fetch-Site / Origin).
func (s *Service) ControlHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+AuthorizePath, s.authorize)
	mux.HandleFunc("POST "+SignOutPath, s.signOut)
	mux.HandleFunc("GET "+SignedOutPath, s.signedOut)
	mux.HandleFunc("GET "+CertsPath, s.keys.serveJWKS)
	mux.HandleFunc("/_hoard/access/", func(w http.ResponseWriter, r *http.Request) {
		page(w, http.StatusNotFound, "Not found", "", nil)
	})
	return http.NewCrossOriginProtection().Handler(mux)
}

// appForHost resolves an app host (no port) to its app.
func (s *Service) appForHost(r *http.Request, host string) (App, bool, error) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	label, ok := strings.CutSuffix(host, "."+s.cfg.AppsDomain)
	if s.cfg.AppsDomain == "" || !ok || label == "" || strings.Contains(label, ".") {
		return App{}, false, nil
	}
	app, err := s.lookup(r.Context(), label)
	if errors.Is(err, store.ErrNotFound) {
		return App{}, false, nil
	}
	if err != nil {
		return App{}, false, err
	}
	return app, true, nil
}

func (s *Service) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	host, state := q.Get("host"), q.Get("state")
	if !validState(state) {
		page(w, http.StatusBadRequest, "Invalid sign-in request", "Open the app again to sign in.", nil)
		return
	}
	app, found, err := s.appForHost(r, host)
	if err != nil {
		slog.Error("access: authorize lookup", "host", host, "err", err)
		page(w, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.", nil)
		return
	}
	if !found {
		// The redirect target is built from the app's label, never from the
		// request, so an unknown host can't become an open redirect.
		page(w, http.StatusBadRequest, "Unknown app", "No app is served at that address.", nil)
		return
	}
	p, err := s.core.SessionPrincipal(w, r)
	if err != nil {
		slog.Error("access: authorize session", "err", err)
		page(w, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.", nil)
		return
	}
	self := AuthorizePath + "?" + url.Values{"host": {s.appHost(app.Label)}, "state": {state}}.Encode()
	if p == nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, signInPath+"?"+url.Values{"redirect": {self}}.Encode(), http.StatusFound)
		return
	}
	if p.Banned {
		page(w, http.StatusForbidden, "Account suspended", "Your hoard account is suspended.", nil)
		return
	}
	role, err := store.MemberRole(r.Context(), s.st.DB(), app.OrgID, p.UserID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.Error("access: authorize role", "err", err)
		page(w, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.", nil)
		return
	}
	if !PolicyOf(app.Policy).Allows(Identity{UserID: p.UserID, Email: p.Email, OrgRole: role}) {
		denyPage(w, s.appHost(app.Label), p.Email, self)
		return
	}
	raw := s.codes.issue(code{userID: p.UserID, appID: app.ID, stateHash: auth.HashToken(state), exp: s.now().Add(CodeTTL)})
	cb := s.appURL(app.Label) + strings.TrimPrefix(ReservedPrefix, "/") + "callback?" +
		url.Values{"code": {raw}, "state": {state}}.Encode()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, cb, http.StatusFound)
}

// signOut ends the control-plane session (and with it every app session of
// the user), then continues to sign-in with next as the return path, which is
// how "sign in as someone else" works.
func (s *Service) signOut(w http.ResponseWriter, r *http.Request) {
	p, err := s.core.SessionPrincipal(w, r)
	if err == nil {
		err = s.core.EndSession(w, r, p)
	}
	if err != nil {
		slog.Error("access: sign out", "err", err)
		page(w, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.", nil)
		return
	}
	next := r.PostFormValue("next")
	target := signInPath
	if strings.HasPrefix(next, AuthorizePath+"?") && safeReturn(next) == next {
		target += "?" + url.Values{"redirect": {next}}.Encode()
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// signedOut is where an app's /.hoard/logout lands.
func (s *Service) signedOut(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Query().Get("host")
	app, found, _ := s.appForHost(r, host)
	name := "the app"
	if found {
		name = s.appHost(app.Label)
	}
	p, _ := s.core.SessionPrincipal(w, r)
	if p == nil {
		page(w, http.StatusOK, "Signed out", "You're signed out of "+name+".", nil)
		return
	}
	signedOutPage(w, name, p.Email)
}
