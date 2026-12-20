package api

import (
	"errors"
	"net/http"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

const resetTTL = 30 * time.Minute

var errResetInvalid = &apiError{http.StatusGone, "reset_invalid", "This reset link is invalid or has expired. Ask an admin for a new one."}

type resetBody struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// resetPassword is POST /auth/password/reset: consumes a single-use reset token,
// updates the password, and signs the user out everywhere.
func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) error {
	var b resetBody
	if err := decode(r, &b); err != nil {
		return err
	}
	if !s.limiter.allow("reset:ip:"+clientIP(r), s.now()) {
		return &apiError{http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again."}
	}
	hash, err := auth.HashPassword(b.Password)
	if err != nil {
		return errInvalid("Password must be 8 to 256 characters.")
	}
	ctx := r.Context()
	now := s.now()
	if err := s.st.Write(ctx, func(tx store.Tx) error {
		userID, err := store.ConsumePasswordReset(ctx, tx, auth.HashToken(b.Token), now.UnixMilli())
		if errors.Is(err, store.ErrNotFound) {
			return errResetInvalid
		}
		if err != nil {
			return err
		}
		u, err := store.UserByID(ctx, tx, userID)
		if err != nil {
			return err
		}
		if u.BannedAt != nil {
			return auth.ErrBanned
		}
		if err := store.SetPasswordHash(ctx, tx, userID, hash, now.UnixMilli()); err != nil {
			return err
		}
		return store.DeleteUserSessions(ctx, tx, userID)
	}); err != nil {
		return err
	}
	return okNil(w, map[string]any{"ok": true})
}

// adminIssuePasswordReset is POST /admin/users/{id}/password-reset.
// Returns a single-use reset link for the admin to hand over directly.
func (s *Server) adminIssuePasswordReset(w http.ResponseWriter, r *http.Request) error {
	if err := auth.RequirePlatformAdmin(principal(r)); err != nil {
		return err
	}
	ctx := r.Context()
	u, err := store.UserByID(ctx, s.st.DB(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if u.BannedAt != nil {
		return errForbidden("Unban this account before resetting its password.")
	}
	now := s.now()
	token := auth.NewToken()
	expiresAt := now.Add(resetTTL).UnixMilli()
	if err := s.st.Write(ctx, func(tx store.Tx) error {
		if err := store.DeleteOpenPasswordResets(ctx, tx, u.ID); err != nil {
			return err
		}
		return store.CreatePasswordReset(ctx, tx, auth.HashToken(token), u.ID, now.UnixMilli(), expiresAt)
	}); err != nil {
		return err
	}
	return okNil(w, map[string]any{
		"url":       s.cfg.BaseURL.String() + "/reset-password#token=" + token,
		"expiresAt": expiresAt,
	})
}
