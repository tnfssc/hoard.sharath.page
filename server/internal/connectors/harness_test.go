package connectors

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/egress"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

const orgID = "org_1"

// harness is a store with one org (admin A, members X and Y), the apps
// service with the connectors deploy hook, the core API with connector
// routes, and the internal runtime endpoint.
type harness struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	apps   *apps.Service
	svc    *Service
	signer *egress.Signer
	core   *httptest.Server
	usage  []int64
	tokens map[string]string // user id -> session token
}

func bundle(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func newHarness(t *testing.T, driver string) *harness {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(ctx, driver, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	now := time.Now().UnixMilli()
	if _, err := st.Write(ctx, func(tx store.Tx) error {
		for _, u := range []string{"usr_a", "usr_x", "usr_y"} {
			if err := store.CreateUser(ctx, tx, &store.User{ID: u, Email: u + "@example.com", Name: u, PasswordHash: "x"}, now); err != nil {
				return err
			}
		}
		if err := store.CreateOrg(ctx, tx, &store.Org{ID: orgID, Slug: "acme", Name: "Acme"}, "usr_a", "mem_a", now); err != nil {
			return err
		}
		if err := store.AddMember(ctx, tx, "mem_x", orgID, "usr_x", "member", now); err != nil {
			return err
		}
		return store.AddMember(ctx, tx, "mem_y", orgID, "usr_y", "member", now)
	}); err != nil {
		t.Fatal(err)
	}
	appsSvc, err := apps.NewService(st, filepath.Join(dir, "apps"), quota.BuiltinDefaults, nil)
	if err != nil {
		t.Fatal(err)
	}
	box, err := NewBox([]byte("test-secret-0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, ctx: ctx, st: st, apps: appsSvc, signer: egress.NewSigner([]byte("k")), tokens: map[string]string{}}
	h.svc = New(Options{
		Store: st, Box: box, CallbackURL: "http://hoard.test/_hoard/api/v1/connectors/oauth/callback", Tokens: h.signer,
		AppPolicy: func(ctx context.Context, appID string) (string, json.RawMessage, error) {
			site, err := appsSvc.SiteByID(ctx, appID)
			if err != nil {
				return "", nil, err
			}
			return site.App.OrgID, site.App.AccessPolicy, nil
		},
		App:          appsSvc.Get,
		OnUsage:      func(_, _ string, n int64) { h.usage = append(h.usage, n) },
		AllowPrivate: true,
	})
	appsSvc.OnDeploy(h.svc.CheckDeploy)
	cfg, err := config.Load(func(k string) string { return map[string]string{"DATA_DIR": dir}[k] })
	if err != nil {
		t.Fatal(err)
	}
	core := api.New(cfg, st)
	core.Mount(h.svc.Routes()...)
	h.core = httptest.NewServer(core.Handler())
	t.Cleanup(h.core.Close)
	for _, u := range []string{"usr_a", "usr_x", "usr_y"} {
		tok := auth.NewToken()
		if _, err := st.Write(ctx, func(tx store.Tx) error {
			return store.CreateSession(ctx, tx, &store.Session{ID: auth.HashToken(tok), UserID: u, ActiveOrgID: orgID,
				CreatedAt: now, ExpiresAt: now + time.Hour.Milliseconds(), LastSeenAt: now}, "", "")
		}); err != nil {
			t.Fatal(err)
		}
		h.tokens[u] = tok
	}
	return h
}

// api calls the core API as user.
func (h *harness) api(user, method, path string, body any) (int, map[string]any) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.core.URL+api.Prefix+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(api.CSRFHeader, "1")
	req.AddCookie(&http.Cookie{Name: "hoard_session", Value: h.tokens[user]})
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	if json.Unmarshal(raw, &out) != nil {
		out["text"] = string(raw)
	}
	if loc := res.Header.Get("Location"); loc != "" {
		out["location"] = loc
	}
	return res.StatusCode, out
}

func (h *harness) mustAPI(user, method, path string, body any, want int) map[string]any {
	h.t.Helper()
	code, out := h.api(user, method, path, body)
	if code != want {
		h.t.Fatalf("%s %s as %s: %d (want %d) %v", method, path, user, code, want, out)
	}
	return out
}

// secretConn creates a secret connection via the API.
func (h *harness) secretConn(user string, scope Scope, name, baseURL, secret string, auth *AuthConfig) string {
	h.t.Helper()
	body := map[string]any{"name": name, "scope": scope, "kind": "secret", "baseUrl": baseURL, "secret": secret}
	if auth != nil {
		body["auth"] = auth
	}
	out := h.mustAPI(user, "POST", "/connectors/connections", body, http.StatusCreated)
	return out["connection"].(map[string]any)["id"].(string)
}

func (h *harness) newApp(label string) string {
	h.t.Helper()
	a, _, err := h.apps.Create(h.ctx, orgID, "usr_a", label, "")
	if err != nil {
		h.t.Fatal(err)
	}
	return a.ID
}

func (h *harness) deploy(user, appID string, manifest string) (string, error) {
	h.t.Helper()
	files := map[string]string{"index.html": "hi", "api/x.js": "export default () => new Response('x')"}
	if manifest != "" {
		files["hoard.json"] = manifest
	}
	res, err := h.apps.DeployBundle(h.ctx, orgID, user, appID, bytes.NewReader(bundle(h.t, files)))
	if err != nil {
		return "", err
	}
	return res.Deployment.ID, nil
}

func (h *harness) mustDeploy(user, appID, manifest string) string {
	h.t.Helper()
	dep, err := h.deploy(user, appID, manifest)
	if err != nil {
		h.t.Fatalf("deploy as %s: %v", user, err)
	}
	return dep
}

func userCode(err error) string {
	var ue *apps.UserError
	if errors.As(err, &ue) {
		return ue.Code
	}
	return ""
}

// call invokes the runtime endpoint the way the JS shim does.
func (h *harness) call(appID, depID, binding, method, path string, body string, hdr ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, "http://hoard.internal/connectors/"+binding, rd)
	r.Header.Set(TokenHeader, h.signer.ConnectorsToken(appID, depID))
	r.Header.Set(PathHeader, path)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.svc.Internal().ServeHTTP(w, r)
	return w
}

func errCode(w *httptest.ResponseRecorder) string { return w.Header().Get(ErrorHeader) }

// upstream is a fake API that records what it received and echoes only
// whether credentials were present, never their value.
type upstream struct {
	*httptest.Server
	auth    []string // Authorization (or X-Api-Key) values seen
	paths   []string
	cookies []string
}

func newUpstream(t *testing.T, extra func(mux *http.ServeMux, u *upstream)) *upstream {
	u := &upstream{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		a := r.Header.Get("Authorization")
		if a == "" {
			a = r.Header.Get("X-Api-Key")
		}
		u.auth = append(u.auth, a)
		u.paths = append(u.paths, r.Method+" "+r.URL.RequestURI())
		u.cookies = append(u.cookies, r.Header.Get("Cookie"))
		http.SetCookie(w, &http.Cookie{Name: "upstream", Value: "1"})
		w.Header().Set("X-Hoard-Connector-Error", "spoofed")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"authPresent": a != "", "path": r.URL.Path})
	})
	if extra != nil {
		extra(mux, u)
	}
	u.Server = httptest.NewServer(mux)
	t.Cleanup(u.Close)
	return u
}
