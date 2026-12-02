package connectors

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

// Composio (https://composio.dev) holds third-party OAuth accounts and runs
// tools with them. A composio connection stores a Composio project API key;
// calls through it are pinned to <COMPOSIO_BASE_URL>/api/v3.1, carry the key
// as x-api-key, and may only reach the endpoints below, with Composio's
// user_id always set by hoard: "app" bindings act as one identity per app,
// "viewer" bindings as the signed-in visitor whose request is running. The
// function never sees the key and can't pick another user's identity.

// composioAPIPath is the API version every composio call is pinned to.
const composioAPIPath = "/api/v3.1"

// ViewerHeader carries the per-request viewer token from the runtime shim.
const ViewerHeader = "X-Hoard-Viewer-Token"

// Headers that select a Composio credential or project. Only hoard's
// x-api-key reaches Composio (it rejects requests with two credentials).
var composioDrop = map[string]bool{"X-Api-Key": true, "X-User-Api-Key": true, "X-Org-Api-Key": true,
	"X-Org-Id": true, "X-Project-Id": true}

// Execute-body fields a function may not send: picking an account directly
// (it could belong to another user) or supplying credentials or a base URL
// that the stored account's token would be sent with.
var composioForbiddenFields = []string{"connected_account_id", "custom_auth_params", "custom_connection_data"}

var composioSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,199}$`)

// ComposioUserID is the Composio user_id a binding acts as: one per app, or
// one per (app, visitor). Scoping by app means a visitor's accounts connected
// through one app are never usable by another.
func ComposioUserID(appID, viewerID string) string {
	if viewerID == "" {
		return "hoard:app:" + appID
	}
	return "hoard:app:" + appID + ":user:" + viewerID
}

// composioCall is a vetted Composio request.
type composioCall struct {
	query string
	body  []byte
	// account is set for GET/DELETE /connected_accounts/{id}: hoard first
	// checks the account belongs to userID.
	account string
}

func composioDenied(method, p string) error {
	return &callError{http.StatusForbidden, "not_allowed", fmt.Sprintf(
		"Composio %s %s isn't available to functions. Allowed: GET /tools, GET /tools/{slug}, GET /toolkits, GET /toolkits/{slug}, POST /tools/execute/{slug}, POST /connected_accounts/link, GET /connected_accounts, GET or DELETE /connected_accounts/{id} (paths are relative to %s).",
		method, p, composioAPIPath)}
}

// vetComposio checks a call against the endpoints functions may use and
// forces user_id. p is the decoded, normalized path relative to /api/v3.1.
func vetComposio(method, p, rawQuery string, body []byte, userID string) (*composioCall, error) {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, &callError{http.StatusBadRequest, "invalid_path", "The query string is not valid."}
	}
	// No endpoint takes a user from the query except the list, where hoard
	// sets it; drop every spelling (user_ids, user_ids[], entity_id...).
	for k := range q {
		if l := strings.ToLower(k); strings.HasPrefix(l, "user_id") || strings.HasPrefix(l, "entity_id") {
			q.Del(k)
		}
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	out := &composioCall{}
	switch {
	case method == http.MethodGet && (p == "/tools" || p == "/toolkits"),
		method == http.MethodGet && len(segs) == 2 && (segs[0] == "tools" || segs[0] == "toolkits") && composioSlug.MatchString(segs[1]):
	case method == http.MethodPost && len(segs) == 3 && segs[0] == "tools" && segs[1] == "execute" &&
		composioSlug.MatchString(segs[2]) && segs[2] != "proxy":
		if out.body, err = composioBody(body, userID, true); err != nil {
			return nil, err
		}
	case method == http.MethodPost && p == "/connected_accounts/link":
		if out.body, err = composioBody(body, userID, false); err != nil {
			return nil, err
		}
	case method == http.MethodGet && p == "/connected_accounts":
		q.Set("user_ids", userID)
	case (method == http.MethodGet || method == http.MethodDelete) && len(segs) == 2 && segs[0] == "connected_accounts" &&
		segs[1] != "link" && composioSlug.MatchString(segs[1]):
		out.account = segs[1]
	default:
		return nil, composioDenied(method, p)
	}
	out.query = q.Encode()
	return out, nil
}

// composioBody sets user_id in a JSON object body (empty = {}).
func composioBody(body []byte, userID string, execute bool) ([]byte, error) {
	m := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(body)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&m); err != nil || m == nil {
			return nil, &callError{http.StatusBadRequest, "bad_request", "Composio request bodies must be a JSON object."}
		}
	}
	if execute {
		for _, f := range composioForbiddenFields {
			if _, ok := m[f]; ok {
				return nil, &callError{http.StatusForbidden, "not_allowed",
					fmt.Sprintf("Composio execute: %q isn't allowed through hoard; Composio picks the account connected for this binding's user.", f)}
			}
		}
	}
	delete(m, "entity_id")
	uid, _ := json.Marshal(userID)
	m["user_id"] = uid
	return json.Marshal(m)
}

// checkComposioAccount confirms a connected account belongs to userID.
func (s *Service) checkComposioAccount(ctx context.Context, conn *Connection, id, userID string) error {
	res, err := s.do(ctx, upstreamCall{conn: conn, method: http.MethodGet, path: "/connected_accounts/" + url.PathEscape(id),
		header: http.Header{}})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var acct struct {
		UserID string `json:"user_id"`
	}
	switch res.StatusCode {
	case http.StatusOK:
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&acct)
	case http.StatusNotFound:
	default:
		return &callError{http.StatusBadGateway, "upstream_error",
			fmt.Sprintf("Composio answered %d while hoard checked who owns connected account %s.", res.StatusCode, id)}
	}
	if acct.UserID == "" || acct.UserID != userID {
		return &callError{http.StatusNotFound, "not_found", fmt.Sprintf("No Composio connected account %s for this binding's user.", id)}
	}
	return nil
}

// composioUser resolves the user_id a call acts as.
func (s *Service) composioUser(r *http.Request, appID, deployID string, b *Binding) (string, error) {
	if b.As != AsViewer {
		return ComposioUserID(appID, ""), nil
	}
	uid, ok := s.viewers.lookup(r.Header.Get(ViewerHeader), appID, deployID)
	if !ok {
		return "", &callError{http.StatusUnauthorized, "viewer_required",
			`This connector acts as the signed-in visitor ("as": "viewer"), so it only works while a function handles a request from a signed-in visitor of a protected app (not after the response, and never on public apps).`}
	}
	return ComposioUserID(appID, uid), nil
}

// viewerGrant ties a per-request token to the visitor of one request.
type viewerGrant struct{ appID, deployID, userID string }

// viewerTokens are live only while the gateway serves the request they
// were minted for.
type viewerTokens struct {
	mu sync.Mutex
	m  map[string]viewerGrant
}

func (v *viewerTokens) lookup(token, appID, deployID string) (string, bool) {
	if token == "" {
		return "", false
	}
	v.mu.Lock()
	g, ok := v.m[token]
	v.mu.Unlock()
	if !ok || g.appID != appID || g.deployID != deployID {
		return "", false
	}
	return g.userID, true
}

// BeginViewer mints the viewer token for one function request by the
// signed-in userID. The token stops working when end is called (the gateway
// calls it once the response is done), so a function can only act as a
// visitor while that visitor's request runs.
func (s *Service) BeginViewer(appID, deployID, userID string) (token string, end func()) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	token = hex.EncodeToString(b)
	s.viewers.mu.Lock()
	s.viewers.m[token] = viewerGrant{appID, deployID, userID}
	s.viewers.mu.Unlock()
	return token, func() {
		s.viewers.mu.Lock()
		delete(s.viewers.m, token)
		s.viewers.mu.Unlock()
	}
}

// composioAPI is the pinned base URL of composio connections.
func (s *Service) composioAPI() string { return s.opts.ComposioBaseURL + composioAPIPath }
