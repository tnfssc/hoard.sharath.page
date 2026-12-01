package connectors

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/db"
)

// fakeProvider is an OAuth2 authorization server plus the API it protects.
type fakeProvider struct {
	*httptest.Server
	callback string

	mu        sync.Mutex
	challenge string // from the authorize URL the test "visited"
	issued    int
	rejected  map[string]bool // access tokens the API answers 401 for
	revoked   bool
	grants    []string
	apiAuth   []string
}

func newFakeProvider(t *testing.T, callback string) *fakeProvider {
	p := &fakeProvider{callback: callback, rejected: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		p.mu.Lock()
		defer p.mu.Unlock()
		f := r.PostForm
		p.grants = append(p.grants, f.Get("grant_type"))
		w.Header().Set("Content-Type", "application/json")
		fail := func(code string) {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"error":%q}`, code)
		}
		if f.Get("client_id") != "cid" || f.Get("client_secret") != "csecret" {
			fail("invalid_client")
			return
		}
		switch f.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(f.Get("code_verifier")))
			if f.Get("code") != "code-1" || f.Get("redirect_uri") != p.callback ||
				base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
				fail("invalid_grant")
				return
			}
			p.issued++
			fmt.Fprintf(w, `{"access_token":"at-%d","refresh_token":"rt-1","expires_in":3600,"token_type":"bearer"}`, p.issued)
		case "refresh_token":
			if p.revoked || f.Get("refresh_token") != "rt-1" {
				fail("invalid_grant")
				return
			}
			p.issued++
			// No new refresh token: hoard must keep the old one.
			fmt.Fprintf(w, `{"access_token":"at-%d","expires_in":3600}`, p.issued)
		default:
			fail("unsupported_grant_type")
		}
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		a := r.Header.Get("Authorization")
		p.apiAuth = append(p.apiAuth, a)
		bad := p.rejected[strings.TrimPrefix(a, "Bearer ")]
		p.mu.Unlock()
		if bad {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"login": "octocat"})
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

func (p *fakeProvider) lastAuth() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.apiAuth) == 0 {
		return ""
	}
	return p.apiAuth[len(p.apiAuth)-1]
}

// visit reads the authorize URL like the provider would and returns state.
func (p *fakeProvider) visit(t *testing.T, authorizeURL string) string {
	t.Helper()
	u, err := url.Parse(authorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !strings.HasPrefix(authorizeURL, p.URL+"/authorize?") || q.Get("client_id") != "cid" ||
		q.Get("redirect_uri") != p.callback || q.Get("code_challenge_method") != "S256" ||
		q.Get("response_type") != "code" || q.Get("scope") != "read,write" || q.Get("prompt") != "consent" {
		t.Fatalf("authorize URL: %s", authorizeURL)
	}
	p.mu.Lock()
	p.challenge = q.Get("code_challenge")
	p.mu.Unlock()
	return q.Get("state")
}

func TestOAuthFlow(t *testing.T) {
	h := newHarness(t, db.DriverSQLite)
	prov := newFakeProvider(t, h.svc.opts.CallbackURL)
	clock := time.Now()
	h.svc.now = func() time.Time { return clock }

	// Members can't register OAuth clients; admins can, the secret stays hidden.
	if code, _ := h.api("usr_x", "PUT", "/connectors/oauth-clients/fake", map[string]any{"clientId": "cid", "clientSecret": "csecret"}); code != 403 {
		t.Fatalf("member registers client: %d", code)
	}
	h.mustAPI("usr_a", "PUT", "/connectors/oauth-clients/fake", map[string]any{
		"clientId": "cid", "clientSecret": "csecret", "authUrl": prov.URL + "/authorize", "tokenUrl": prov.URL + "/token",
		"baseUrl": prov.URL + "/api", "scopes": []string{"read", "write"},
		"options": map[string]any{"scopeSeparator": ",", "authParams": map[string]string{"prompt": "consent"}},
	}, http.StatusCreated)
	list := h.mustAPI("usr_x", "GET", "/connectors/oauth-clients", nil, 200)
	if s := fmt.Sprint(list); strings.Contains(s, "csecret") || !strings.Contains(s, "fake") {
		t.Fatalf("client list: %s", s)
	}
	// Presets fill endpoints.
	gh := h.mustAPI("usr_a", "PUT", "/connectors/oauth-clients/github", map[string]any{"clientId": "a", "clientSecret": "b"}, 201)
	if c := gh["oauthClient"].(map[string]any); c["tokenUrl"] != Presets["github"].TokenURL || c["preset"] != "github" {
		t.Fatalf("preset: %v", c)
	}

	out := h.mustAPI("usr_x", "POST", "/connectors/connections", map[string]any{
		"name": "gh", "scope": "owner", "kind": "oauth2", "oauthClient": "fake"}, http.StatusCreated)
	conn := out["connection"].(map[string]any)
	if conn["status"] != StatusPending || conn["ref"] != "owner:gh" {
		t.Fatalf("pending connection: %v", conn)
	}
	connID := conn["id"].(string)
	state := prov.visit(t, out["authorizeUrl"].(string))

	app := h.newApp("dash")
	dep := h.mustDeploy("usr_x", app, `{"publicData":true,"connectors":{"gh":{"connection":"owner:gh"}}}`)
	if w := h.call(app, dep, "gh", "GET", "/user", ""); w.Code != 409 || errCode(w) != "connection_not_ready" {
		t.Fatalf("before authorizing: %d %s", w.Code, w.Body.String())
	}

	// Another member's browser can't complete X's flow (state is bound to X).
	if code, res := h.api("usr_y", "GET", CallbackPath+"?state="+url.QueryEscape(state)+"&code=code-1", nil); code != 400 ||
		!strings.Contains(fmt.Sprint(res), "member who started it") {
		t.Fatalf("callback as Y: %d %v", code, res)
	}
	out = h.mustAPI("usr_x", "POST", "/connectors/connections/"+connID+"/authorize", nil, 200)
	state = prov.visit(t, out["authorizeUrl"].(string))
	res := h.mustAPI("usr_x", "GET", CallbackPath+"?state="+url.QueryEscape(state)+"&code=code-1", nil, 200)
	if !strings.Contains(fmt.Sprint(res), "Connected owner:gh") {
		t.Fatalf("callback: %v", res)
	}
	// Single use.
	if code, _ := h.api("usr_x", "GET", CallbackPath+"?state="+url.QueryEscape(state)+"&code=code-1", nil); code != 400 {
		t.Fatalf("state reuse: %d", code)
	}
	var sealed string
	h.st.DB().QueryRow(`SELECT secret FROM connections WHERE id = ?`, connID).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, "at-1") || strings.Contains(sealed, "rt-1") {
		t.Fatalf("tokens not encrypted at rest: %q", sealed)
	}

	if w := h.call(app, dep, "gh", "GET", "/user", ""); w.Code != 200 || prov.lastAuth() != "Bearer at-1" {
		t.Fatalf("call: %d %s %q", w.Code, w.Body.String(), prov.lastAuth())
	}

	// Expiry: the next call refreshes first (and keeps the refresh token).
	clock = clock.Add(2 * time.Hour)
	if w := h.call(app, dep, "gh", "GET", "/user", ""); w.Code != 200 || prov.lastAuth() != "Bearer at-2" {
		t.Fatalf("after expiry: %d %q", w.Code, prov.lastAuth())
	}
	// Upstream rejects a token early: refresh once and retry.
	prov.mu.Lock()
	prov.rejected["at-2"] = true
	prov.mu.Unlock()
	if w := h.call(app, dep, "gh", "GET", "/user", ""); w.Code != 200 || prov.lastAuth() != "Bearer at-3" {
		t.Fatalf("401 retry: %d %q", w.Code, prov.lastAuth())
	}

	// Revoked refresh token: actionable error, connection flagged.
	prov.mu.Lock()
	prov.revoked = true
	prov.mu.Unlock()
	clock = clock.Add(2 * time.Hour)
	w := h.call(app, dep, "gh", "GET", "/user", "")
	if w.Code != 409 || errCode(w) != "connection_error" || !strings.Contains(w.Body.String(), "reconnected") {
		t.Fatalf("revoked: %d %s", w.Code, w.Body.String())
	}
	got := h.mustAPI("usr_x", "GET", "/connectors/connections/"+connID, nil, 200)["connection"].(map[string]any)
	if got["status"] != StatusError || !strings.Contains(got["lastError"].(string), "invalid_grant") {
		t.Fatalf("status after revoke: %v", got)
	}

	// Reconnect with a returnTo: the browser lands back in the console.
	prov.mu.Lock()
	prov.revoked = false
	prov.mu.Unlock()
	out = h.mustAPI("usr_x", "POST", "/connectors/connections/"+connID+"/authorize", map[string]any{"returnTo": "/connections"}, 200)
	state = prov.visit(t, out["authorizeUrl"].(string))
	res = h.mustAPI("usr_x", "GET", CallbackPath+"?state="+url.QueryEscape(state)+"&code=code-1", nil, http.StatusSeeOther)
	if res["location"] != "/connections?connection=owner%3Agh&status=connected" {
		t.Fatalf("returnTo redirect: %v", res)
	}
	if w := h.call(app, dep, "gh", "GET", "/user", ""); w.Code != 200 {
		t.Fatalf("after reconnect: %d %s", w.Code, w.Body.String())
	}
	if code, _ := h.api("usr_x", "POST", "/connectors/connections/"+connID+"/authorize", map[string]any{"returnTo": "https://evil.example"}); code != 400 {
		t.Fatalf("absolute returnTo accepted: %d", code)
	}
	if fmt.Sprint(prov.grants) != "[authorization_code refresh_token refresh_token refresh_token authorization_code]" {
		t.Fatalf("grants: %v", prov.grants)
	}
}
