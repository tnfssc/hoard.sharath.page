package api

import (
	"errors"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/store"
)

type meUser struct {
	ID            string `json:"id"`
	Email         string `json:"email"`
	Name          string `json:"name"`
	PlatformAdmin bool   `json:"platformAdmin"`
}

type meResponse struct {
	User      *meUser            `json:"user"`
	Via       auth.Via           `json:"via,omitempty"`
	ActiveOrg *store.Membership  `json:"activeOrg"`
	Orgs      []store.Membership `json:"orgs"`
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) error {
	n, err := store.CountUsers(r.Context(), s.st.DB())
	if err != nil {
		return err
	}
	maxTTL := ""
	if s.cfg.Files.MaxTTL > 0 {
		maxTTL = config.FormatTTL(s.cfg.Files.MaxTTL)
	}
	chunkSize := int64(config.DefaultChunkSizeBytes)
	if chunkSize > s.cfg.Files.MaxChunkBytes {
		chunkSize = s.cfg.Files.MaxChunkBytes
	}
	return okNil(w, map[string]any{
		"signupMode":     s.cfg.SignupMode,
		"needsBootstrap": n == 0,
		// Sign-in offers "Forgot password" and invites are emailed only when true.
		"mailEnabled": s.mailer.Enabled(),
		"baseUrl":     s.cfg.BaseURL.String(),
		// Apps, functions and connectors are parked unless ENABLE_APPS=true.
		"appsEnabled": s.cfg.AppsEnabled,
		// e.g. "http://{label}.{org}.hoard.localhost:3000/"; "" when app hosting
		// is off.
		"appUrlTemplate":     s.cfg.AppURL("{label}", "{org}"),
		"filesBaseUrl":       s.cfg.FilesBaseURL(),
		"defaultFileTtl":     s.cfg.Files.DefaultTTLSpec,
		"maxFileTtl":         maxTTL,
		"allowNeverExpire":   s.cfg.Files.AllowNeverExpire,
		"maxFileUploadBytes": s.cfg.Files.MaxUploadBytes,
		"maxChunkBytes":      s.cfg.Files.MaxChunkBytes,
		"chunkSizeBytes":     chunkSize,
	})
}

func okNil(w http.ResponseWriter, v any) error { ok(w, v); return nil }

func (s *Server) me(r *http.Request, p *auth.Principal) (meResponse, error) {
	if p == nil {
		return meResponse{Orgs: []store.Membership{}}, nil
	}
	orgs, err := store.OrgsForUser(r.Context(), s.st.DB(), p.UserID)
	if err != nil {
		return meResponse{}, err
	}
	res := meResponse{
		User: &meUser{ID: p.UserID, Email: p.Email, Name: p.Name, PlatformAdmin: p.PlatformAdmin},
		Via:  p.Via,
		Orgs: orgs,
	}
	for i := range orgs {
		if orgs[i].ID == p.OrgID {
			res.ActiveOrg = &orgs[i]
		}
	}
	return res, nil
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p != nil && p.Banned {
		return auth.ErrBanned
	}
	res, err := s.me(r, p)
	if err != nil {
		return err
	}
	return okNil(w, res)
}

type signUpBody struct {
	Name         string `json:"name"`
	Email        string `json:"email"`
	Password     string `json:"password"`
	InvitationID string `json:"invitationId"`
}

func validEmail(e string) bool {
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && len(e) <= 254 && strings.Contains(e, "@")
}

func validName(n string) bool {
	return n != "" && utf8.RuneCountInString(n) <= 100
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) signUp(w http.ResponseWriter, r *http.Request) error {
	var b signUpBody
	if err := decode(r, &b); err != nil {
		return err
	}
	b.Name = strings.TrimSpace(b.Name)
	b.Email = store.NormalizeEmail(b.Email)
	if !validName(b.Name) {
		return errInvalid("Enter your name (up to 100 characters).")
	}
	if !validEmail(b.Email) {
		return errInvalid("Enter a valid email address.")
	}
	if !s.limiter.allow("signup:"+clientIP(r), s.now()) {
		return &apiError{http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again."}
	}
	hash, err := auth.HashPassword(b.Password)
	if err != nil {
		return errInvalid("Password must be 8 to 256 characters.")
	}

	ctx := r.Context()
	now := s.now()
	token := auth.NewToken()
	sess := &store.Session{
		ID: auth.HashToken(token), CreatedAt: now.UnixMilli(), LastSeenAt: now.UnixMilli(),
		ExpiresAt: now.Add(s.cfg.SessionTTL).UnixMilli(),
	}
	u := &store.User{ID: auth.NewID("usr"), Email: b.Email, Name: b.Name, PasswordHash: hash}
	_, err = s.st.Write(ctx, func(tx store.Tx) error {
		n, err := store.CountUsers(ctx, tx)
		if err != nil {
			return err
		}
		var inv *store.Invitation
		if b.InvitationID != "" {
			if inv, err = usableInvitation(r, tx, b.InvitationID, b.Email, now); err != nil {
				return err
			}
		}
		if s.cfg.SignupMode == config.SignupInvite && n > 0 && inv == nil {
			return errForbidden("Sign-up is by invitation only. Ask an org admin for an invite link.")
		}
		// First account bootstraps the platform.
		u.PlatformAdmin = n == 0 || s.cfg.IsAdminEmail(b.Email)
		if err := store.CreateUser(ctx, tx, u, now.UnixMilli()); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return errConflict("An account with this email already exists. Sign in instead.")
			}
			return err
		}
		if inv != nil {
			if err := joinFromInvitation(r, tx, inv, u.ID, now); err != nil {
				return err
			}
			sess.ActiveOrgID = inv.OrgID
		}
		sess.UserID = u.ID
		return store.CreateSession(ctx, tx, sess, clientIP(r), r.UserAgent())
	})
	if err != nil {
		return err
	}
	s.setCookie(w, token, time.UnixMilli(sess.ExpiresAt))
	p := s.userPrincipal(u, auth.ViaSession)
	p.OrgID = sess.ActiveOrgID
	res, err := s.me(r, p)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, res)
	return nil
}

type signInBody struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

var errBadCredentials = &apiError{http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect."}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) error {
	var b signInBody
	if err := decode(r, &b); err != nil {
		return err
	}
	b.Email = store.NormalizeEmail(b.Email)
	if !s.limiter.allow("signin:"+clientIP(r)+":"+b.Email, s.now()) {
		return &apiError{http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again."}
	}
	ctx := r.Context()
	u, err := store.UserByEmail(ctx, s.st.DB(), b.Email)
	if errors.Is(err, store.ErrNotFound) {
		auth.BurnPasswordCheck(b.Password)
		return errBadCredentials
	}
	if err != nil {
		return err
	}
	if !auth.VerifyPassword(u.PasswordHash, b.Password) {
		return errBadCredentials
	}
	if u.BannedAt != nil {
		return auth.ErrBanned
	}
	orgs, err := store.OrgsForUser(ctx, s.st.DB(), u.ID)
	if err != nil {
		return err
	}
	now := s.now()
	token := auth.NewToken()
	sess := &store.Session{
		ID: auth.HashToken(token), UserID: u.ID, CreatedAt: now.UnixMilli(), LastSeenAt: now.UnixMilli(),
		ExpiresAt: now.Add(s.cfg.SessionTTL).UnixMilli(),
	}
	if len(orgs) > 0 {
		sess.ActiveOrgID = orgs[0].ID
	}
	if _, err := s.st.Write(ctx, func(tx store.Tx) error {
		return store.CreateSession(ctx, tx, sess, clientIP(r), r.UserAgent())
	}); err != nil {
		return err
	}
	s.setCookie(w, token, time.UnixMilli(sess.ExpiresAt))
	p := s.userPrincipal(u, auth.ViaSession)
	if len(orgs) > 0 {
		p.OrgID = orgs[0].ID
	}
	res, err := s.me(r, p)
	if err != nil {
		return err
	}
	return okNil(w, res)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) error {
	if err := s.EndSession(w, r, principal(r)); err != nil {
		return err
	}
	return okNil(w, map[string]any{"ok": true})
}

type activeOrgBody struct {
	OrgID string `json:"orgId"`
}

func (s *Server) setActiveOrg(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := auth.RequireUser(p); err != nil {
		return err
	}
	if p.Via != auth.ViaSession {
		return errForbidden("API keys are bound to one organization.")
	}
	var b activeOrgBody
	if err := decode(r, &b); err != nil {
		return err
	}
	ctx := r.Context()
	role, err := store.MemberRole(ctx, s.st.DB(), b.OrgID, p.UserID)
	if err != nil {
		return err // not a member → not_found, never reveal the org exists
	}
	if _, err := s.st.Write(ctx, func(tx store.Tx) error {
		return store.SetActiveOrg(ctx, tx, p.SessionID, b.OrgID)
	}); err != nil {
		return err
	}
	p.OrgID, p.Role = b.OrgID, role
	res, err := s.me(r, p)
	if err != nil {
		return err
	}
	return okNil(w, res)
}
