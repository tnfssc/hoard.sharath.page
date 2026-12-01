package api

import (
	"context"
	"net/http"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// OnRevokeUser registers fn to run inside the write that signs a user out of
// the control plane or bans them (the access gateway drops app sessions).
// Call before serving.
func (s *Server) OnRevokeUser(fn func(ctx context.Context, tx store.Tx, userID string) error) {
	s.revoke = append(s.revoke, fn)
}

func (s *Server) revokeUser(ctx context.Context, tx store.Tx, userID string) error {
	for _, fn := range s.revoke {
		if err := fn(ctx, tx, userID); err != nil {
			return err
		}
	}
	return nil
}

// SessionPrincipal resolves the browser's control-plane session cookie (never
// an API key) for server-rendered control-host pages such as the access
// gateway's authorize step. It returns nil when signed out. Like the API, it
// renews the cookie when the session is past half its lifetime.
func (s *Server) SessionPrincipal(w http.ResponseWriter, r *http.Request) (*auth.Principal, error) {
	c, err := r.Cookie(s.cookieName())
	if err != nil || c.Value == "" {
		return nil, nil
	}
	return s.principalFromSession(r.Context(), w, c.Value)
}

// EndSession signs p's control-plane session out, revokes the user's app
// sessions and clears the cookie.
func (s *Server) EndSession(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p != nil && p.SessionID != "" {
		if _, err := s.st.Write(r.Context(), func(tx store.Tx) error {
			if err := store.DeleteSession(r.Context(), tx, p.SessionID); err != nil {
				return err
			}
			return s.revokeUser(r.Context(), tx, p.UserID)
		}); err != nil {
			return err
		}
	}
	s.clearCookie(w)
	return nil
}
