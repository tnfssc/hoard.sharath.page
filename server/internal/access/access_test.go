package access

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

func TestParsePolicy(t *testing.T) {
	good := map[string]string{
		`{"mode":"public"}`: `{"mode":"public"}`,
		`{"mode":"org"}`:    `{"mode":"org"}`,
		`{"mode":"allowlist","emails":[" Ana@Example.com ","@Example.org","ana@example.com"]}`: `{"mode":"allowlist","emails":["ana@example.com","@example.org"]}`,
		`{"mode":"allowlist","orgMembers":true}`:                                               `{"mode":"allowlist","orgMembers":true}`,
	}
	for in, want := range good {
		got, err := NormalizePolicy([]byte(in))
		if err != nil || string(got) != want {
			t.Errorf("%s → %s, %v; want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{
		`{}`, `{"mode":"private"}`, `{"mode":"public","emails":["a@b.co"]}`, `{"mode":"org","orgMembers":true}`,
		`{"mode":"allowlist"}`, `{"mode":"allowlist","emails":["nope"]}`, `{"mode":"allowlist","emails":["@nodot"]}`,
		`{"mode":"allowlist","emails":["@-bad.com"]}`, `{"mode":"org","extra":1}`, `[]`, `nope`,
	} {
		if _, err := NormalizePolicy([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if PolicyOf([]byte(`garbage`)).Mode != ModeOrg {
		t.Error("corrupt policy must fail closed to org")
	}
}

func TestPolicyAllows(t *testing.T) {
	member := Identity{UserID: "u1", Email: "ana@acme.com", OrgRole: "member"}
	outsider := Identity{UserID: "u2", Email: "bob@partner.io"}
	sub := Identity{UserID: "u3", Email: "eve@sub.partner.io"}
	cases := []struct {
		policy string
		id     Identity
		want   bool
	}{
		{`{"mode":"public"}`, outsider, true},
		{`{"mode":"org"}`, member, true},
		{`{"mode":"org"}`, outsider, false},
		{`{"mode":"allowlist","emails":["bob@partner.io"]}`, outsider, true},
		{`{"mode":"allowlist","emails":["bob@partner.io"]}`, member, false},
		{`{"mode":"allowlist","emails":["@partner.io"]}`, outsider, true},
		{`{"mode":"allowlist","emails":["@partner.io"]}`, sub, false},
		{`{"mode":"allowlist","emails":["@partner.io"],"orgMembers":true}`, member, true},
		{`{"mode":"allowlist","emails":["x@y.co"],"orgMembers":true}`, outsider, false},
	}
	for _, c := range cases {
		if got := PolicyOf([]byte(c.policy)).Allows(c.id); got != c.want {
			t.Errorf("%s allows %s = %v, want %v", c.policy, c.id.Email, got, c.want)
		}
	}
}

func TestCodes(t *testing.T) {
	cs := newCodeStore()
	now := time.Now()
	st := auth.NewToken()
	mk := func() string {
		return cs.issue(code{userID: "u", appID: "app_1", stateHash: auth.HashToken(st), exp: now.Add(CodeTTL)})
	}
	c := mk()
	if _, ok := cs.redeem(c, "app_1", st, now); !ok {
		t.Fatal("valid code refused")
	}
	if _, ok := cs.redeem(c, "app_1", st, now); ok {
		t.Fatal("code redeemed twice")
	}
	c = mk()
	if _, ok := cs.redeem(c, "app_2", st, now); ok {
		t.Fatal("code accepted on another app")
	}
	if _, ok := cs.redeem(c, "app_1", st, now); ok {
		t.Fatal("code survived a failed attempt")
	}
	c = mk()
	if _, ok := cs.redeem(c, "app_1", auth.NewToken(), now); ok {
		t.Fatal("code accepted with another state")
	}
	c = mk()
	if _, ok := cs.redeem(c, "app_1", st, now.Add(CodeTTL+time.Second)); ok {
		t.Fatal("expired code accepted")
	}
	mk()
	cs.sweep(now.Add(2 * CodeTTL))
	if len(cs.codes) != 0 {
		t.Fatal("sweep kept expired codes")
	}
}

func TestLoadSecret(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadSecret("", dir)
	if err != nil || len(a) < 32 {
		t.Fatal(a, err)
	}
	b, _ := LoadSecret("", dir)
	if string(a) != string(b) {
		t.Fatal("secret not persisted")
	}
	if fi, err := os.Stat(filepath.Join(dir, SecretFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("secret file: %v %v", fi, err)
	}
	if _, err := LoadSecret("short", dir); err == nil {
		t.Fatal("short HOARD_SECRET accepted")
	}
	env := strings.Repeat("k", 40)
	if c, _ := LoadSecret(env, dir); string(c) != env {
		t.Fatal("HOARD_SECRET ignored")
	}
}

// --- handshake ------------------------------------------------------------

type harness struct {
	t     *testing.T
	st    *store.Store
	svc   *Service
	h     http.Handler
	apps  map[string]*App
	cpTok map[string]string // user → control-plane session token
}

func newHarness(t *testing.T, env map[string]string) *harness {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(ctx, db.DriverSQLite, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	if env == nil {
		env = map[string]string{}
	}
	if env["BASE_URL"] == "" {
		env["BASE_URL"] = "http://hoard.localhost:3000"
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	core := api.New(cfg, st)
	hs := &harness{t: t, st: st, apps: map[string]*App{}, cpTok: map[string]string{}}
	hs.apps["todo"] = &App{ID: "app_todo", OrgID: "org_1", OrgSlug: "acme", Label: "todo", Policy: json.RawMessage(`{"mode":"org"}`)}
	hs.apps["other"] = &App{ID: "app_other", OrgID: "org_1", OrgSlug: "acme", Label: "other", Policy: json.RawMessage(`{"mode":"org"}`)}
	svc, err := New(Options{Cfg: cfg, Store: st, Core: core, Secret: []byte(strings.Repeat("s", 32)),
		LookupHost: func(_ context.Context, l, o string) (App, error) {
			if a, ok := hs.apps[l]; ok && o == a.OrgSlug {
				return *a, nil
			}
			return App{}, store.ErrNotFound
		}})
	if err != nil {
		t.Fatal(err)
	}
	hs.svc = svc
	apiH := core.Handler()
	ctl := svc.ControlHandler()
	hs.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.Split(r.Host, ":")[0]
		if host == "hoard.localhost" {
			if strings.HasPrefix(r.URL.Path, api.Prefix) {
				apiH.ServeHTTP(w, r)
			} else {
				ctl.ServeHTTP(w, r)
			}
			return
		}
		a := hs.apps[strings.TrimSuffix(host, ".acme.hoard.localhost")]
		if !svc.Check(w, r, *a) {
			return
		}
		io.WriteString(w, "app:"+r.Header.Get(HeaderEmail)+":"+r.Header.Get(HeaderAssertion))
	})
	now := time.Now().UnixMilli()
	st.Write(ctx, func(tx store.Tx) error {
		for _, u := range []struct{ id, email string }{{"usr_a", "ana@acme.com"}, {"usr_b", "bob@partner.io"}} {
			if err := store.CreateUser(ctx, tx, &store.User{ID: u.id, Email: u.email, Name: u.id, PasswordHash: "x"}, now); err != nil {
				return err
			}
			tok := auth.NewToken()
			hs.cpTok[u.id] = tok
			if err := store.CreateSession(ctx, tx, &store.Session{ID: auth.HashToken(tok), UserID: u.id,
				CreatedAt: now, LastSeenAt: now, ExpiresAt: now + 3600_000}, "", ""); err != nil {
				return err
			}
		}
		return store.CreateOrg(ctx, tx, &store.Org{ID: "org_1", Slug: "acme", Name: "Acme"}, "usr_a", "mem_a", now)
	})
	return hs
}

// browser keeps cookies per host (host-only, like a real browser).
type browser struct {
	hs   *harness
	jar  map[string]map[string]string
	hdr  map[string]string
	peer string
}

func (hs *harness) browser(user string) *browser {
	b := &browser{hs: hs, jar: map[string]map[string]string{}, hdr: map[string]string{}}
	if user != "" {
		b.set("hoard.localhost", "hoard_session", hs.cpTok[user])
	}
	return b
}

func (b *browser) set(host, name, val string) {
	if b.jar[host] == nil {
		b.jar[host] = map[string]string{}
	}
	b.jar[host][name] = val
}

func (b *browser) do(method, rawURL string) *httptest.ResponseRecorder {
	b.hs.t.Helper()
	u, _ := url.Parse(rawURL)
	r := httptest.NewRequest(method, u.RequestURI(), nil)
	r.Host = u.Host
	if b.peer != "" {
		r.RemoteAddr = b.peer
	}
	if method == http.MethodPost {
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	for k, v := range b.hdr {
		r.Header.Set(k, v)
	}
	host := u.Hostname()
	for n, v := range b.jar[host] {
		r.AddCookie(&http.Cookie{Name: n, Value: v})
	}
	w := httptest.NewRecorder()
	b.hs.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Domain != "" {
			b.hs.t.Fatalf("cookie %s set with Domain=%s", c.Name, c.Domain)
		}
		if c.MaxAge < 0 {
			delete(b.jar[host], c.Name)
		} else {
			b.set(host, c.Name, c.Value)
		}
	}
	return w
}

// follow runs GET redirects until a non-redirect, returning the last response
// and the URLs visited.
func (b *browser) follow(start string) (*httptest.ResponseRecorder, []string) {
	var seen []string
	cur := start
	for i := 0; i < 10; i++ {
		seen = append(seen, cur)
		w := b.do("GET", cur)
		if w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
			return w, seen
		}
		loc, _ := url.Parse(w.Header().Get("Location"))
		base, _ := url.Parse(cur)
		cur = base.ResolveReference(loc).String()
	}
	b.hs.t.Fatal("redirect loop")
	return nil, nil
}

const appURL = "http://todo.acme.hoard.localhost:3000/notes?x=1"

func TestHandshake(t *testing.T) {
	hs := newHarness(t, nil)

	// Anonymous: app → authorize → console sign-in with the authorize URL as return.
	anon := hs.browser("")
	w := anon.do("GET", appURL)
	if w.Code != 302 || !strings.HasPrefix(w.Header().Get("Location"), "http://hoard.localhost:3000"+AuthorizePath+"?") {
		t.Fatalf("anon: %d %s", w.Code, w.Header().Get("Location"))
	}
	w, _ = anon.follow(appURL)
	if w.Code != 200 && w.Code != 404 { // the harness has no console; we stop at /sign-in
		t.Fatalf("anon chain end: %d", w.Code)
	}
	w = anon.do("GET", "http://hoard.localhost:3000"+AuthorizePath+"?host=todo.acme.hoard.localhost&state="+auth.NewToken())
	loc := w.Header().Get("Location")
	if w.Code != 302 || !strings.HasPrefix(loc, "/sign-in?redirect=%2F_hoard%2Faccess%2Fauthorize%3F") {
		t.Fatalf("no session → sign-in: %d %s", w.Code, loc)
	}

	// A (org member) gets through, lands on the original path, sees identity.
	a := hs.browser("usr_a")
	w, seen := a.follow(appURL)
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "app:ana@acme.com:") || seen[len(seen)-1] != appURL {
		t.Fatalf("A: %d %q via %v", w.Code, w.Body.String(), seen)
	}
	if _, ok := a.jar["todo.acme.hoard.localhost"]["hoard_app"]; !ok {
		t.Fatalf("no app cookie: %v", a.jar)
	}
	if _, ok := a.jar["hoard.localhost"]["hoard_app"]; ok {
		t.Fatal("app cookie leaked to control host")
	}
	verifyAssertion(t, hs, strings.SplitN(w.Body.String(), ":", 3)[2], "usr_a", "app_todo")

	// The app session is per host: another app needs its own handshake.
	if w := a.do("GET", "http://other.acme.hoard.localhost:3000/"); w.Code != 302 {
		t.Fatalf("other app without session: %d", w.Code)
	}

	// B (not a member) gets the deny page.
	b := hs.browser("usr_b")
	w, _ = b.follow(appURL)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "bob@partner.io") || !strings.Contains(w.Body.String(), SignOutPath) {
		t.Fatalf("B: %d %s", w.Code, w.Body.String())
	}

	// Allowlisting B's domain lets B in on the next request.
	hs.apps["todo"].Policy = json.RawMessage(`{"mode":"allowlist","emails":["@partner.io"]}`)
	if w, _ := b.follow(appURL); w.Code != 200 || !strings.HasPrefix(w.Body.String(), "app:bob@partner.io:") {
		t.Fatalf("B allowlisted: %d %s", w.Code, w.Body.String())
	}
	// ...and A, not on the list, is bounced to the deny page.
	if w, _ := a.follow(appURL); w.Code != 403 {
		t.Fatalf("A after allowlist: %d", w.Code)
	}
	// Public: anyone, no identity.
	hs.apps["todo"].Policy = PublicPolicy
	if w := anon.do("GET", appURL); w.Code != 200 || w.Body.String() != "app::" {
		t.Fatalf("public: %d %q", w.Code, w.Body.String())
	}
}

func verifyAssertion(t *testing.T, hs *harness, jwt, sub, app string) {
	t.Helper()
	w := hs.browser("").do("GET", "http://hoard.localhost:3000"+CertsPath)
	var set struct{ Keys []struct{ Kid, X string } }
	json.Unmarshal(w.Body.Bytes(), &set)
	parts := strings.Split(jwt, ".")
	if len(set.Keys) != 1 || len(parts) != 3 {
		t.Fatalf("jwks %s / jwt %q", w.Body.String(), jwt)
	}
	pub, _ := base64.RawURLEncoding.DecodeString(set.Keys[0].X)
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		t.Fatal("assertion signature does not verify against JWKS")
	}
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c Claims
	json.Unmarshal(payload, &c)
	if c.Sub != sub || c.App != app || c.Aud != app || c.Org != "org_1" || c.Exp <= time.Now().Unix() || c.Iss != "http://hoard.localhost:3000" {
		t.Fatalf("claims %+v", c)
	}
}

// authorizeFor runs the app redirect and authorize step and returns the
// callback URL without following it.
func authorizeFor(t *testing.T, b *browser) string {
	t.Helper()
	w := b.do("GET", appURL)
	w = b.do("GET", w.Header().Get("Location"))
	if w.Code != 302 || !strings.Contains(w.Header().Get("Location"), "/.hoard/callback?") {
		t.Fatalf("authorize: %d %s", w.Code, w.Header().Get("Location"))
	}
	return w.Header().Get("Location")
}

func TestCallbackGuards(t *testing.T) {
	hs := newHarness(t, nil)

	// Callback opened in a browser that didn't start the flow (login CSRF).
	a := hs.browser("usr_a")
	cb := authorizeFor(t, a)
	victim := hs.browser("usr_b")
	if w := victim.do("GET", cb); w.Code != 400 || len(victim.jar["todo.acme.hoard.localhost"]) != 0 {
		t.Fatalf("callback without state cookie: %d %v", w.Code, victim.jar)
	}

	// State mismatch: a code from one flow with another flow's state cookie.
	a = hs.browser("usr_a")
	cb1 := authorizeFor(t, a)
	cb2 := authorizeFor(t, a)
	u1, _ := url.Parse(cb1)
	u2, _ := url.Parse(cb2)
	mixed := "http://todo.acme.hoard.localhost:3000/.hoard/callback?code=" + url.QueryEscape(u1.Query().Get("code")) +
		"&state=" + url.QueryEscape(u2.Query().Get("state"))
	if w := a.do("GET", mixed); w.Code != 400 {
		t.Fatalf("mixed state/code: %d", w.Code)
	}
	if _, ok := a.jar["todo.acme.hoard.localhost"]["hoard_app"]; ok {
		t.Fatal("session created from mismatched state")
	}

	// A code minted for one host is useless on another.
	a = hs.browser("usr_a")
	cb = authorizeFor(t, a)
	other := strings.Replace(cb, "todo.acme.hoard.localhost", "other.acme.hoard.localhost", 1)
	if w := a.do("GET", other); w.Code != 400 {
		t.Fatalf("code on other host: %d", w.Code)
	}

	// Single use: replaying a redeemed callback fails.
	a = hs.browser("usr_a")
	cb = authorizeFor(t, a)
	stateCookies := map[string]string{}
	for k, v := range a.jar["todo.acme.hoard.localhost"] {
		stateCookies[k] = v
	}
	if w := a.do("GET", cb); w.Code != 302 {
		t.Fatalf("first callback: %d", w.Code)
	}
	for k, v := range stateCookies {
		a.set("todo.acme.hoard.localhost", k, v)
	}
	if w := a.do("GET", cb); w.Code != 400 {
		t.Fatalf("replayed callback: %d", w.Code)
	}

	// Unknown hosts never get a code: foreign names, the flat <label>.<APPS_DOMAIN>
	// form, the right label under another org, the org's own name, deeper names.
	for _, host := range []string{"evil.example", "todo.hoard.localhost", "todo.beta.hoard.localhost",
		"acme.hoard.localhost", "x.todo.acme.hoard.localhost"} {
		w := a.do("GET", "http://hoard.localhost:3000"+AuthorizePath+"?host="+host+"&state="+auth.NewToken())
		if w.Code != 400 {
			t.Fatalf("unknown host %s: %d", host, w.Code)
		}
	}
}

func TestNonNavigation(t *testing.T) {
	hs := newHarness(t, nil)
	b := hs.browser("")
	b.hdr["Sec-Fetch-Mode"] = "cors"
	w := b.do("GET", appURL)
	if w.Code != 401 || !strings.Contains(w.Body.String(), "access_required") || len(b.jar["todo.acme.hoard.localhost"]) != 0 {
		t.Fatalf("fetch: %d %s", w.Code, w.Body.String())
	}
	if w := hs.browser("").do("POST", appURL); w.Code != 401 {
		t.Fatalf("POST: %d", w.Code)
	}
}

func TestReservedPaths(t *testing.T) {
	hs := newHarness(t, nil)
	hs.apps["todo"].Policy = PublicPolicy
	b := hs.browser("")
	if w := b.do("GET", "http://todo.acme.hoard.localhost:3000/.hoard/whatever"); w.Code != 404 || strings.HasPrefix(w.Body.String(), "app:") {
		t.Fatalf("reserved path reached app: %d", w.Code)
	}
	if w := b.do("GET", "http://todo.acme.hoard.localhost:3000/.hoard/certs"); w.Code != 200 || !strings.Contains(w.Body.String(), "Ed25519") {
		t.Fatalf("certs: %d", w.Code)
	}
}

func TestRevocation(t *testing.T) {
	hs := newHarness(t, nil)
	ctx := context.Background()
	signedIn := func(b *browser) {
		t.Helper()
		if w, _ := b.follow(appURL); w.Code != 200 {
			t.Fatalf("sign-in flow: %d", w.Code)
		}
		if w := b.do("GET", appURL); w.Code != 200 {
			t.Fatalf("cached request: %d", w.Code)
		}
	}
	revoked := func(b *browser, what string) {
		t.Helper()
		if w := b.do("GET", appURL); w.Code != 302 {
			t.Fatalf("%s: app session still works (%d)", what, w.Code)
		}
	}

	// Control-plane sign-out (API) kills app sessions immediately.
	a := hs.browser("usr_a")
	signedIn(a)
	r := httptest.NewRequest("POST", api.Prefix+"/auth/sign-out", nil)
	r.Host = "hoard.localhost:3000"
	r.Header.Set(api.CSRFHeader, "1")
	r.AddCookie(&http.Cookie{Name: "hoard_session", Value: hs.cpTok["usr_a"]})
	w := httptest.NewRecorder()
	hs.h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("sign-out: %d %s", w.Code, w.Body.String())
	}
	revoked(a, "after control-plane sign-out")
	if w, _ := a.follow(appURL); w.Code == 200 {
		t.Fatal("signed-out browser got back in")
	}

	// App logout ends only that app session.
	hs.apps["todo"].Policy = json.RawMessage(`{"mode":"allowlist","emails":["bob@partner.io"],"orgMembers":true}`)
	b := hs.browser("usr_b")
	signedIn(b)
	w = b.do("GET", "http://todo.acme.hoard.localhost:3000/.hoard/logout")
	if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "http://hoard.localhost:3000"+SignedOutPath) {
		t.Fatalf("logout: %d %s", w.Code, w.Header().Get("Location"))
	}
	revoked(b, "after app logout")

	// Sign-out form on the control host (deny page / signed-out page).
	signedIn(b)
	w = b.do("POST", "http://hoard.localhost:3000"+SignOutPath)
	if w.Code != 303 || w.Header().Get("Location") != "/sign-in" {
		t.Fatalf("sign-out form: %d %s", w.Code, w.Header().Get("Location"))
	}
	revoked(b, "after sign-out form")

	// Ban: immediate.
	hs.cpTok["usr_b"] = newCPSession(t, hs, "usr_b")
	b = hs.browser("usr_b")
	signedIn(b)
	hs.st.Write(ctx, func(tx store.Tx) error { return store.SetBanned(ctx, tx, "usr_b", true, "", 1) })
	revoked(b, "after ban")

	// Removing a member: org-based access ends on the next request.
	hs.apps["todo"].Policy = json.RawMessage(`{"mode":"org"}`)
	hs.cpTok["usr_a"] = newCPSession(t, hs, "usr_a")
	a = hs.browser("usr_a")
	signedIn(a)
	hs.st.Write(ctx, func(tx store.Tx) error {
		if err := store.AddMember(ctx, tx, "mem_x", "org_1", "usr_b", "admin", 1); err != nil {
			return err
		}
		return store.RemoveMember(ctx, tx, "org_1", "usr_a")
	})
	revoked(a, "after member removal")

	// Revoking one session through the API.
	hs.apps["todo"].Policy = json.RawMessage(`{"mode":"allowlist","emails":["ana@acme.com"]}`)
	signedIn(a)
	hs.st.Write(ctx, func(tx store.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO apps (id, org_id, label, name, created_by, created_at, updated_at)
			VALUES ('app_todo', 'org_1', 'todo', 'Todo', 'usr_a', 1, 1)`)
		return err
	})
	list, _ := hs.svc.userSessions(ctx, "usr_a")
	if len(list) != 1 || list[0].AppID != "app_todo" || list[0].AppHost != "todo.acme.hoard.localhost" || list[0].AppName != "Todo" {
		t.Fatalf("sessions: %+v", list)
	}
	hs.st.Write(ctx, func(tx store.Tx) error { return deleteUserAppSession(ctx, tx, "usr_a", list[0].ID) })
	revoked(a, "after revoking the session")
}

func newCPSession(t *testing.T, hs *harness, user string) string {
	ctx := context.Background()
	tok := auth.NewToken()
	now := time.Now().UnixMilli()
	if _, err := hs.st.Write(ctx, func(tx store.Tx) error {
		return store.CreateSession(ctx, tx, &store.Session{ID: auth.HashToken(tok), UserID: user,
			CreatedAt: now, LastSeenAt: now, ExpiresAt: now + 3600_000}, "", "")
	}); err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestSecureCookiesBehindTrustedProxy(t *testing.T) {
	hs := newHarness(t, map[string]string{"TRUSTED_PROXIES": "10.0.0.1"})
	b := hs.browser("")
	b.hdr["X-Forwarded-Proto"] = "https"
	b.peer = "10.0.0.1:5555"
	b.do("GET", appURL)
	var names []string
	for n := range b.jar["todo.acme.hoard.localhost"] {
		names = append(names, n)
	}
	if len(names) != 1 || !strings.HasPrefix(names[0], "__Host-hoard_state_") {
		t.Fatalf("trusted https proxy: cookies %v", names)
	}
	// Same header from an untrusted peer is ignored.
	u := hs.browser("")
	u.hdr["X-Forwarded-Proto"] = "https"
	u.peer = "10.0.0.2:5555"
	u.do("GET", appURL)
	for n := range u.jar["todo.acme.hoard.localhost"] {
		if strings.HasPrefix(n, "__Host-") {
			t.Fatalf("untrusted X-Forwarded-Proto honoured: %s", n)
		}
	}
}

func TestIsHoardCookie(t *testing.T) {
	for n, want := range map[string]bool{
		"hoard_session": true, "__Host-hoard_session": true, "hoard_app": true, "__Host-hoard_app": true,
		"hoard_state_abc": true, "__Host-hoard_state_x": true, "__Secure-hoard_app": true,
		"theme": false, "hoard_cart": false, "hoardish": false,
	} {
		if IsHoardCookie(n) != want {
			t.Errorf("IsHoardCookie(%q) != %v", n, want)
		}
	}
}
