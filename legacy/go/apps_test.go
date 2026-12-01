package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeRunner records every function call instead of executing code.
type fakeRunner struct {
	calls   []FunctionCall
	headers []http.Header
}

func (f *fakeRunner) ServeFunction(w http.ResponseWriter, r *http.Request, fn FunctionCall) {
	f.calls = append(f.calls, fn)
	f.headers = append(f.headers, r.Header.Clone())
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "ran "+fn.Script)
}

type appEnv struct {
	srv    *Server
	tok    string
	runner *fakeRunner
}

func newAppEnv(t *testing.T) appEnv {
	t.Helper()
	srv := newTestServer(t)
	tenant := createTenant(t, srv, "acme")
	apps, err := NewAppStore(filepath.Join(srv.store.dir, "apps"))
	if err != nil {
		t.Fatal(err)
	}
	srv.apps = apps
	runner := &fakeRunner{}
	srv.functions = runner
	tok, _, err := mintJWT([]byte(tenant.JWTSecret), "ci", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return appEnv{srv: srv, tok: tok, runner: runner}
}

func (e appEnv) do(t *testing.T, method, path, token string, body []byte, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.srv.routes().ServeHTTP(rec, req)
	return rec
}

// create uploads a bundle and returns the app id.
func (e appEnv) create(t *testing.T, bundle []byte, query string) appResponse {
	t.Helper()
	rec := e.do(t, http.MethodPut, "/t/acme/apps"+query, e.tok, bundle, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, body %s", rec.Code, rec.Body)
	}
	var resp appResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func (e appEnv) dir(id string) string { return e.srv.apps.appDir("acme", id) }

func (e appEnv) expire(t *testing.T, id string) {
	t.Helper()
	m, err := loadAppMeta(e.dir(id))
	if err != nil {
		t.Fatal(err)
	}
	m.ExpiresAt = time.Now().Add(-time.Minute)
	if err := saveAppMeta(e.dir(id), m); err != nil {
		t.Fatal(err)
	}
}

type zipEntry struct {
	name string
	body string
	mode fs.FileMode // zero means regular file
}

func buildZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, en := range entries {
		hdr := &zip.FileHeader{Name: en.name, Method: zip.Deflate}
		if en.mode != 0 {
			hdr.SetMode(en.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, en.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type tarEntry struct {
	name     string
	typ      byte
	body     string
	linkname string
}

func buildTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, en := range entries {
		typ := en.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		hdr := &tar.Header{Name: en.name, Typeflag: typ, Mode: 0o644, Linkname: en.linkname}
		if typ == tar.TypeReg {
			hdr.Size = int64(len(en.body))
		} else if typ == tar.TypeDir {
			hdr.Mode = 0o755
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := io.WriteString(tw, en.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// siteBundle is a zip whose entries all sit under one top-level "site/" dir,
// with entries that must be skipped (dotfile, __MACOSX).
func siteBundle(t *testing.T) []byte {
	return buildZip(t, []zipEntry{
		{name: "site/", body: ""},
		{name: "site/index.html", body: "<h1>home</h1>"},
		{name: "site/style.css", body: "body{}"},
		{name: "site/docs/index.html", body: "<h1>docs</h1>"},
		{name: "site/api/hello.js", body: "export default () => 'hi'"},
		{name: "site/api/users/index.js", body: "export default () => 'users'"},
		{name: "site/.env", body: "SECRET=1"},
		{name: "__MACOSX/site/._index.html", body: "junk"},
	})
}

func TestAppCreateZipStripsTopDir(t *testing.T) {
	e := newAppEnv(t)
	resp := e.create(t, siteBundle(t), "")
	if resp.FileCount != 5 {
		t.Errorf("file_count = %d, want 5 (dotfiles and __MACOSX skipped)", resp.FileCount)
	}
	wantURL := "http://example.com/t/acme/a/" + resp.ID + "/"
	if resp.URL != wantURL {
		t.Errorf("url = %q, want %q", resp.URL, wantURL)
	}
	if _, err := os.Stat(filepath.Join(e.dir(resp.ID), "files", "index.html")); err != nil {
		t.Errorf("top dir not stripped: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.dir(resp.ID), "files", ".env")); !os.IsNotExist(err) {
		t.Error("dotfile was extracted")
	}
}

func TestAppCreateTarGz(t *testing.T) {
	e := newAppEnv(t)
	bundle := buildTarGz(t, []tarEntry{
		{name: "./index.html", body: "<p>tar</p>"},
		{name: "./js/app.js", body: "console.log(1)"},
	})
	resp := e.create(t, bundle, "")
	if resp.FileCount != 2 {
		t.Fatalf("file_count = %d, want 2", resp.FileCount)
	}
	rec := e.do(t, http.MethodGet, "/t/acme/a/"+resp.ID+"/js/app.js", "", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "console.log(1)" {
		t.Errorf("serve tar file: status=%d body=%q", rec.Code, rec.Body)
	}
}

func TestAppCreateRejectsUnsafeBundles(t *testing.T) {
	e := newAppEnv(t)
	many := make([]zipEntry, 0, maxBundleFiles+1)
	for i := range maxBundleFiles + 1 {
		many = append(many, zipEntry{name: fmt.Sprintf("f%d.txt", i)})
	}
	cases := map[string][]byte{
		"traversal": buildZip(t, []zipEntry{{name: "../evil.txt", body: "x"}}),
		"absolute":  buildZip(t, []zipEntry{{name: "/etc/passwd", body: "x"}}),
		"zip symlink": buildZip(t, []zipEntry{
			{name: "index.html", body: "x"},
			{name: "link", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777},
		}),
		"tar symlink":  buildTarGz(t, []tarEntry{{name: "a.txt", body: "x"}, {name: "l", typ: tar.TypeSymlink, linkname: "/etc"}}),
		"tar hardlink": buildTarGz(t, []tarEntry{{name: "a.txt", body: "x"}, {name: "h", typ: tar.TypeLink, linkname: "a.txt"}}),
		"file and dir clash": buildZip(t, []zipEntry{
			{name: "a", body: "file"},
			{name: "a/b.txt", body: "x"},
		}),
		"too many files": buildZip(t, many),
		"not an archive": []byte("hello, this is not a bundle at all"),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := e.do(t, http.MethodPut, "/t/acme/apps", e.tok, body, nil)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400; body %s", rec.Code, rec.Body)
			}
		})
	}
	// Nothing should have been installed.
	list, _ := e.srv.apps.List("acme", time.Now())
	if len(list) != 0 {
		t.Errorf("rejected bundles left %d apps behind", len(list))
	}
}

func TestAppCreateSizeLimits(t *testing.T) {
	srv := newTestServer(t)
	if _, err := srv.tenants.Create("tiny", 0, 0, 1024); err != nil {
		t.Fatal(err)
	}
	apps, _ := NewAppStore(filepath.Join(srv.store.dir, "apps"))
	srv.apps = apps
	tenant, _ := srv.tenants.Get("tiny")
	tok, _, _ := mintJWT([]byte(tenant.JWTSecret), "ci", time.Hour)
	e := appEnv{srv: srv, tok: tok}

	// Raw body over the limit.
	if rec := e.do(t, http.MethodPut, "/t/tiny/apps", tok, bytes.Repeat([]byte("x"), 4096), nil); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize body: status = %d, want 413", rec.Code)
	}
	// Small compressed body that expands past the limit (zip bomb shape).
	bomb := buildZip(t, []zipEntry{{name: "big.bin", body: strings.Repeat("\x00", 100_000)}})
	if rec := e.do(t, http.MethodPut, "/t/tiny/apps", tok, bomb, nil); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("zip bomb: status = %d, want 413", rec.Code)
	}
}

func TestAppStaticServing(t *testing.T) {
	e := newAppEnv(t)
	resp := e.create(t, siteBundle(t), "")
	base := "/t/acme/a/" + resp.ID

	rec := e.do(t, http.MethodGet, base+"/", "", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "<h1>home</h1>" {
		t.Fatalf("index: status=%d body=%q", rec.Code, rec.Body)
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Errorf("index content type = %q", rec.Header().Get("Content-Type"))
	}
	for k, want := range map[string]string{"Cache-Control": "no-cache", "X-Content-Type-Options": "nosniff", "X-Robots-Tag": "noindex"} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}

	rec = e.do(t, http.MethodGet, base, "", nil, nil)
	if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != base+"/" {
		t.Errorf("redirect: status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	rec = e.do(t, http.MethodGet, base+"/style.css", "", nil, nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("css: status=%d type=%q", rec.Code, rec.Header().Get("Content-Type"))
	}

	rec = e.do(t, http.MethodGet, base+"/docs/", "", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "<h1>docs</h1>" {
		t.Errorf("dir index: status=%d body=%q", rec.Code, rec.Body)
	}

	rec = e.do(t, http.MethodPost, base+"/style.css", "", nil, nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST static: status = %d, want 405", rec.Code)
	}

	// Encoded traversal must not reach the app's meta.json or kv/.
	rec = e.do(t, http.MethodGet, base+"/..%2F..%2Fmeta.json", "", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("traversal: status = %d, want 404", rec.Code)
	}
	rec = e.do(t, http.MethodGet, base+"/missing.html", "", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing: status = %d, want 404", rec.Code)
	}
}

func TestAppSymlinkNotFollowed(t *testing.T) {
	e := newAppEnv(t)
	resp := e.create(t, siteBundle(t), "")
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Plant a symlink directly on disk; the store never creates one.
	if err := os.Symlink(secret, filepath.Join(e.dir(resp.ID), "files", "leak.txt")); err != nil {
		t.Fatal(err)
	}
	rec := e.do(t, http.MethodGet, "/t/acme/a/"+resp.ID+"/leak.txt", "", nil, nil)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "outside") {
		t.Errorf("symlink followed: status=%d body=%q", rec.Code, rec.Body)
	}
}

func TestAppAPIRouting(t *testing.T) {
	e := newAppEnv(t)
	resp := e.create(t, siteBundle(t), "")
	base := "/t/acme/a/" + resp.ID

	rec := e.do(t, http.MethodGet, base+"/api/hello?x=1", "", nil, map[string]string{
		"X-Hoard-Secret": "s3cret",
		"X-Other":        "keep",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("api call: status = %d, body %s", rec.Code, rec.Body)
	}
	if len(e.runner.calls) != 1 {
		t.Fatalf("runner calls = %d, want 1", len(e.runner.calls))
	}
	call := e.runner.calls[0]
	if want := "acme/" + resp.ID + "/files/api/hello.js"; call.Script != want {
		t.Errorf("script = %q, want %q", call.Script, want)
	}
	info, err := os.Stat(filepath.Join(e.dir(resp.ID), "files", "api", "hello.js"))
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("%d-%d", info.ModTime().UnixNano(), info.Size()); call.Version != want {
		t.Errorf("version = %q, want %q", call.Version, want)
	}
	if want := "http://example.com" + base + "/api/hello?x=1"; call.PublicURL != want {
		t.Errorf("public url = %q, want %q", call.PublicURL, want)
	}
	if call.Tenant != "acme" || call.AppID != resp.ID {
		t.Errorf("tenant/app = %q/%q", call.Tenant, call.AppID)
	}
	h := e.runner.headers[0]
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "x-hoard-") {
			t.Errorf("X-Hoard header leaked to runner: %s", k)
		}
	}
	if h.Get("X-Other") != "keep" {
		t.Error("non-X-Hoard header was dropped")
	}

	// Any method reaches the runner; directory form resolves to index.js.
	if rec := e.do(t, http.MethodPost, base+"/api/users", "", []byte("{}"), nil); rec.Code != http.StatusOK {
		t.Errorf("POST api: status = %d", rec.Code)
	}
	if got := e.runner.calls[len(e.runner.calls)-1].Script; got != "acme/"+resp.ID+"/files/api/users/index.js" {
		t.Errorf("dir api script = %q", got)
	}

	// Source is never served statically, and unknown functions 404 without calling the runner.
	before := len(e.runner.calls)
	rec = e.do(t, http.MethodGet, base+"/api/hello.js", "", nil, nil)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "export default") {
		t.Errorf("api source served: status=%d body=%q", rec.Code, rec.Body)
	}
	if rec := e.do(t, http.MethodGet, base+"/api/nope", "", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing function: status = %d, want 404", rec.Code)
	}
	if len(e.runner.calls) != before {
		t.Error("runner called for unresolved function")
	}

	// Functions disabled.
	e.srv.functions = nil
	if rec := e.do(t, http.MethodGet, base+"/api/hello", "", nil, nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("functions disabled: status = %d, want 503", rec.Code)
	}
}

func TestAppSingleFileReplace(t *testing.T) {
	e := newAppEnv(t)
	resp := e.create(t, siteBundle(t), "")
	base := "/t/acme/a/" + resp.ID
	fnPath := base + "/api/hello"

	e.do(t, http.MethodGet, fnPath, "", nil, nil)
	oldVersion := e.runner.calls[0].Version

	rec := e.do(t, http.MethodPut, "/t/acme/apps/"+resp.ID+"/files/api/hello.js", e.tok, []byte("export default () => 'changed and longer'"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("file put: status = %d, body %s", rec.Code, rec.Body)
	}
	e.do(t, http.MethodGet, fnPath, "", nil, nil)
	if newVersion := e.runner.calls[1].Version; newVersion == oldVersion {
		t.Error("version did not change after file replace")
	}

	rec = e.do(t, http.MethodPut, "/t/acme/apps/"+resp.ID+"/files/index.html", e.tok, []byte("<h1>new</h1>"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("static put: status = %d", rec.Code)
	}
	if rec := e.do(t, http.MethodGet, base+"/", "", nil, nil); rec.Body.String() != "<h1>new</h1>" {
		t.Errorf("static not updated: %q", rec.Body)
	}

	// Traversal and dotfiles are refused.
	if rec := e.do(t, http.MethodPut, "/t/acme/apps/"+resp.ID+"/files/..%2Fevil.txt", e.tok, []byte("x"), nil); rec.Code != http.StatusBadRequest {
		t.Errorf("traversal put: status = %d, want 400", rec.Code)
	}
	if rec := e.do(t, http.MethodPut, "/t/acme/apps/"+resp.ID+"/files/.hidden", e.tok, []byte("x"), nil); rec.Code != http.StatusBadRequest {
		t.Errorf("dotfile put: status = %d, want 400", rec.Code)
	}

	m, _ := loadAppMeta(e.dir(resp.ID))
	if m.UpdatedBy != "ci" {
		t.Errorf("updated_by = %q, want ci", m.UpdatedBy)
	}
}

func TestAppBundleReplaceKeepsKVAndID(t *testing.T) {
	e := newAppEnv(t)
	resp := e.create(t, siteBundle(t), "?ttl=1d")
	kvFile := filepath.Join(e.dir(resp.ID), "kv", "state.db")
	if err := os.MkdirAll(filepath.Dir(kvFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kvFile, []byte("runtime data"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := e.do(t, http.MethodPut, "/t/acme/apps/"+resp.ID, e.tok, buildZip(t, []zipEntry{{name: "new.html", body: "<p>v2</p>"}}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("replace: status = %d, body %s", rec.Code, rec.Body)
	}
	var got appResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.ID != resp.ID || got.URL != resp.URL {
		t.Errorf("replace changed id/url: %+v", got)
	}
	if got.FileCount != 1 {
		t.Errorf("file_count = %d, want 1", got.FileCount)
	}
	if !got.ExpiresAt.Equal(resp.ExpiresAt) {
		t.Errorf("expiry changed without ?ttl: %v -> %v", resp.ExpiresAt, got.ExpiresAt)
	}
	if data, err := os.ReadFile(kvFile); err != nil || string(data) != "runtime data" {
		t.Errorf("kv/ not preserved: %v %q", err, data)
	}
	if rec := e.do(t, http.MethodGet, "/t/acme/a/"+resp.ID+"/", "", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("old index still served: status = %d", rec.Code)
	}
	if rec := e.do(t, http.MethodGet, "/t/acme/a/"+resp.ID+"/new.html", "", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("new file not served: status = %d", rec.Code)
	}

	// ?ttl= replaces the expiry.
	rec = e.do(t, http.MethodPut, "/t/acme/apps/"+resp.ID+"?ttl=1h", e.tok, buildZip(t, []zipEntry{{name: "x.html", body: "x"}}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("replace with ttl: status = %d", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if !got.ExpiresAt.Before(resp.ExpiresAt) {
		t.Errorf("?ttl=1h did not shorten expiry: %v", got.ExpiresAt)
	}
	m, _ := loadAppMeta(e.dir(resp.ID))
	if m.UpdatedBy != "ci" {
		t.Errorf("updated_by = %q, want ci", m.UpdatedBy)
	}
}

func TestAppDeleteFileAndApp(t *testing.T) {
	e := newAppEnv(t)
	resp := e.create(t, siteBundle(t), "")
	base := "/t/acme/a/" + resp.ID

	rec := e.do(t, http.MethodDelete, "/t/acme/apps/"+resp.ID+"/files/style.css", e.tok, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete file: status = %d, body %s", rec.Code, rec.Body)
	}
	if rec := e.do(t, http.MethodGet, base+"/style.css", "", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleted file served: status = %d", rec.Code)
	}
	if rec := e.do(t, http.MethodDelete, "/t/acme/apps/"+resp.ID+"/files/style.css", e.tok, nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("second file delete: status = %d, want 404", rec.Code)
	}

	rec = e.do(t, http.MethodDelete, "/t/acme/apps/"+resp.ID, e.tok, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete app: status = %d", rec.Code)
	}
	if _, err := os.Stat(e.dir(resp.ID)); !os.IsNotExist(err) {
		t.Error("app dir not removed")
	}
	if rec := e.do(t, http.MethodGet, base+"/", "", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleted app served: status = %d", rec.Code)
	}
}

func TestAppExpiryAndSweep(t *testing.T) {
	e := newAppEnv(t)
	expired := e.create(t, siteBundle(t), "?ttl=1h")
	live := e.create(t, buildZip(t, []zipEntry{{name: "a.html", body: "a"}}), "")
	e.expire(t, expired.ID)

	// Expired on request: 404 and removed.
	if rec := e.do(t, http.MethodGet, "/t/acme/a/"+expired.ID+"/", "", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("expired serve: status = %d, want 404", rec.Code)
	}
	if _, err := os.Stat(e.dir(expired.ID)); !os.IsNotExist(err) {
		t.Error("expired app not deleted on access")
	}

	// Listing hides expired apps.
	rec := e.do(t, http.MethodGet, "/t/acme/apps", e.tok, nil, nil)
	var list struct {
		Apps []appResponse `json:"apps"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Apps) != 1 || list.Apps[0].ID != live.ID {
		t.Errorf("list = %+v, want only %s", list.Apps, live.ID)
	}

	// Sweep removes expired apps and keeps live ones.
	swept := e.create(t, siteBundle(t), "")
	e.expire(t, swept.ID)
	e.srv.apps.Sweep(time.Now())
	if _, err := os.Stat(e.dir(swept.ID)); !os.IsNotExist(err) {
		t.Error("sweep kept expired app")
	}
	if _, err := os.Stat(e.dir(live.ID)); err != nil {
		t.Errorf("sweep removed live app: %v", err)
	}

	e.srv.apps.DeleteTenant("acme")
	if _, err := os.Stat(filepath.Join(e.srv.store.dir, "apps", "acme")); !os.IsNotExist(err) {
		t.Error("DeleteTenant left apps behind")
	}
}

func TestAppManagementRequiresAuth(t *testing.T) {
	e := newAppEnv(t)
	resp := e.create(t, siteBundle(t), "")
	legacy, _, _ := mintJWT(e.srv.cfg.JWTSecret, "old", time.Hour)

	type call struct{ method, path string }
	calls := []call{
		{http.MethodPut, "/t/acme/apps"},
		{http.MethodGet, "/t/acme/apps"},
		{http.MethodPut, "/t/acme/apps/" + resp.ID},
		{http.MethodDelete, "/t/acme/apps/" + resp.ID},
		{http.MethodPut, "/t/acme/apps/" + resp.ID + "/files/a.txt"},
		{http.MethodDelete, "/t/acme/apps/" + resp.ID + "/files/index.html"},
	}
	for _, c := range calls {
		if rec := e.do(t, c.method, c.path, "", []byte("x"), nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without token: status = %d, want 401", c.method, c.path, rec.Code)
		}
		if rec := e.do(t, c.method, c.path, legacy, []byte("x"), nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with legacy token: status = %d, want 401", c.method, c.path, rec.Code)
		}
	}

	// Public serving needs no token.
	if rec := e.do(t, http.MethodGet, "/t/acme/a/"+resp.ID+"/", "", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("public serve: status = %d", rec.Code)
	}
}
