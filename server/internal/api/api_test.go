package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

func newTestServer(t *testing.T, driver string, env map[string]string) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	conn, err := db.Open(context.Background(), driver, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, store.New(conn))
	s.limiter = newLimiter(1000, 60_000_000_000)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
}

type client struct {
	t      *testing.T
	base   string
	http   *http.Client
	bearer string
	noCSRF bool
	header map[string]string
}

func newClient(t *testing.T, srv *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: srv.URL + Prefix, http: &http.Client{Jar: jar}}
}

// do sends a request and decodes the JSON response into a map.
func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if !c.noCSRF {
		req.Header.Set(CSRFHeader, "1")
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	for k, v := range c.header {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (c *client) must(want int, method, path string, body any) map[string]any {
	c.t.Helper()
	got, out := c.do(method, path, body)
	if got != want {
		c.t.Fatalf("%s %s = %d %v, want %d", method, path, got, out, want)
	}
	return out
}

func errCode(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func str(m map[string]any, path ...string) string {
	var cur any = m
	for _, p := range path {
		mm, _ := cur.(map[string]any)
		cur = mm[p]
	}
	s, _ := cur.(string)
	return s
}

// Both drivers run the full flow: SQL must stay portable.
func TestPlatformFlow(t *testing.T) {
	for _, d := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(d, func(t *testing.T) { platformFlow(t, d) })
	}
}

// The console and the apps may share a domain: panel.hoard.test and apps at
// <label>.<org>.hoard.test. An org slugged "panel" would own the control
// host's name, so it is refused even though "panel" isn't on the static list.
func TestOrgSlugSharingControlDomain(t *testing.T) {
	srv := newTestServer(t, db.DriverSQLite, map[string]string{"BASE_URL": "http://panel.hoard.test", "APPS_DOMAIN": "hoard.test"})
	c := newClient(t, srv)
	if tmpl := c.must(200, "GET", "/config", nil)["appUrlTemplate"]; tmpl != "http://{label}.{org}.hoard.test/" {
		t.Fatalf("appUrlTemplate: %v", tmpl)
	}
	c.must(201, "POST", "/auth/sign-up", map[string]string{"name": "A", "email": "a@x.io", "password": "password1"})
	if out := c.must(400, "POST", "/orgs", map[string]string{"name": "Panel"}); errCode(out) != "invalid_slug" {
		t.Fatalf("control host's label as org slug: %v", out)
	}
	if out := c.must(201, "POST", "/orgs", map[string]string{"name": "Panels"}); str(out, "org", "slug") != "panels" {
		t.Fatalf("neighbouring slug: %v", out)
	}
}

// In the flat scheme orgs have no DNS name of their own, so "panel" is a fine
// slug there, and the template joins label and org in one label.
func TestFlatSchemeConfig(t *testing.T) {
	srv := newTestServer(t, db.DriverSQLite, map[string]string{"BASE_URL": "http://panel.hoard.test", "APPS_DOMAIN": "hoard.test",
		"HOSTNAME_SCHEME": "flat"})
	c := newClient(t, srv)
	if tmpl := c.must(200, "GET", "/config", nil)["appUrlTemplate"]; tmpl != "http://{label}--{org}.hoard.test/" {
		t.Fatalf("appUrlTemplate: %v", tmpl)
	}
	c.must(201, "POST", "/auth/sign-up", map[string]string{"name": "A", "email": "a@x.io", "password": "password1"})
	c.must(201, "POST", "/orgs", map[string]string{"name": "Panel"})
}

func platformFlow(t *testing.T, driver string) {
	srv := newTestServer(t, driver, map[string]string{"BASE_URL": "http://hoard.test"})
	alice := newClient(t, srv)
	bob := newClient(t, srv)
	anon := newClient(t, srv)

	cfg := anon.must(200, "GET", "/config", nil)
	if cfg["needsBootstrap"] != true {
		t.Fatalf("fresh install should need bootstrap: %v", cfg)
	}
	if out := anon.must(200, "GET", "/me", nil); out["user"] != nil {
		t.Fatalf("anon me: %v", out)
	}

	// CSRF header is mandatory for unsafe cookie-capable requests.
	alice.noCSRF = true
	if out := alice.must(403, "POST", "/auth/sign-up", map[string]string{"name": "A", "email": "a@x.io", "password": "password1"}); errCode(out) != "csrf" {
		t.Fatalf("want csrf error, got %v", out)
	}
	alice.noCSRF = false
	// Cross-site browser requests are refused even with the header.
	anon.header = map[string]string{"Sec-Fetch-Site": "cross-site"}
	anon.must(403, "POST", "/auth/sign-in", map[string]string{"email": "a@x.io", "password": "x"})
	anon.header = nil

	// First user becomes platform admin.
	out := alice.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Alice", "email": "Alice@X.io", "password": "password1"})
	if str(out, "user", "email") != "alice@x.io" || out["user"].(map[string]any)["platformAdmin"] != true {
		t.Fatalf("alice: %v", out)
	}
	out = bob.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Bob", "email": "bob@x.io", "password": "password2"})
	if out["user"].(map[string]any)["platformAdmin"] != false {
		t.Fatalf("bob should not be admin: %v", out)
	}
	if out := anon.must(409, "POST", "/auth/sign-up", map[string]string{"name": "B", "email": "bob@x.io", "password": "password3"}); errCode(out) != "conflict" {
		t.Fatalf("duplicate: %v", out)
	}
	if out := anon.must(401, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "wrong-pass"}); errCode(out) != "invalid_credentials" {
		t.Fatalf("bad password: %v", out)
	}

	// Org-scoped routes need an active org.
	if out := alice.must(409, "GET", "/org", nil); errCode(out) != "no_active_org" {
		t.Fatalf("no org: %v", out)
	}
	if out := alice.must(400, "POST", "/orgs", map[string]string{"name": "Admin"}); errCode(out) != "invalid_slug" {
		t.Fatalf("reserved slug: %v", out)
	}
	out = alice.must(201, "POST", "/orgs", map[string]string{"name": "Acme Labs"})
	orgID := str(out, "org", "id")
	if str(out, "org", "slug") != "acme-labs" || out["txid"].(float64) <= 0 {
		t.Fatalf("create org: %v", out)
	}
	if out := bob.must(409, "POST", "/orgs", map[string]string{"name": "Acme Labs"}); errCode(out) != "slug_taken" {
		t.Fatalf("slug taken: %v", out)
	}
	if str(alice.must(200, "GET", "/me", nil), "activeOrg", "id") != orgID {
		t.Fatal("active org not set after create")
	}

	// Tenant comes from the session: bob can't select alice's org.
	bob.must(404, "PUT", "/me/active-org", map[string]string{"orgId": orgID})
	bob.must(201, "POST", "/orgs", map[string]string{"name": "Bobs"})
	if out := bob.must(200, "GET", "/org/members", nil); len(out["members"].([]any)) != 1 {
		t.Fatalf("bob sees foreign members: %v", out)
	}

	// Invitations: link shown to the admin, email must match.
	out = alice.must(201, "POST", "/org/invitations", map[string]string{"email": "bob@x.io"})
	invID := str(out, "invitation", "id")
	if !strings.HasPrefix(str(out, "invitation", "url"), "http://hoard.test/invite/inv_") {
		t.Fatalf("invite url: %v", out)
	}
	if out := anon.must(200, "GET", "/invitations/"+invID, nil); str(out, "org", "name") != "Acme Labs" {
		t.Fatalf("public invite: %v", out)
	}
	carol := newClient(t, srv)
	carol.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Carol", "email": "carol@x.io", "password": "password4"})
	if out := carol.must(403, "POST", "/invitations/"+invID+"/accept", nil); errCode(out) != "invitation_email" {
		t.Fatalf("wrong email accept: %v", out)
	}
	bob.must(200, "POST", "/invitations/"+invID+"/accept", nil)
	if out := bob.must(410, "POST", "/invitations/"+invID+"/accept", nil); errCode(out) != "invitation_used" {
		t.Fatalf("reuse: %v", out)
	}
	if out := bob.must(200, "GET", "/org", nil); str(out, "org", "id") != orgID || str(out, "org", "role") != "member" {
		t.Fatalf("bob org after accept: %v", out)
	}
	// Members can't invite or see the invite list.
	bob.must(403, "POST", "/org/invitations", map[string]string{"email": "z@x.io"})
	bob.must(403, "GET", "/org/invitations", nil)

	// Last admin can't be demoted or removed.
	me := alice.must(200, "GET", "/me", nil)
	aliceID := str(me, "user", "id")
	if out := alice.must(409, "PATCH", "/org/members/"+aliceID, map[string]string{"role": "member"}); errCode(out) != "last_admin" {
		t.Fatalf("last admin: %v", out)
	}
	alice.must(409, "DELETE", "/org/members/"+aliceID, nil)

	// API keys: shown once, bearer works without CSRF, org-bound.
	out = bob.must(201, "POST", "/org/api-keys", map[string]string{"name": "laptop"})
	key := str(out, "key")
	keyID := str(out, "apiKey", "id")
	if !strings.HasPrefix(key, "hrd_") {
		t.Fatalf("key: %v", out)
	}
	if keys := alice.must(200, "GET", "/org/api-keys", nil)["apiKeys"].([]any); len(keys) != 1 || strings.Contains(toJSON(keys), key) {
		t.Fatalf("key list leaks or misses key: %v", keys)
	}
	agent := newClient(t, srv)
	agent.bearer, agent.noCSRF = key, true
	if out := agent.must(200, "GET", "/org", nil); str(out, "org", "id") != orgID {
		t.Fatalf("bearer org: %v", out)
	}
	agent.must(403, "POST", "/org/api-keys", map[string]string{"name": "nested"})
	agent.must(403, "PUT", "/me/active-org", map[string]string{"orgId": orgID})
	bad := newClient(t, srv)
	bad.bearer = "hrd_" + strings.Repeat("x", 43)
	bad.must(401, "GET", "/me", nil)

	// Platform admin only, and only via session.
	bob.must(403, "GET", "/admin/stats", nil)
	aliceKey := str(alice.must(201, "POST", "/org/api-keys", map[string]string{"name": "ci"}), "key")
	adminAgent := newClient(t, srv)
	adminAgent.bearer = aliceKey
	adminAgent.must(403, "GET", "/admin/users", nil)
	stats := alice.must(200, "GET", "/admin/stats", nil)["stats"].(map[string]any)
	if stats["users"].(float64) != 3 || stats["orgs"].(float64) != 2 {
		t.Fatalf("stats: %v", stats)
	}

	// Quotas: overrides per field, null = default.
	out = alice.must(200, "PUT", "/admin/orgs/"+orgID+"/quota", map[string]any{"maxApps": 3, "storageBytes": nil})
	if out["limits"].(map[string]any)["maxApps"].(float64) != 3 {
		t.Fatalf("quota: %v", out)
	}
	alice.must(400, "PUT", "/admin/orgs/"+orgID+"/quota", map[string]any{"maxApps": -1})
	usage := bob.must(200, "GET", "/org/usage", nil)
	if usage["limits"].(map[string]any)["maxApps"].(float64) != 3 || usage["limits"].(map[string]any)["storageBytes"].(float64) != 1<<30 {
		t.Fatalf("usage: %v", usage)
	}

	// Ban: sessions die, keys stop working, sign-in refused.
	users := alice.must(200, "GET", "/admin/users", nil)["users"].([]any)
	var bobID string
	for _, u := range users {
		if u.(map[string]any)["email"] == "bob@x.io" {
			bobID = u.(map[string]any)["id"].(string)
		}
	}
	alice.must(403, "PATCH", "/admin/users/"+aliceID, map[string]any{"banned": true})
	alice.must(200, "PATCH", "/admin/users/"+bobID, map[string]any{"banned": true, "banReason": "spam"})
	if out := bob.must(200, "GET", "/me", nil); out["user"] != nil {
		t.Fatalf("banned session still valid: %v", out)
	}
	agent.must(403, "GET", "/org", nil)
	if out := anon.must(403, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "password2"}); errCode(out) != "banned" {
		t.Fatalf("banned sign-in: %v", out)
	}
	alice.must(200, "PATCH", "/admin/users/"+bobID, map[string]any{"banned": false})
	bob.must(200, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "password2"})

	// Revoked key stops working; member revoking someone else's key is refused.
	alice.must(200, "PATCH", "/admin/users/"+bobID, map[string]any{"platformAdmin": true})
	bob.must(200, "GET", "/admin/stats", nil)
	bob.must(200, "PUT", "/me/active-org", map[string]string{"orgId": orgID})
	aliceKeyID := ""
	for _, k := range alice.must(200, "GET", "/org/api-keys", nil)["apiKeys"].([]any) {
		if k.(map[string]any)["name"] == "ci" {
			aliceKeyID = k.(map[string]any)["id"].(string)
		}
	}
	bob.must(403, "DELETE", "/org/api-keys/"+aliceKeyID, nil)
	bob.must(200, "DELETE", "/org/api-keys/"+keyID, nil)
	agent.must(401, "GET", "/org", nil)

	// Sign-out kills the session.
	alice.must(200, "POST", "/auth/sign-out", nil)
	if out := alice.must(200, "GET", "/me", nil); out["user"] != nil {
		t.Fatalf("signed-out me: %v", out)
	}
}

func TestInviteOnlySignup(t *testing.T) {
	srv := newTestServer(t, db.DriverSQLite, map[string]string{"SIGNUP_MODE": "invite", "ADMIN_EMAILS": "ops@x.io"})
	first := newClient(t, srv)
	first.must(201, "POST", "/auth/sign-up", map[string]string{"name": "First", "email": "first@x.io", "password": "password1"})
	first.must(201, "POST", "/orgs", map[string]string{"name": "Team"})
	stranger := newClient(t, srv)
	stranger.must(403, "POST", "/auth/sign-up", map[string]string{"name": "S", "email": "s@x.io", "password": "password1"})

	inv := str(first.must(201, "POST", "/org/invitations", map[string]string{"email": "ops@x.io", "role": "owner"}), "invitation", "id")
	ops := newClient(t, srv)
	out := ops.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Ops", "email": "ops@x.io", "password": "password1", "invitationId": inv})
	if str(out, "activeOrg", "role") != "admin" || out["user"].(map[string]any)["platformAdmin"] != true {
		t.Fatalf("invited env admin: %v", out)
	}
	// ADMIN_EMAILS admins can't be demoted in the UI.
	opsID := str(out, "user", "id")
	first.must(403, "PATCH", "/admin/users/"+opsID, map[string]any{"platformAdmin": false})
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
