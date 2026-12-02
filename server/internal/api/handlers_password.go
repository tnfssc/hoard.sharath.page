package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/mail"
	"hoard.sharath.page/server/internal/store"
)

// Password reset. A reset token is 256 random bits, shown only in the email
// or the admin-issued link, and stored as its SHA-256. It is single-use and
// lives 30 minutes. A successful reset signs the user out everywhere and ends
// their app sessions, but does not sign the browser in: they sign in again.
//
// Enumeration: request-reset answers 200 whether or not the address has an
// account, and sends nothing when it doesn't. Mail goes out in the background
// so response time doesn't reveal the account either.

const resetTTL = 30 * time.Minute

var errResetInvalid = &apiError{http.StatusGone, "reset_invalid", "This reset link is invalid or has expired. Request a new one."}

var errMailDisabled = &apiError{http.StatusNotFound, "mail_disabled", "Email is not set up on this server. Ask an admin for a reset link."}

// resetURL is where the reset page lives. The token sits in the fragment so
// it is never sent to the server or written to request logs.
func (s *Server) resetURL(token string) string {
	return s.cfg.BaseURL.String() + "/reset-password#token=" + token
}

// issueReset replaces the user's open reset tokens with a fresh one.
func (s *Server) issueReset(ctx context.Context, userID string) (token string, expiresAt int64, err error) {
	now := s.now()
	token = auth.NewToken()
	expiresAt = now.Add(resetTTL).UnixMilli()
	_, err = s.st.Write(ctx, func(tx store.Tx) error {
		if err := store.DeleteOpenPasswordResets(ctx, tx, userID); err != nil {
			return err
		}
		return store.CreatePasswordReset(ctx, tx, auth.HashToken(token), userID, now.UnixMilli(), expiresAt)
	})
	return token, expiresAt, err
}

type forgotBody struct {
	Email string `json:"email"`
}

// forgotPassword is POST /auth/password/forgot. Always 200 for a well-formed
// address when mail is on, whatever the account state.
func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) error {
	var b forgotBody
	if err := decode(r, &b); err != nil {
		return err
	}
	if !s.mailer.Enabled() {
		return errMailDisabled
	}
	email := store.NormalizeEmail(b.Email)
	if !validEmail(email) {
		return errInvalid("Enter a valid email address.")
	}
	ctx := r.Context()
	now := s.now()
	// Limits count requests, not accounts, so hitting one looks the same as
	// an unknown address: a silent 200.
	if s.limiter.allow("reset:ip:"+clientIP(r), now) && s.resetLimiter.allow("reset:email:"+email, now) {
		u, err := store.UserByEmail(ctx, s.st.DB(), email)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return err
		case u.BannedAt == nil:
			token, _, err := s.issueReset(ctx, u.ID)
			if err != nil {
				return err
			}
			s.sendResetAsync(u.ID, u.Email, s.resetURL(token))
		}
	}
	return okNil(w, map[string]any{"ok": true})
}

// sendResetAsync delivers the reset email without holding the request.
func (s *Server) sendResetAsync(userID, to, link string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := s.mailer.Send(ctx, mail.ResetMessage(to, link, int(resetTTL/time.Minute))); err != nil {
			slog.ErrorContext(ctx, "password reset email failed", "user", userID, "err", err)
		}
	}()
}

type resetBody struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// resetPassword is POST /auth/password/reset: token plus new password.
func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) error {
	var b resetBody
	if err := decode(r, &b); err != nil {
		return err
	}
	if !s.limiter.allow("reset:ip:"+clientIP(r), s.now()) {
		return &apiError{http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again."}
	}
	// Check the password before consuming the token, so a typo doesn't burn the link.
	hash, err := auth.HashPassword(b.Password)
	if err != nil {
		return errInvalid("Password must be 8 to 256 characters.")
	}
	ctx := r.Context()
	now := s.now()
	_, err = s.st.Write(ctx, func(tx store.Tx) error {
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
		if err := store.DeleteUserSessions(ctx, tx, userID); err != nil {
			return err
		}
		return s.revokeUser(ctx, tx, userID)
	})
	if err != nil {
		return err
	}
	return okNil(w, map[string]any{"ok": true})
}

type adminResetBody struct {
	// Deliver is "email" or "link". Default: email when mail is on, else link.
	Deliver string `json:"deliver"`
}

// adminIssuePasswordReset is POST /admin/users/{id}/password-reset. With
// deliver "link" the URL comes back in the response for the admin to hand
// over; with "email" it is mailed to the user and not returned.
func (s *Server) adminIssuePasswordReset(w http.ResponseWriter, r *http.Request) error {
	if err := auth.RequirePlatformAdmin(principal(r)); err != nil {
		return err
	}
	var b adminResetBody
	if r.ContentLength != 0 {
		if err := decode(r, &b); err != nil {
			return err
		}
	}
	deliver := b.Deliver
	if deliver == "" {
		deliver = "link"
		if s.mailer.Enabled() {
			deliver = "email"
		}
	}
	if deliver != "email" && deliver != "link" {
		return errInvalid("deliver must be email or link.")
	}
	if deliver == "email" && !s.mailer.Enabled() {
		return errMailDisabled
	}
	ctx := r.Context()
	u, err := store.UserByID(ctx, s.st.DB(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if u.BannedAt != nil {
		return errForbidden("Unban this account before resetting its password.")
	}
	token, expiresAt, err := s.issueReset(ctx, u.ID)
	if err != nil {
		return err
	}
	link := s.resetURL(token)
	res := map[string]any{"expiresAt": expiresAt, "emailed": false}
	if deliver == "email" {
		if err := s.mailer.Send(ctx, mail.ResetMessage(u.Email, link, int(resetTTL/time.Minute))); err != nil {
			slog.ErrorContext(ctx, "admin password reset email failed", "user", u.ID, "err", err)
			return &apiError{http.StatusBadGateway, "mail_failed", "Could not send the email. Check the SMTP settings, or issue a link instead."}
		}
		res["emailed"] = true
	} else {
		res["url"] = link
	}
	return okNil(w, res)
}
