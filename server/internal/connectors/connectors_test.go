package connectors

import (
	"fmt"
	"hoard.sharath.page/server/internal/access"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

func TestBoxRoundTrip(t *testing.T) {
	b, err := NewBox([]byte("server-secret-aaaaaaaa"))
	if err != nil {
		t.Fatal(err)
	}
	sealed := b.Seal([]byte("lin_api_123"), "con_1", "secret")
	if strings.Contains(sealed, "lin_api") {
		t.Fatal("plaintext visible")
	}
	if pt, err := b.Open(sealed, "con_1", "secret"); err != nil || string(pt) != "lin_api_123" {
		t.Fatalf("open: %q %v", pt, err)
	}
	if b.Seal([]byte("x"), "c", "f") == b.Seal([]byte("x"), "c", "f") {
		t.Fatal("nonce reuse")
	}
	// Bound to row and field: no swapping ciphertexts between connections.
	if _, err := b.Open(sealed, "con_2", "secret"); err == nil {
		t.Fatal("opened with another row id")
	}
	if _, err := b.Open(sealed, "con_1", "pkce"); err == nil {
		t.Fatal("opened as another field")
	}
	other, _ := NewBox([]byte("server-secret-bbbbbbbb"))
	if _, err := other.Open(sealed, "con_1", "secret"); err != ErrUnseal {
		t.Fatalf("other key: %v", err)
	}
	if _, err := b.Open("garbage", "con_1", "secret"); err != ErrUnseal {
		t.Fatal("garbage accepted")
	}
}

func TestLoadSecret(t *testing.T) {
	dir := t.TempDir()
	none := func(string) string { return "" }
	s1, err := LoadSecret(dir, none)
	if err != nil || len(s1) != 64 {
		t.Fatalf("generate: %q %v", s1, err)
	}
	info, err := os.Stat(filepath.Join(dir, access.SecretFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", info, err)
	}
	if s2, _ := LoadSecret(dir, none); string(s2) != string(s1) {
		t.Fatal("not stable across loads")
	}
	env := func(k string) string {
		if k == "HOARD_SECRET" {
			return "from-env-0123456789abcdef0123456789"
		}
		return ""
	}
	if s, _ := LoadSecret(dir, env); string(s) != "from-env-0123456789abcdef0123456789" {
		t.Fatal("env must win")
	}
	// A file another component wrote, in any format, is used as is.
	dir2 := t.TempDir()
	os.WriteFile(filepath.Join(dir2, access.SecretFile), []byte("  c29tZSBiYXNlNjQgc2VjcmV0IHZhbHVl \n"), 0o600)
	if s, err := LoadSecret(dir2, none); err != nil || string(s) != "c29tZSBiYXNlNjQgc2VjcmV0IHZhbHVl" {
		t.Fatalf("existing file: %q %v", s, err)
	}
}

func TestParseManifest(t *testing.T) {
	m, err := ParseManifest([]byte(`{"name":"other feature","connectors":{"linear":{"connection":"org:linear-main","allow":["POST /graphql"],"readOnly":true},"gh":{"connection":"owner:github"}},"publicData":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Connectors) != 2 || !m.PublicData || strings.Join(m.Refs(), ",") != "org:linear-main,owner:github" {
		t.Fatalf("%+v %v", m, m.Refs())
	}
	if m, err := ParseManifest([]byte(`{"access":{}}`)); err != nil || len(m.Connectors) != 0 {
		t.Fatal("manifest without connectors")
	}
	for _, bad := range []string{
		`[]`,
		`{"connectors":[]}`,
		`{"connectors":{"x":{"connection":"github"}}}`,
		`{"connectors":{"x":{"connection":"viewer:github"}}}`,
		`{"connectors":{"x":{"connection":"org:GitHub"}}}`,
		`{"connectors":{"x":{"connection":"org:github","alow":[]}}}`,
		`{"connectors":{"x-y":{"connection":"org:github"}}}`,
		`{"connectors":{"x":{"connection":"org:github","allow":["/repos"]}}}`,
		`{"connectors":{"x":{"connection":"org:github","allow":["FETCH /repos"]}}}`,
		`{"connectors":{"x":{"connection":"org:github","allow":["GET /a/../b"]}}}`,
		`{"connectors":{"x":{"connection":"org:github","allow":["GET /a?b=1"]}}}`,
		`{"publicData":"yes"}`,
		`{"connectors":{"x":{"connection":"org:composio","as":"owner"}}}`,
	} {
		if _, err := ParseManifest([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		} else if _, ok := err.(*ManifestError); !ok {
			t.Errorf("%s: not a ManifestError: %v", bad, err)
		}
	}
}

func binding(t *testing.T, readOnly bool, allow ...string) *Binding {
	t.Helper()
	b := &Binding{Connection: "org:x", Allow: allow, ReadOnly: readOnly}
	if err := b.validate("b"); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPermit(t *testing.T) {
	cases := []struct {
		b      *Binding
		method string
		path   string
		want   bool
	}{
		{binding(t, false), "DELETE", "/anything", true},
		{binding(t, true), "GET", "/anything", true},
		{binding(t, true), "HEAD", "/anything", true},
		{binding(t, true), "POST", "/anything", false},
		{binding(t, true, "POST /graphql"), "POST", "/graphql", true},
		{binding(t, true, "POST /graphql"), "GET", "/graphql", false},
		{binding(t, true, "POST /graphql"), "POST", "/graphql2", false},
		{binding(t, false, "GET /repos"), "GET", "/repos/a/b", true},
		{binding(t, false, "GET /repos"), "HEAD", "/repos", true},
		{binding(t, false, "GET /repos"), "GET", "/repository", false},
		{binding(t, false, "GET /repos"), "POST", "/repos/a", false},
		{binding(t, false, "GET /repos/"), "GET", "/repos/x", true},
		{binding(t, false, "GET /search*"), "GET", "/searches", true},
		{binding(t, false, "* /user"), "PATCH", "/user", true},
		{binding(t, true, "* /user"), "PATCH", "/user", false},
		{binding(t, true, "* /user"), "GET", "/user/emails", true},
		{binding(t, false, "GET /"), "GET", "/x/y", true},
	}
	for i, c := range cases {
		if got := c.b.Permit(c.method, c.path); got != c.want {
			t.Errorf("case %d: %v %s %s = %v", i, c.b.Allow, c.method, c.path, got)
		}
	}
}

func TestCleanPath(t *testing.T) {
	for _, ok := range []string{"/", "/user", "/repos/a/b/", "/search%20x", "/a.b/c..d"} {
		if _, err := cleanPath(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "user", "//evil.example/x", "/a/../b", "/a/./b", "/a//b", "/%2e%2e/admin",
		"/a%2Fb", "/a%5cb", "/a\\b", "/%zz", "/a%00"} {
		if _, err := cleanPath(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestDeployChecks(t *testing.T) {
	for _, driver := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(driver, func(t *testing.T) {
			h := newHarness(t, driver)
			app := h.newApp("dash")
			// No manifest, or one without connectors: nothing to check.
			h.mustDeploy("usr_x", app, "")
			h.mustDeploy("usr_x", app, `{"other":1}`)

			if _, err := h.deploy("usr_x", app, `{"connectors":{"l":{"connection":"bogus"}}}`); userCode(err) != "invalid_manifest" {
				t.Fatalf("invalid manifest: %v", err)
			}
			const m = `{"connectors":{"l":{"connection":"org:linear"},"gh":{"connection":"owner:github"}},"publicData":true}`
			_, err := h.deploy("usr_x", app, m)
			if userCode(err) != "connection_not_found" || !strings.Contains(err.Error(), "org:linear, owner:github") {
				t.Fatalf("missing connections: %v", err)
			}
			h.secretConn("usr_a", ScopeOrg, "linear", "https://api.linear.app", "lin_api_1", nil)
			h.secretConn("usr_x", ScopeOwner, "github", "https://api.github.com", "ghp_x", nil)
			dep := h.mustDeploy("usr_x", app, m)
			// Y has no github of their own: X's doesn't count.
			if _, err := h.deploy("usr_y", app, m); userCode(err) != "connection_not_found" || !strings.Contains(err.Error(), "owner:github") {
				t.Fatalf("other member's owner connection: %v", err)
			}
			// Public app without acknowledgement.
			if _, err := h.deploy("usr_x", app, `{"connectors":{"l":{"connection":"org:linear"}}}`); userCode(err) != "public_data_required" {
				t.Fatalf("public ack: %v", err)
			}
			if _, err := h.apps.SetAccessPolicy(h.ctx, orgID, app, []byte(`{"mode":"members"}`)); err != nil {
				t.Fatal(err)
			}
			h.mustDeploy("usr_x", app, `{"connectors":{"l":{"connection":"org:linear"}}}`)
			// Failed deploys leave the earlier deployment active.
			d, err := loadDeploymentBindings(h.ctx, h.st.DB(), dep)
			if err != nil || d.DeployerID != "usr_x" || len(d.Manifest.Connectors) != 2 || !d.Manifest.PublicData {
				t.Fatalf("recorded bindings: %+v %v", d, err)
			}
		})
	}
}

func TestManifestNotServed(t *testing.T) {
	// The gateway hides it via apps.Private.
	if !apps.Private([]string{"hoard.json"}) || apps.Private([]string{"docs", "hoard.json"}) {
		t.Fatal("hoard.json must be private")
	}
}

func TestProxySecretConnection(t *testing.T) {
	h := newHarness(t, db.DriverSQLite)
	other := newUpstream(t, nil)
	up := newUpstream(t, func(mux *http.ServeMux, u *upstream) {
		mux.HandleFunc("/v1/hop", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/v1/me", http.StatusFound)
		})
		mux.HandleFunc("/v1/escape", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
		})
		mux.HandleFunc("/v1/up", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/admin", http.StatusFound)
		})
		mux.HandleFunc("/v1/big", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "20000000")
			w.WriteHeader(200)
		})
	})
	h.secretConn("usr_a", ScopeOrg, "demo", up.URL+"/v1", "sk_live_SECRET", nil)
	h.secretConn("usr_a", ScopeOrg, "keyed", up.URL+"/v1", "KEY123", &AuthConfig{Type: "header", Header: "x-api-key", Prefix: "Token "})
	app := h.newApp("dash")
	dep := h.mustDeploy("usr_x", app, `{"publicData":true,"connectors":{
		"demo":{"connection":"org:demo","allow":["GET /me","GET /hop","GET /escape","GET /up","GET /big","POST /items"],"readOnly":false},
		"ro":{"connection":"org:demo","readOnly":true},
		"keyed":{"connection":"org:keyed"}}}`)

	w := h.call(app, dep, "demo", "GET", "/me?x=1", "", "Authorization", "Bearer forged", "Cookie", "a=b", "X-Hoard-Secret", "s")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"authPresent":true`) {
		t.Fatalf("call: %d %s", w.Code, w.Body.String())
	}
	if got := up.auth[len(up.auth)-1]; got != "Bearer sk_live_SECRET" {
		t.Fatalf("upstream auth %q", got)
	}
	if up.paths[len(up.paths)-1] != "GET /v1/me?x=1" || up.cookies[len(up.cookies)-1] != "" {
		t.Fatalf("upstream saw %v cookies %v", up.paths, up.cookies)
	}
	if strings.Contains(w.Body.String(), "SECRET") || w.Header().Get("Set-Cookie") != "" || errCode(w) != "" {
		t.Fatalf("leaked: %v %s", w.Header(), w.Body.String())
	}
	if len(h.usage) == 0 {
		t.Fatal("not metered")
	}

	w = h.call(app, dep, "keyed", "GET", "/me", "")
	if w.Code != 200 || up.auth[len(up.auth)-1] != "Token KEY123" {
		t.Fatalf("header auth: %d %q", w.Code, up.auth[len(up.auth)-1])
	}

	// Allow rules and readOnly.
	if w := h.call(app, dep, "demo", "GET", "/admin", ""); w.Code != 403 || errCode(w) != "not_allowed" {
		t.Fatalf("rule: %d %s", w.Code, w.Body.String())
	}
	if w := h.call(app, dep, "demo", "POST", "/items", `{"a":1}`); w.Code != 200 {
		t.Fatalf("allowed POST: %d", w.Code)
	}
	if w := h.call(app, dep, "ro", "POST", "/items", `{}`); w.Code != 403 || errCode(w) != "not_allowed" {
		t.Fatalf("readOnly POST: %d", w.Code)
	}
	if w := h.call(app, dep, "ro", "GET", "/anything", ""); w.Code != 200 {
		t.Fatalf("readOnly GET: %d", w.Code)
	}

	// Host pinning: paths can't name another host or climb out of the base.
	n := len(up.paths)
	for _, p := range []string{"//evil.example/x", "http://evil.example/", "/../admin", "/me/%2e%2e/%2e%2e/admin", "/a%2F..%2Fb", "me"} {
		if w := h.call(app, dep, "ro", "GET", p, ""); w.Code != 400 || errCode(w) != "invalid_path" {
			t.Errorf("path %q: %d %s", p, w.Code, w.Body.String())
		}
	}
	if len(up.paths) != n {
		t.Fatalf("bad paths reached upstream: %v", up.paths[n:])
	}

	// Redirects: same origin under the base and allowed → followed; off-host
	// or outside the rules → refused without contacting the other host.
	if w := h.call(app, dep, "demo", "GET", "/hop", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"path":"/v1/me"`) {
		t.Fatalf("same-host redirect: %d %s", w.Code, w.Body.String())
	}
	if w := h.call(app, dep, "demo", "GET", "/escape", ""); w.Code != 502 || errCode(w) != "redirect_blocked" {
		t.Fatalf("off-host redirect: %d %s", w.Code, w.Body.String())
	}
	if len(other.paths) != 0 {
		t.Fatalf("other host was contacted: %v", other.paths)
	}
	if w := h.call(app, dep, "demo", "GET", "/up", ""); w.Code != 502 || errCode(w) != "redirect_blocked" {
		t.Fatalf("redirect outside base: %d %s", w.Code, w.Body.String())
	}
	if w := h.call(app, dep, "demo", "GET", "/big", ""); w.Code != 502 || errCode(w) != "response_too_large" {
		t.Fatalf("big: %d %s", w.Code, w.Body.String())
	}

	// Undeclared binding, bad token, another app's token.
	if w := h.call(app, dep, "nope", "GET", "/me", ""); w.Code != 404 || !strings.Contains(w.Body.String(), "declared: demo, keyed, ro") {
		t.Fatalf("undeclared: %d %s", w.Code, w.Body.String())
	}
	r := h.call(app, dep, "demo", "GET", "/me", "", TokenHeader, "app_x.dep_y.zzz")
	if r.Code != 403 {
		t.Fatalf("forged token: %d", r.Code)
	}
	app2 := h.newApp("other")
	if w := h.call(app2, dep, "demo", "GET", "/me", ""); w.Code != 404 {
		t.Fatalf("token for another app with this deployment: %d", w.Code)
	}

	// Policy switched to public after deploy without the acknowledgement.
	if _, err := h.apps.SetAccessPolicy(h.ctx, orgID, app, []byte(`{"mode":"members"}`)); err != nil {
		t.Fatal(err)
	}
	dep2 := h.mustDeploy("usr_x", app, `{"connectors":{"demo":{"connection":"org:demo"}}}`)
	if w := h.call(app, dep2, "demo", "GET", "/me", ""); w.Code != 200 {
		t.Fatalf("protected app: %d", w.Code)
	}
	if _, err := h.apps.SetAccessPolicy(h.ctx, orgID, app, []byte(`{"mode":"public"}`)); err != nil {
		t.Fatal(err)
	}
	if w := h.call(app, dep2, "demo", "GET", "/me", ""); w.Code != 403 || errCode(w) != "public_data_not_acknowledged" {
		t.Fatalf("public without ack: %d %s", w.Code, w.Body.String())
	}
}

func TestPrivateAddressesBlockedByDefault(t *testing.T) {
	h := newHarness(t, db.DriverSQLite)
	up := newUpstream(t, nil)
	h.secretConn("usr_a", ScopeOrg, "demo", up.URL, "tok", nil)
	app := h.newApp("dash")
	dep := h.mustDeploy("usr_x", app, `{"publicData":true,"connectors":{"demo":{"connection":"org:demo"}}}`)
	h.svc.upstream = newUpstreamClient(false)
	if w := h.call(app, dep, "demo", "GET", "/me", ""); w.Code != 502 || errCode(w) != "upstream_blocked" {
		t.Fatalf("loopback upstream: %d %s", w.Code, w.Body.String())
	}
	if len(up.paths) != 0 {
		t.Fatal("reached loopback")
	}
	h.svc.opts.AllowPrivate = false
	if code, out := h.api("usr_a", "POST", "/connectors/connections", map[string]any{"name": "plain", "scope": "org",
		"kind": "secret", "baseUrl": "http://api.example.com", "secret": "s"}); code != 400 {
		t.Fatalf("http base URL: %d %v", code, out)
	}
}

func TestOwnership(t *testing.T) {
	for _, driver := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(driver, func(t *testing.T) { testOwnership(t, driver) })
	}
}

func testOwnership(t *testing.T, driver string) {
	h := newHarness(t, driver)
	up := newUpstream(t, nil)
	xConn := h.secretConn("usr_x", ScopeOwner, "github", up.URL, "token-of-x", nil)
	yConn := h.secretConn("usr_y", ScopeOwner, "github", up.URL, "token-of-y", nil)
	app := h.newApp("dash")
	const m = `{"publicData":true,"connectors":{"gh":{"connection":"owner:github"}}}`
	depX := h.mustDeploy("usr_x", app, m)
	if w := h.call(app, depX, "gh", "GET", "/user", ""); w.Code != 200 || up.auth[len(up.auth)-1] != "Bearer token-of-x" {
		t.Fatalf("X's deployment: %d %v", w.Code, up.auth)
	}
	// Y edits one file: the new deployment is Y's and uses Y's account, so
	// Y can't ship code that reads X's data.
	res, err := h.apps.PutFile(h.ctx, orgID, "usr_y", app, "api/x.js", strings.NewReader("export default () => new Response('y')"))
	if err != nil {
		t.Fatal(err)
	}
	depY := res.Deployment.ID
	if w := h.call(app, depY, "gh", "GET", "/user", ""); w.Code != 200 || up.auth[len(up.auth)-1] != "Bearer token-of-y" {
		t.Fatalf("Y's deployment: %d %v", w.Code, up.auth)
	}
	for _, a := range up.auth[1:] {
		if a == "Bearer token-of-x" {
			t.Fatal("Y's deployment used X's token")
		}
	}

	// Members can't see, change or test each other's owner connections;
	// admins see them and may delete them.
	if code, _ := h.api("usr_y", "GET", "/connectors/connections/"+xConn, nil); code != 404 {
		t.Fatalf("Y reads X's: %d", code)
	}
	if code, _ := h.api("usr_y", "PATCH", "/connectors/connections/"+xConn, map[string]any{"secret": "mine"}); code != 404 {
		t.Fatalf("Y patches X's: %d", code)
	}
	if code, _ := h.api("usr_y", "POST", "/connectors/connections/"+xConn+"/test", nil); code != 404 {
		t.Fatalf("Y tests X's: %d", code)
	}
	list := h.mustAPI("usr_y", "GET", "/connectors/connections", nil, 200)["connections"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != yConn {
		t.Fatalf("Y's list: %v", list)
	}
	if strings.Contains(strings.ToLower(fmt.Sprint(list)), "token-of") {
		t.Fatal("secret in list")
	}
	if all := h.mustAPI("usr_a", "GET", "/connectors/connections", nil, 200)["connections"].([]any); len(all) != 2 {
		t.Fatalf("admin list: %v", all)
	}
	if code, _ := h.api("usr_a", "PATCH", "/connectors/connections/"+xConn, map[string]any{"secret": "admin"}); code != 403 {
		t.Fatalf("admin patches X's: %d", code)
	}
	// Members can't create org connections.
	if code, _ := h.api("usr_x", "POST", "/connectors/connections", map[string]any{"name": "o", "scope": "org", "kind": "secret",
		"baseUrl": up.URL, "secret": "s"}); code != 403 {
		t.Fatalf("member org connection: %d", code)
	}
	// Test endpoint reports status without the body.
	out := h.mustAPI("usr_x", "POST", "/connectors/connections/"+xConn+"/test", map[string]any{"path": "/user"}, 200)
	if out["ok"] != true || out["status"] != float64(200) {
		t.Fatalf("test: %v", out)
	}

	// X leaves the org: X's deployment can no longer use X's account.
	if _, err := h.st.Write(h.ctx, func(tx store.Tx) error { return store.RemoveMember(h.ctx, tx, orgID, "usr_x") }); err != nil {
		t.Fatal(err)
	}
	if w := h.call(app, depX, "gh", "GET", "/user", ""); w.Code != 409 || errCode(w) != "connection_unavailable" {
		t.Fatalf("departed deployer: %d %s", w.Code, w.Body.String())
	}
	if code, _ := h.api("usr_a", "DELETE", "/connectors/connections/"+xConn, nil); code != 200 {
		t.Fatalf("admin deletes X's: %d", code)
	}
}

// GET /apps/{id}/connectors resolves the active deployment's bindings with
// the runtime's rules and shows connection ids only to those who may see them.
func TestAppConnectorsStatus(t *testing.T) {
	h := newHarness(t, db.DriverSQLite)
	up := newUpstream(t, nil)
	org := h.secretConn("usr_a", ScopeOrg, "linear", up.URL, "org-token", nil)
	xConn := h.secretConn("usr_x", ScopeOwner, "github", up.URL, "token-of-x", nil)
	app := h.newApp("bindings-view")
	if out := h.mustAPI("usr_y", "GET", "/apps/"+app+"/connectors", nil, 200); out["deploymentId"] != nil || len(out["bindings"].([]any)) != 0 {
		t.Fatalf("undeployed: %v", out)
	}
	h.mustDeploy("usr_x", app, `{"publicData":true,"connectors":{"gh":{"connection":"owner:github","readOnly":true},"lin":{"connection":"org:linear","allow":["POST /graphql"]}}}`)
	get := func(user string) []map[string]any {
		t.Helper()
		var out []map[string]any
		for _, b := range h.mustAPI(user, "GET", "/apps/"+app+"/connectors", nil, 200)["bindings"].([]any) {
			out = append(out, b.(map[string]any))
		}
		return out
	}
	bs := get("usr_y")
	if len(bs) != 2 || bs[0]["name"] != "gh" || bs[0]["ok"] != true || bs[0]["connectionId"] != nil ||
		bs[1]["name"] != "lin" || bs[1]["ok"] != true || bs[1]["connectionId"] != org {
		t.Fatalf("Y's view: %v", bs)
	}
	if bs := get("usr_x"); bs[0]["connectionId"] != xConn {
		t.Fatalf("X's view: %v", bs)
	}
	if bs := get("usr_a"); bs[0]["connectionId"] != xConn {
		t.Fatalf("admin's view: %v", bs)
	}
	// X leaves: their deployment's owner binding stops resolving.
	if _, err := h.st.Write(h.ctx, func(tx store.Tx) error { return store.RemoveMember(h.ctx, tx, orgID, "usr_x") }); err != nil {
		t.Fatal(err)
	}
	bs = get("usr_a")
	if bs[0]["ok"] != false || bs[0]["error"].(map[string]any)["code"] != "connection_unavailable" || bs[1]["ok"] != true {
		t.Fatalf("after X left: %v", bs)
	}
	if code, _ := h.api("usr_y", "GET", "/apps/app_nope/connectors", nil); code != 404 {
		t.Fatalf("unknown app: %d", code)
	}
}

// hoard no longer brokers OAuth: no oauth2 connections, no OAuth client or
// callback routes, no OAuth tables.
func TestNoOAuthBroker(t *testing.T) {
	h := newHarness(t, db.DriverSQLite)
	h.mustAPI("usr_a", "POST", "/connectors/connections", map[string]any{"name": "gh", "scope": "org", "kind": "oauth2"},
		http.StatusBadRequest)
	for _, p := range []string{"/connectors/presets", "/connectors/oauth-clients", "/connectors/oauth/callback"} {
		if code, _ := h.api("usr_a", "GET", p, nil); code != http.StatusNotFound {
			t.Errorf("GET %s: %d", p, code)
		}
	}
	for _, tbl := range []string{"connector_oauth_clients", "connector_oauth_states"} {
		var n int
		if err := h.st.DB().QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = ?`, tbl).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s still exists (%d, %v)", tbl, n, err)
		}
	}
}
