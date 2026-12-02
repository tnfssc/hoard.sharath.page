package connectors

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"hoard.sharath.page/server/internal/db"
)

func TestVetComposio(t *testing.T) {
	const uid = "hoard:app:app_1"
	ok := []struct{ method, path, query, body, wantQuery, wantUser, account string }{
		{"GET", "/tools", "toolkit_slug=github", "", "toolkit_slug=github", "", ""},
		{"GET", "/tools/GITHUB_GET_THE_AUTHENTICATED_USER", "", "", "", "", ""},
		{"GET", "/toolkits", "", "", "", "", ""},
		{"GET", "/toolkits/github", "user_id=x", "", "", "", ""},
		{"POST", "/tools/execute/GITHUB_STAR", "", `{"arguments":{"repo":"a"},"user_id":"evil","entity_id":"e"}`, "", uid, ""},
		{"POST", "/tools/execute/GITHUB_STAR", "", ``, "", uid, ""},
		{"POST", "/connected_accounts/link", "", `{"auth_config_id":"ac_1","user_id":"evil"}`, "", uid, ""},
		{"GET", "/connected_accounts", "user_ids=evil&user_ids[]=evil2&USER_IDS=x&entity_ids=y&toolkit_slugs=github", "", "toolkit_slugs=github&user_ids=" + url.QueryEscape(uid), "", ""},
		{"GET", "/connected_accounts/ca_1", "", "", "", "", "ca_1"},
		{"DELETE", "/connected_accounts/ca_1", "", "", "", "", "ca_1"},
	}
	for _, c := range ok {
		cc, err := vetComposio(c.method, c.path, c.query, []byte(c.body), uid)
		if err != nil {
			t.Errorf("%s %s: %v", c.method, c.path, err)
			continue
		}
		if cc.query != c.wantQuery || cc.account != c.account {
			t.Errorf("%s %s: query %q account %q", c.method, c.path, cc.query, cc.account)
		}
		if c.wantUser != "" {
			var m map[string]any
			if err := json.Unmarshal(cc.body, &m); err != nil || m["user_id"] != c.wantUser || m["entity_id"] != nil {
				t.Errorf("%s %s: body %s", c.method, c.path, cc.body)
			}
		}
	}
	bad := []struct{ method, path, body, code string }{
		{"POST", "/tools/execute/proxy", `{}`, "not_allowed"},
		{"POST", "/tools/execute/X", `{"connected_account_id":"ca_other"}`, "not_allowed"},
		{"POST", "/tools/execute/X", `{"custom_auth_params":{"base_url":"https://evil"}}`, "not_allowed"},
		{"POST", "/tools/execute/X", `{"custom_connection_data":{}}`, "not_allowed"},
		{"POST", "/tools/execute/X", `[1]`, "bad_request"},
		{"POST", "/tools/execute/X", `null`, "bad_request"},
		{"GET", "/auth_configs", "", "not_allowed"},
		{"POST", "/connected_accounts", `{}`, "not_allowed"},
		{"PATCH", "/connected_accounts/ca_1", `{}`, "not_allowed"},
		{"GET", "/connected_accounts/link", "", "not_allowed"},
		{"POST", "/webhook_subscriptions", `{}`, "not_allowed"},
		{"GET", "/tools/a/b", "", "not_allowed"},
		{"GET", "/", "", "not_allowed"},
	}
	for _, c := range bad {
		_, err := vetComposio(c.method, c.path, "", []byte(c.body), uid)
		var ce *callError
		if !errors.As(err, &ce) || ce.code != c.code {
			t.Errorf("%s %s %s: %v (want %s)", c.method, c.path, c.body, err, c.code)
		}
	}
}

// fakeComposio records what reached it. Connected accounts ca_x and ca_y
// belong to app viewers usr_x and usr_y.
type fakeComposio struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []composioSeen
}

type composioSeen struct {
	method, path, query, key, userKey string
	body                              map[string]any
}

func (f *fakeComposio) last() composioSeen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

func newFakeComposio(t *testing.T, appID string) *fakeComposio {
	f := &fakeComposio{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seen := composioSeen{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery,
			key: r.Header.Get("X-Api-Key"), userKey: r.Header.Get("X-User-Api-Key")}
		_ = json.Unmarshal(raw, &seen.body)
		f.mu.Lock()
		f.reqs = append(f.reqs, seen)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("X-Api-Key") != "ck_test" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"message":"bad key","status":401}}`)
			return
		}
		if id, ok := strings.CutPrefix(r.URL.Path, "/api/v3.1/connected_accounts/"); ok && id != "link" {
			owner := map[string]string{"ca_x": ComposioUserID(appID, "usr_x"), "ca_y": ComposioUserID(appID, "usr_y")}[id]
			if owner == "" {
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"error":{"message":"not found","status":404}}`)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"id": id, "user_id": owner, "status": "ACTIVE"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"successful": true, "data": map[string]any{"user_id": seen.body["user_id"]}})
	}))
	t.Cleanup(f.Close)
	return f
}

func TestComposioConnection(t *testing.T) {
	for _, driver := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(driver, func(t *testing.T) { testComposioConnection(t, driver) })
	}
}

func testComposioConnection(t *testing.T, driver string) {
	h := newHarness(t, driver)
	app := h.newApp("dash")
	fake := newFakeComposio(t, app)
	h.svc.opts.ComposioBaseURL = fake.URL

	// Only the key goes in; the URL is pinned.
	h.mustAPI("usr_a", "POST", "/connectors/connections", map[string]any{"name": "composio", "scope": "org",
		"kind": "composio", "secret": "ck_test", "baseUrl": "https://evil.example"}, http.StatusBadRequest)
	out := h.mustAPI("usr_a", "POST", "/connectors/connections", map[string]any{"name": "composio", "scope": "org",
		"kind": "composio", "secret": "ck_test"}, http.StatusCreated)
	conn := out["connection"].(map[string]any)
	if conn["kind"] != "composio" || conn["baseUrl"] != fake.URL+"/api/v3.1" || strings.Contains(toJSON(out), "ck_test") {
		t.Fatalf("created %v", out)
	}
	id := conn["id"].(string)
	h.mustAPI("usr_a", "PATCH", "/connectors/connections/"+id, map[string]any{"baseUrl": "https://evil.example"}, http.StatusBadRequest)
	res := h.mustAPI("usr_a", "POST", "/connectors/connections/"+id+"/test", nil, http.StatusOK)
	if res["ok"] != true || fake.last().path != "/api/v3.1/auth_configs" || fake.last().query != "limit=1" {
		t.Fatalf("test: %v %+v", res, fake.last())
	}

	// "as" belongs to composio connections only.
	h.secretConn("usr_a", ScopeOrg, "plain", fake.URL, "k", nil)
	if _, err := h.apps.SetAccessPolicy(h.ctx, orgID, app, []byte(`{"mode":"members"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.deploy("usr_x", app, `{"connectors":{"p":{"connection":"org:plain","as":"viewer"}}}`); userCode(err) != "invalid_manifest" {
		t.Fatalf("as on secret connection: %v", err)
	}
	dep := h.mustDeploy("usr_x", app, `{"connectors":{
		"shared":{"connection":"org:composio"},
		"me":{"connection":"org:composio","as":"viewer"},
		"ro":{"connection":"org:composio","readOnly":true}}}`)

	appUser, xUser := ComposioUserID(app, ""), ComposioUserID(app, "usr_x")

	// App identity; the function's user_id, entity_id and keys are replaced.
	w := h.call(app, dep, "shared", "POST", "/tools/execute/GITHUB_STAR", `{"arguments":{"repo":"a/b"},"user_id":"evil","entity_id":"e"}`,
		"X-Api-Key", "attacker", "X-User-Api-Key", "uak_attacker")
	got := fake.last()
	if w.Code != 200 || got.path != "/api/v3.1/tools/execute/GITHUB_STAR" || got.key != "ck_test" || got.userKey != "" ||
		got.body["user_id"] != appUser || got.body["entity_id"] != nil || got.body["arguments"] == nil {
		t.Fatalf("execute: %d %s %+v", w.Code, w.Body.String(), got)
	}
	if strings.Contains(w.Body.String(), "ck_test") {
		t.Fatal("key leaked")
	}
	if w := h.call(app, dep, "shared", "POST", "/tools/execute/X", `{"connected_account_id":"ca_y"}`); errCode(w) != "not_allowed" {
		t.Fatalf("connected_account_id: %d %s", w.Code, w.Body.String())
	}
	if w := h.call(app, dep, "shared", "POST", "/api/v3.1/tools/execute/X", `{}`); errCode(w) != "not_allowed" {
		t.Fatalf("version prefix: %d", w.Code)
	}
	if w := h.call(app, dep, "ro", "POST", "/tools/execute/X", `{}`); errCode(w) != "not_allowed" {
		t.Fatalf("readOnly: %d", w.Code)
	}
	if w := h.call(app, dep, "ro", "GET", "/connected_accounts?user_ids=evil&toolkit_slugs=github", ""); w.Code != 200 ||
		fake.last().query != "toolkit_slugs=github&user_ids="+url.QueryEscape(appUser) {
		t.Fatalf("list: %d %+v", w.Code, fake.last())
	}

	// Viewer identity: only with a live token for this app and deployment.
	if w := h.call(app, dep, "me", "POST", "/tools/execute/X", `{}`); errCode(w) != "viewer_required" || w.Code != 401 {
		t.Fatalf("no viewer: %d %s", w.Code, w.Body.String())
	}
	tok, end := h.svc.BeginViewer(app, dep, "usr_x")
	otherTok, endOther := h.svc.BeginViewer("app_other", dep, "usr_y")
	defer endOther()
	if w := h.call(app, dep, "me", "POST", "/tools/execute/X", `{}`, ViewerHeader, otherTok); errCode(w) != "viewer_required" {
		t.Fatalf("other app's token: %d", w.Code)
	}
	if w := h.call(app, dep, "me", "POST", "/tools/execute/X", `{"user_id":"`+ComposioUserID(app, "usr_y")+`"}`, ViewerHeader, tok); w.Code != 200 ||
		fake.last().body["user_id"] != xUser {
		t.Fatalf("viewer: %d %+v", w.Code, fake.last())
	}
	if w := h.call(app, dep, "me", "POST", "/connected_accounts/link", `{"auth_config_id":"ac_1"}`, ViewerHeader, tok); w.Code != 200 ||
		fake.last().body["user_id"] != xUser || fake.last().body["auth_config_id"] != "ac_1" {
		t.Fatalf("link: %d %+v", w.Code, fake.last())
	}
	// Someone else's account is invisible and can't be deleted.
	n := len(fake.reqs)
	if w := h.call(app, dep, "me", "DELETE", "/connected_accounts/ca_y", "", ViewerHeader, tok); errCode(w) != "not_found" {
		t.Fatalf("delete other's: %d %s", w.Code, w.Body.String())
	}
	if len(fake.reqs) != n+1 || fake.last().method != "GET" {
		t.Fatalf("delete reached composio: %+v", fake.reqs[n:])
	}
	if w := h.call(app, dep, "me", "DELETE", "/connected_accounts/ca_x", "", ViewerHeader, tok); w.Code != 200 ||
		fake.last().method != "DELETE" || fake.last().path != "/api/v3.1/connected_accounts/ca_x" {
		t.Fatalf("delete own: %d %+v", w.Code, fake.last())
	}
	if w := h.call(app, dep, "shared", "GET", "/connected_accounts/ca_x", ""); errCode(w) != "not_found" {
		t.Fatalf("app identity reads viewer account: %d", w.Code)
	}
	end()
	if w := h.call(app, dep, "me", "POST", "/tools/execute/X", `{}`, ViewerHeader, tok); errCode(w) != "viewer_required" {
		t.Fatalf("ended token: %d", w.Code)
	}

	// The status endpoint reports the identity.
	st := h.mustAPI("usr_x", "GET", "/apps/"+app+"/connectors", nil, http.StatusOK)
	if !strings.Contains(toJSON(st), `"as":"viewer"`) {
		t.Fatalf("status: %v", st)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
