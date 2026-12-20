// Package api is hoard's core HTTP API, served under /_hoard/api/v1.
package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/store"
)

const Prefix = "/_hoard/api/v1"
const CSRFHeader = "X-Hoard-CSRF"

type Server struct {
	cfg     config.Config
	st      *store.Store
	limiter *limiter
	now     func() time.Time
	extra   []Route
}

func New(cfg config.Config, st *store.Store) *Server {
	return &Server{
		cfg:     cfg,
		st:      st,
		now:     time.Now,
		limiter: newLimiter(10, time.Minute),
	}
}

func (s *Server) cookieName() string {
	if s.cfg.Secure() {
		return "__Host-hoard_session"
	}
	return "hoard_session"
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	route := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" "+Prefix+path, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				writeErr(w, r, err)
			}
		})
	}

	route("GET /config", s.getConfig)
	route("POST /auth/sign-up", s.signUp)
	route("POST /auth/sign-in", s.signIn)
	route("POST /auth/sign-out", s.signOut)
	route("POST /auth/password/reset", s.resetPassword)
	route("GET /me", s.getMe)
	route("PUT /me/active-org", s.setActiveOrg)

	route("GET /orgs", s.listMyOrgs)
	route("POST /orgs", s.createOrg)
	route("GET /org", s.getOrg)
	route("PATCH /org", s.renameOrg)
	route("GET /org/members", s.listMembers)
	route("PATCH /org/members/{userId}", s.setMemberRole)
	route("DELETE /org/members/{userId}", s.removeMember)
	route("GET /org/invitations", s.listInvitations)
	route("POST /org/invitations", s.createInvitation)
	route("DELETE /org/invitations/{id}", s.revokeInvitation)
	route("GET /org/api-keys", s.listAPIKeys)
	route("POST /org/api-keys", s.createAPIKey)
	route("DELETE /org/api-keys/{id}", s.revokeAPIKey)
	route("GET /org/usage", s.getUsage)

	route("GET /invitations/{id}", s.getInvitation)
	route("POST /invitations/{id}/accept", s.acceptInvitation)

	route("GET /admin/stats", s.adminStats)
	route("GET /admin/users", s.adminUsers)
	route("PATCH /admin/users/{id}", s.adminUpdateUser)
	route("GET /admin/orgs", s.adminOrgs)
	route("PUT /admin/orgs/{id}/quota", s.adminSetQuota)
	route("POST /admin/users/{id}/password-reset", s.adminIssuePasswordReset)

	for _, rt := range s.extra {
		route(rt.Pattern, rt.Handler)
	}
	mux.HandleFunc(Prefix+"/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, r, &apiError{http.StatusNotFound, "not_found", "Unknown API route."})
	})

	cop := http.NewCrossOriginProtection()
	return cop.Handler(s.withCSRF(s.withPrincipal(mux)))
}

func (s *Server) Healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.st.DB().PingContext(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func isSafe(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

func (s *Server) withCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isSafe(r.Method) && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") && r.Header.Get(CSRFHeader) == "" {
			writeErr(w, r, &apiError{http.StatusForbidden, "csrf", "Missing " + CSRFHeader + " header."})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

type ctxKey struct{}

func principal(r *http.Request) *auth.Principal {
	p, _ := r.Context().Value(ctxKey{}).(*auth.Principal)
	return p
}

func (s *Server) withPrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p *auth.Principal
		var err error
		if h := r.Header.Get("Authorization"); h != "" {
			p, err = s.principalFromKey(r.Context(), h)
			if err != nil {
				writeErr(w, r, &apiError{http.StatusUnauthorized, "unauthenticated", "Invalid API key."})
				return
			}
		} else if c, cerr := r.Cookie(s.cookieName()); cerr == nil && c.Value != "" {
			p, err = s.principalFromSession(r.Context(), w, c.Value)
			if err != nil {
				writeErr(w, r, err)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	})
}

func (s *Server) principalFromKey(ctx context.Context, header string) (*auth.Principal, error) {
	key, err := auth.ParseBearer(header)
	if err != nil {
		return nil, err
	}
	db := s.st.DB()
	k, err := store.ActiveAPIKeyByHash(ctx, db, auth.HashToken(key))
	if err != nil {
		return nil, err
	}
	u, err := store.UserByID(ctx, db, k.UserID)
	if err != nil {
		return nil, err
	}
	p := s.userPrincipal(u, auth.ViaAPIKey)
	p.APIKeyID = k.ID
	if role, err := store.MemberRole(ctx, db, k.OrgID, u.ID); err == nil {
		p.OrgID, p.Role = k.OrgID, role
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	now := s.now().UnixMilli()
	if k.LastUsedAt == nil || now-*k.LastUsedAt > time.Minute.Milliseconds() {
		if err := s.st.Write(ctx, func(tx store.Tx) error { return store.TouchAPIKey(ctx, tx, k.ID, now) }); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (s *Server) principalFromSession(ctx context.Context, w http.ResponseWriter, token string) (*auth.Principal, error) {
	db := s.st.DB()
	now := s.now()
	sess, err := store.SessionByID(ctx, db, auth.HashToken(token), now.UnixMilli())
	if errors.Is(err, store.ErrNotFound) {
		s.clearCookie(w)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u, err := store.UserByID(ctx, db, sess.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := s.userPrincipal(u, auth.ViaSession)
	p.SessionID = sess.ID
	if sess.ActiveOrgID != "" {
		role, err := store.MemberRole(ctx, db, sess.ActiveOrgID, u.ID)
		switch {
		case err == nil:
			p.OrgID, p.Role = sess.ActiveOrgID, role
		case !errors.Is(err, store.ErrNotFound):
			return nil, err
		}
	}
	ttl := s.cfg.SessionTTL.Milliseconds()
	if sess.ExpiresAt-now.UnixMilli() < ttl/2 {
		exp := now.UnixMilli() + ttl
		if err := s.st.Write(ctx, func(tx store.Tx) error {
			return store.ExtendSession(ctx, tx, sess.ID, exp, now.UnixMilli())
		}); err != nil {
			return nil, err
		}
		s.setCookie(w, token, time.UnixMilli(exp))
	}
	return p, nil
}

func (s *Server) userPrincipal(u *store.User, via auth.Via) *auth.Principal {
	return &auth.Principal{
		UserID:        u.ID,
		Email:         u.Email,
		Name:          u.Name,
		PlatformAdmin: s.isPlatformAdmin(u),
		Banned:        u.BannedAt != nil,
		Via:           via,
	}
}

func (s *Server) isPlatformAdmin(u *store.User) bool {
	return u.PlatformAdmin || s.cfg.IsAdminEmail(u.Email)
}

func (s *Server) setCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName(),
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.cfg.Secure(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName(),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cfg.Secure(),
		SameSite: http.SameSiteLaxMode,
	})
}
