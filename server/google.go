package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	googleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL    = "https://oauth2.googleapis.com/token"
	googleUserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
	googleCallbackRel = APIPrefix + "/auth/google/callback"
)

func (s *Server) googleStateCookieName() string {
	if s.cfg.Secure() {
		return "__Host-hoard_oauth"
	}
	return "hoard_oauth"
}

func (s *Server) redirectAuthError(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/?auth_error="+url.QueryEscape(msg), http.StatusFound)
}

func (s *Server) handleGoogleStart(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.GoogleEnabled() {
		return &apiError{http.StatusNotFound, "not_found", "Google sign-in is not configured."}
	}
	state := newToken()
	verifier := newToken()
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	http.SetCookie(w, &http.Cookie{
		Name: s.googleStateCookieName(), Value: state + "." + verifier,
		Path: "/", MaxAge: 600, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode,
	})

	authBase := s.googleAuthEndpoint
	if authBase == "" {
		authBase = googleAuthURL
	}
	q := url.Values{
		"client_id":             {s.cfg.GoogleClientID},
		"redirect_uri":          {s.cfg.BaseURL.String() + googleCallbackRel},
		"response_type":         {"code"},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	http.Redirect(w, r, authBase+"?"+q.Encode(), http.StatusFound)
	return nil
}

func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.GoogleEnabled() {
		return &apiError{http.StatusNotFound, "not_found", "Google sign-in is not configured."}
	}
	clearState := func() {
		http.SetCookie(w, &http.Cookie{
			Name: s.googleStateCookieName(), Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode,
		})
	}
	defer clearState()

	if errParam := r.URL.Query().Get("error"); errParam != "" {
		s.redirectAuthError(w, r, "Google sign-in was cancelled.")
		return nil
	}
	c, err := r.Cookie(s.googleStateCookieName())
	if err != nil {
		s.redirectAuthError(w, r, "Sign-in session expired. Try again.")
		return nil
	}
	wantState, verifier, ok := strings.Cut(c.Value, ".")
	gotState := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if !ok || code == "" || len(gotState) != len(wantState) || subtle.ConstantTimeCompare([]byte(gotState), []byte(wantState)) != 1 {
		s.redirectAuthError(w, r, "Invalid Google sign-in state. Try again.")
		return nil
	}

	accessTok, err := s.exchangeGoogleCode(r.Context(), code, verifier)
	if err != nil {
		slog.ErrorContext(r.Context(), "google token exchange failed", "err", err)
		s.redirectAuthError(w, r, "Google sign-in failed. Try again.")
		return nil
	}
	info, err := s.fetchGoogleUserInfo(r.Context(), accessTok)
	if err != nil || !info.EmailVerified || !validEmail(info.Email) {
		if err != nil {
			slog.ErrorContext(r.Context(), "google userinfo failed", "err", err)
		}
		s.redirectAuthError(w, r, "Could not verify your Google email address.")
		return nil
	}

	email := strings.ToLower(strings.TrimSpace(info.Email))
	name := strings.TrimSpace(info.Name)
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	if len(name) > 100 {
		name = name[:100]
	}

	now := s.now()
	tok := newToken()
	exp := now.Add(s.cfg.SessionTTL)
	var denied string
	var bootstrapped bool
	if err := s.db.Write(r.Context(), func(tx *sql.Tx) error {
		var uid string
		err := tx.QueryRowContext(r.Context(), `SELECT id FROM users WHERE email = ?`, email).Scan(&uid)
		if errors.Is(err, sql.ErrNoRows) {
			var n int
			if err := tx.QueryRowContext(r.Context(), `SELECT count(*) FROM users`).Scan(&n); err != nil {
				return err
			}
			if n > 0 && s.cfg.SignupMode != "open" && !s.cfg.IsAllowedEmail(email) {
				denied = "Sign-ups are closed on this server."
				return nil
			}
			bootstrapped = n == 0
			uid = newID("usr")
			if _, err := tx.ExecContext(r.Context(), `INSERT INTO users (id, email, name, password_hash, created_at) VALUES (?, ?, ?, '', ?)`,
				uid, email, name, now.UnixMilli()); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		_, err = tx.ExecContext(r.Context(), `INSERT INTO sessions (id, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
			hashToken(tok), uid, now.UnixMilli(), exp.UnixMilli())
		return err
	}); err != nil {
		return err
	}
	if denied != "" {
		s.redirectAuthError(w, r, denied)
		return nil
	}
	if bootstrapped {
		s.ImportLegacyFiles(r.Context())
	}
	s.setCookie(w, tok, exp)
	http.Redirect(w, r, "/", http.StatusFound)
	return nil
}

func (s *Server) googleHTTP() *http.Client {
	if s.oauthHTTP != nil {
		return s.oauthHTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (s *Server) exchangeGoogleCode(ctx context.Context, code, verifier string) (string, error) {
	endpoint := s.googleTokenEndpoint
	if endpoint == "" {
		endpoint = googleTokenURL
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {s.cfg.GoogleClientID},
		"client_secret": {s.cfg.GoogleClientSecret},
		"redirect_uri":  {s.cfg.BaseURL.String() + googleCallbackRel},
		"code":          {code},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.googleHTTP().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", errors.New("google token endpoint returned " + res.Status)
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", errors.New("missing access_token in google response")
	}
	return out.AccessToken, nil
}

type googleUserInfo struct {
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
}

func (s *Server) fetchGoogleUserInfo(ctx context.Context, accessToken string) (googleUserInfo, error) {
	endpoint := s.googleUserInfoEndpoint
	if endpoint == "" {
		endpoint = googleUserInfoURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return googleUserInfo{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	res, err := s.googleHTTP().Do(req)
	if err != nil {
		return googleUserInfo{}, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return googleUserInfo{}, errors.New("google userinfo endpoint returned " + res.Status)
	}
	var info googleUserInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return googleUserInfo{}, err
	}
	return info, nil
}
