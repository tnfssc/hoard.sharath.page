package connectors

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/store"
)

const stateTTL = 10 * time.Minute

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// authorizeURL starts an authorization-code + PKCE flow for c as userID and
// returns the provider URL to send the user to. The state is bound to the
// user: the callback only completes in a session of the same user, so a
// stranger can't attach their account to someone else's connection (or
// trick someone into attaching theirs).
func (s *Service) authorizeURL(ctx context.Context, c *Connection, cl *OAuthClient, userID, returnTo string) (string, error) {
	state, verifier := randomToken(), randomToken()
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	sealedVerifier := s.box.Seal([]byte(verifier), c.ID, "pkce")
	now := s.now()
	if _, err := s.st.Write(ctx, func(tx store.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM connector_oauth_states WHERE expires_at < ?`, now.UnixMilli()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO connector_oauth_states (state_hash, connection_id, user_id, verifier, return_to, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`, hashState(state), c.ID, userID, sealedVerifier, returnTo, now.Add(stateTTL).UnixMilli())
		return err
	}); err != nil {
		return "", err
	}
	u, err := url.Parse(cl.AuthURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	for k, v := range cl.Options.AuthParams {
		q.Set(k, v)
	}
	q.Set("response_type", "code")
	q.Set("client_id", cl.ClientID)
	q.Set("redirect_uri", s.opts.CallbackURL)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	scopes := c.Scopes
	if len(scopes) == 0 {
		scopes = cl.Scopes
	}
	if len(scopes) > 0 {
		sep := cl.Options.ScopeSeparator
		if sep == "" {
			sep = " "
		}
		q.Set("scope", strings.Join(scopes, sep))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// pendingState is a consumed connector_oauth_states row.
type pendingState struct {
	ConnectionID string
	UserID       string
	Verifier     string
	ReturnTo     string
	ExpiresAt    int64
}

// takeState consumes a state (single use).
func (s *Service) takeState(ctx context.Context, state string) (*pendingState, error) {
	var p pendingState
	h := hashState(state)
	_, err := s.st.Write(ctx, func(tx store.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT connection_id, user_id, verifier, return_to, expires_at FROM connector_oauth_states
			WHERE state_hash = ?`, h).Scan(&p.ConnectionID, &p.UserID, &p.Verifier, &p.ReturnTo, &p.ExpiresAt)
		if err != nil {
			return notFound(err)
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM connector_oauth_states WHERE state_hash = ?`, h)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// errOAuth is a provider-side failure shown to the person connecting.
type errOAuth struct{ msg string }

func (e *errOAuth) Error() string { return e.msg }

// tokenResponse covers RFC 6749 plus Slack's {"ok": false, "error": ...}.
type tokenResponse struct {
	AccessToken  string          `json:"access_token"`
	RefreshToken string          `json:"refresh_token"`
	TokenType    string          `json:"token_type"`
	ExpiresIn    json.Number     `json:"expires_in"`
	Error        string          `json:"error"`
	ErrorDesc    string          `json:"error_description"`
	OK           *bool           `json:"ok"`
	Scope        json.RawMessage `json:"scope"`
}

// tokenRequest posts a grant to the client's token endpoint.
func (s *Service) tokenRequest(ctx context.Context, cl *OAuthClient, form url.Values) (*tokenResponse, error) {
	secret, err := s.box.Open(cl.sealedSecret, cl.ID, "client_secret")
	if err != nil {
		return nil, &errOAuth{"The OAuth client secret can't be decrypted (the server secret changed); an org admin must re-enter it."}
	}
	if cl.Options.TokenAuth == "basic" {
		form.Del("client_secret")
	} else {
		form.Set("client_id", cl.ClientID)
		form.Set("client_secret", string(secret))
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cl.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "hoard-connectors")
	if cl.Options.TokenAuth == "basic" {
		req.SetBasicAuth(url.QueryEscape(cl.ClientID), url.QueryEscape(string(secret)))
	}
	res, err := s.upstream.Do(req)
	if err != nil {
		return nil, &errOAuth{"Could not reach the provider's token endpoint: " + scrubErr(err)}
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, &errOAuth{"Reading the token response failed."}
	}
	var tr tokenResponse
	ct, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if ct == "application/x-www-form-urlencoded" || ct == "text/plain" {
		v, _ := url.ParseQuery(string(body))
		tr = tokenResponse{AccessToken: v.Get("access_token"), RefreshToken: v.Get("refresh_token"),
			TokenType: v.Get("token_type"), ExpiresIn: json.Number(v.Get("expires_in")), Error: v.Get("error"),
			ErrorDesc: v.Get("error_description")}
	} else {
		dec := json.NewDecoder(strings.NewReader(string(body)))
		dec.UseNumber()
		if err := dec.Decode(&tr); err != nil {
			return nil, &errOAuth{fmt.Sprintf("The token endpoint answered %d with a body that isn't JSON.", res.StatusCode)}
		}
	}
	if tr.Error != "" || (tr.OK != nil && !*tr.OK) {
		msg := tr.Error
		if tr.ErrorDesc != "" {
			msg += ": " + tr.ErrorDesc
		}
		return nil, &errOAuth{"The provider refused the token request (" + msg + ")."}
	}
	if res.StatusCode >= 300 || tr.AccessToken == "" {
		return nil, &errOAuth{fmt.Sprintf("The token endpoint answered %d without an access token.", res.StatusCode)}
	}
	return &tr, nil
}

func (s *Service) credentialFrom(tr *tokenResponse, prev *credential) *credential {
	cred := &credential{AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken, TokenType: tr.TokenType}
	if cred.RefreshToken == "" && prev != nil {
		cred.RefreshToken = prev.RefreshToken // providers may not rotate it
	}
	if n, err := strconv.ParseInt(string(tr.ExpiresIn), 10, 64); err == nil && n > 0 {
		cred.ExpiresAt = s.now().Add(time.Duration(n) * time.Second).UnixMilli()
	}
	return cred
}

// Callback completes a flow for the signed-in userID and returns the
// connection and where to send the browser.
func (s *Service) Callback(ctx context.Context, userID, state, code, providerErr string) (*Connection, string, error) {
	if state == "" {
		return nil, "", &errOAuth{"The provider didn't return a state; start connecting again."}
	}
	p, err := s.takeState(ctx, state)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", &errOAuth{"This authorization link is unknown or was already used; start connecting again."}
	}
	if err != nil {
		return nil, "", err
	}
	if s.now().UnixMilli() > p.ExpiresAt {
		return nil, p.ReturnTo, &errOAuth{"This authorization took longer than 10 minutes; start connecting again."}
	}
	if p.UserID != userID {
		return nil, p.ReturnTo, &errOAuth{"Finish connecting in a browser signed in to hoard as the member who started it."}
	}
	var orgID string
	if err := s.st.DB().QueryRowContext(ctx, `SELECT org_id FROM connections WHERE id = ?`, p.ConnectionID).Scan(&orgID); err != nil {
		return nil, p.ReturnTo, &errOAuth{"The connection was deleted while you were authorizing."}
	}
	c, err := connByID(ctx, s.st.DB(), orgID, p.ConnectionID)
	if err != nil {
		return nil, p.ReturnTo, err
	}
	if providerErr != "" {
		_ = s.saveCredential(ctx, c, nil, statusAfterFailure(c), "Authorization was declined: "+providerErr)
		return c, p.ReturnTo, &errOAuth{"The provider reported: " + providerErr}
	}
	cl, err := clientByName(ctx, s.st.DB(), c.OrgID, c.OAuthClient)
	if err != nil {
		return c, p.ReturnTo, &errOAuth{fmt.Sprintf("The org's OAuth client %q no longer exists.", c.OAuthClient)}
	}
	verifier, err := s.box.Open(p.Verifier, c.ID, "pkce")
	if err != nil {
		return c, p.ReturnTo, &errOAuth{"This authorization can't be verified; start connecting again."}
	}
	tr, err := s.tokenRequest(ctx, cl, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {s.opts.CallbackURL},
		"code_verifier": {string(verifier)},
	})
	if err != nil {
		var oe *errOAuth
		if errors.As(err, &oe) {
			_ = s.saveCredential(ctx, c, nil, statusAfterFailure(c), oe.msg)
		}
		return c, p.ReturnTo, err
	}
	if err := s.saveCredential(ctx, c, s.credentialFrom(tr, nil), StatusReady, ""); err != nil {
		return c, p.ReturnTo, err
	}
	return c, p.ReturnTo, nil
}

// statusAfterFailure keeps a working connection usable when a re-authorize
// attempt fails.
func statusAfterFailure(c *Connection) string {
	if c.Status == StatusReady {
		return StatusReady
	}
	return StatusPending
}

// refresh trades the refresh token for a new access token. Callers hold the
// connection's refresh lock. A refused refresh marks the connection errored
// so its owner sees it needs reconnecting.
func (s *Service) refresh(ctx context.Context, c *Connection, cred *credential) (*credential, error) {
	cl, err := clientByName(ctx, s.st.DB(), c.OrgID, c.OAuthClient)
	if err != nil {
		return nil, &callError{http.StatusConflict, "connection_error",
			fmt.Sprintf("Connection %s uses OAuth client %q, which no longer exists.", c.Ref, c.OAuthClient)}
	}
	tr, err := s.tokenRequest(ctx, cl, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {cred.RefreshToken}})
	if err != nil {
		var oe *errOAuth
		if errors.As(err, &oe) {
			_ = s.saveCredential(ctx, c, nil, StatusError, "Token refresh failed: "+oe.msg)
			return nil, &callError{http.StatusConflict, "connection_error",
				fmt.Sprintf("Connection %s needs to be reconnected by its owner: token refresh failed: %s", c.Ref, oe.msg)}
		}
		return nil, err
	}
	next := s.credentialFrom(tr, cred)
	if err := s.saveCredential(ctx, c, next, StatusReady, ""); err != nil {
		return nil, err
	}
	return next, nil
}
