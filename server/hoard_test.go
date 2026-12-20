package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T, extra map[string]string) (*Server, *httptest.Server, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"DATA_DIR": dir, "BASE_URL": "http://127.0.0.1:3000"}
	for k, v := range extra {
		env[k] = v
	}
	cfg, err := LoadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	db, err := OpenDB(context.Background(), cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srvObj, err := NewServer(cfg, db, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	srvObj.now = func() time.Time { return now }
	srvObj.limiter = newLimiter(1000, time.Minute)
	ts := httptest.NewServer(srvObj.Handler())
	t.Cleanup(ts.Close)
	return srvObj, ts, &now
}

func doReq(t *testing.T, c *http.Client, method, u string, body io.Reader, ctype string, headers map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, u, body)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestConfigAndTTL(t *testing.T) {
	for _, tc := range []struct {
		in    string
		want  time.Duration
		never bool
	}{
		{"never", 0, true}, {"0", 0, true}, {"3d", 72 * time.Hour, false}, {"24h", 24 * time.Hour, false},
	} {
		d, n, err := ParseTTL(tc.in)
		if err != nil || d != tc.want || n != tc.never {
			t.Fatalf("ParseTTL(%q) = %v, %v, %v", tc.in, d, n, err)
		}
	}
	if _, _, err := ParseTTL("bad"); err == nil {
		t.Fatal("expected error for invalid TTL")
	}
	if _, err := LoadConfig(func(k string) string {
		return map[string]string{"FILES_DEFAULT_TTL": "never", "FILES_ALLOW_NEVER_EXPIRE": "false"}[k]
	}); err == nil {
		t.Fatal("expected conflict error when default=never and allowNever=false")
	}
}

func TestAuthFilesQuotaAndServing(t *testing.T) {
	srvObj, ts, now := newTestServer(t, map[string]string{
		"BASE_URL":          "http://127.0.0.1:3000",
		"MAX_STORAGE_BYTES": "1000",
		"FILES_DEFAULT_TTL": "3d",
	})
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	csrf := map[string]string{CSRFHeader: "1"}

	// CSRF required on cookie mutations.
	res := doReq(t, c, "POST", ts.URL+APIPrefix+"/auth/sign-up", strings.NewReader(`{"name":"A","email":"a@x.io","password":"password123"}`), "application/json", nil)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d, want 403", res.StatusCode)
	}
	res.Body.Close()

	// First account bootstraps even with default SIGNUP_MODE=closed.
	res = doReq(t, c, "POST", ts.URL+APIPrefix+"/auth/sign-up", strings.NewReader(`{"name":"Alice","email":"a@x.io","password":"password123"}`), "application/json", csrf)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("sign-up = %d", res.StatusCode)
	}
	res.Body.Close()

	// Second account blocked when SIGNUP_MODE=closed.
	res = doReq(t, &http.Client{}, "POST", ts.URL+APIPrefix+"/auth/sign-up", strings.NewReader(`{"name":"Bob","email":"b@x.io","password":"password123"}`), "application/json", csrf)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("second signup = %d, want 403", res.StatusCode)
	}
	res.Body.Close()

	// Direct upload (400 bytes).
	video := bytes.Repeat([]byte("V"), 400)
	res = doReq(t, c, "PUT", ts.URL+APIPrefix+"/files/upload/clip.mp4", bytes.NewReader(video), "video/mp4", csrf)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("upload = %d", res.StatusCode)
	}
	var up struct {
		File File `json:"file"`
	}
	_ = json.NewDecoder(res.Body).Decode(&up)
	res.Body.Close()
	if up.File.Size != 400 || up.File.ContentType != "video/mp4" || up.File.ExpiresAt == nil {
		t.Fatalf("unexpected file: %+v", up.File)
	}

	// Range seeking on public /f/{id}/{filename}.
	pubURL := ts.URL + "/f/" + up.File.ID + "/clip.mp4"
	res = doReq(t, &http.Client{}, "GET", pubURL, nil, "", map[string]string{"Range": "bytes=0-9"})
	if res.StatusCode != http.StatusPartialContent || res.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" {
		t.Fatalf("range = %d corp=%q", res.StatusCode, res.Header.Get("Cross-Origin-Resource-Policy"))
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if len(b) != 10 {
		t.Fatalf("range len = %d, want 10", len(b))
	}

	// HTML gets CSP: sandbox on same-origin serving.
	res = doReq(t, c, "PUT", ts.URL+APIPrefix+"/files/upload/xss.html?ttl=never", strings.NewReader("<h1>hi</h1>"), "text/html", csrf)
	var upHTML struct {
		File File `json:"file"`
	}
	_ = json.NewDecoder(res.Body).Decode(&upHTML)
	res.Body.Close()
	if upHTML.File.ExpiresAt != nil {
		t.Fatal("expected never expiry")
	}
	res = doReq(t, &http.Client{}, "GET", ts.URL+"/f/"+upHTML.File.ID+"/xss.html", nil, "", nil)
	if res.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("HTML CSP = %q, want sandbox", res.Header.Get("Content-Security-Policy"))
	}
	res.Body.Close()

	// Storage limit blocks 700 more bytes (400+11+700 > 1000).
	res = doReq(t, c, "PUT", ts.URL+APIPrefix+"/files/upload/big.bin", bytes.NewReader(bytes.Repeat([]byte("X"), 700)), "application/octet-stream", csrf)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("over quota = %d, want 403", res.StatusCode)
	}
	res.Body.Close()

	// Advance 4 days -> clip.mp4 expires and sweeps; xss.html stays.
	*now = now.Add(96 * time.Hour)
	if removed := srvObj.Sweep(context.Background()); removed != 1 {
		t.Fatalf("swept = %d, want 1", removed)
	}
	res = doReq(t, &http.Client{}, "GET", pubURL, nil, "", nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("expired file = %d, want 404", res.StatusCode)
	}
	res.Body.Close()
}

func TestChunkedUploadAndDedicatedFilesDomain(t *testing.T) {
	srvObj, _, _ := newTestServer(t, map[string]string{
		"BASE_URL":     "https://hoard.example.com",
		"FILES_DOMAIN": "f.example.com",
	})
	h := srvObj.Handler()
	req := func(method, target string, body io.Reader, ctype string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, body)
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		r.Header.Set(CSRFHeader, "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	w := req("POST", "https://hoard.example.com"+APIPrefix+"/auth/sign-up",
		strings.NewReader(`{"name":"A","email":"a@x.io","password":"password123"}`), "application/json", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("sign-up: %d %s", w.Code, w.Body.String())
	}
	ck := w.Result().Cookies()[0]

	w = req("POST", "https://hoard.example.com"+APIPrefix+"/files/uploads",
		strings.NewReader(`{"filename":"movie.mp4","size":15,"ttl":"7d"}`), "application/json", ck)
	var initRes struct {
		UploadID string `json:"uploadId"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &initRes)
	for _, tc := range [][2]string{{"0", "hello "}, {"1", "chunked "}, {"2", "!"}} {
		w = req("PUT", "https://hoard.example.com"+APIPrefix+"/files/uploads/"+initRes.UploadID+"/chunks/"+tc[0],
			strings.NewReader(tc[1]), "application/octet-stream", ck)
		if w.Code != http.StatusOK {
			t.Fatalf("chunk %s: %d", tc[0], w.Code)
		}
	}
	w = req("POST", "https://hoard.example.com"+APIPrefix+"/files/uploads/"+initRes.UploadID+"/complete",
		strings.NewReader(`{"chunks":3}`), "application/json", ck)
	var done struct {
		File File `json:"file"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &done)
	if done.File.Size != 15 || !strings.HasPrefix(done.File.URL, "https://f.example.com/f/") {
		t.Fatalf("completed: %+v", done.File)
	}
	// Control host redirects to FILES_DOMAIN; FILES_DOMAIN serves bytes.
	w = req("GET", "https://hoard.example.com/f/"+done.File.ID+"/movie.mp4", nil, "", nil)
	if w.Code != http.StatusFound || w.Header().Get("Location") != done.File.URL {
		t.Fatalf("redirect: %d %q", w.Code, w.Header().Get("Location"))
	}
	w = req("GET", "https://f.example.com/f/"+done.File.ID+"/movie.mp4", nil, "", nil)
	if w.Code != http.StatusOK || w.Body.String() != "hello chunked !" {
		t.Fatalf("files domain: %d %q", w.Code, w.Body.String())
	}
}

func TestCLIFlow(t *testing.T) {
	_, ts, _ := newTestServer(t, nil)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	csrf := map[string]string{CSRFHeader: "1"}
	doReq(t, c, "POST", ts.URL+APIPrefix+"/auth/sign-up", strings.NewReader(`{"name":"A","email":"a@x.io","password":"password123"}`), "application/json", csrf).Body.Close()
	res := doReq(t, c, "POST", ts.URL+APIPrefix+"/api-keys", strings.NewReader(`{"name":"cli"}`), "application/json", csrf)
	var keyRes struct {
		Key string `json:"key"`
	}
	_ = json.NewDecoder(res.Body).Decode(&keyRes)
	res.Body.Close()

	cfgFile := filepath.Join(t.TempDir(), "cfg.json")
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := RunCLI(args, CLIEnv{
			Stdout: &out, Stderr: &errb,
			Getenv: func(k string) string {
				if k == "HOARD_CONFIG" {
					return cfgFile
				}
				return ""
			},
			HTTP: ts.Client(), Version: "test",
		})
		return code, out.String(), errb.String()
	}

	if code, _, errb := run("login", "--url", ts.URL, "--token", keyRes.Key); code != 0 {
		t.Fatalf("login: %d %s", code, errb)
	}
	if code, out, _ := run("whoami"); code != 0 || !strings.Contains(out, "a@x.io") {
		t.Fatalf("whoami: %d %q", code, out)
	}
	sample := filepath.Join(t.TempDir(), "note.txt")
	_ = os.WriteFile(sample, []byte("hello cli"), 0o600)
	code, out, errb := run("upload", sample, "--ttl", "7d")
	if code != 0 || !strings.Contains(out, "/f/") {
		t.Fatalf("upload: %d out=%q err=%q", code, out, errb)
	}
	if code, out, _ := run("files"); code != 0 || !strings.Contains(out, "note.txt") {
		t.Fatalf("files: %d %q", code, out)
	}
	id := strings.Split(strings.TrimSpace(strings.Split(out, "/f/")[1]), "/")[0]
	if code, _, errb := run("files", "delete", id); code != 0 {
		t.Fatalf("delete: %d %s", code, errb)
	}
}

func TestLegacyFileLinks(t *testing.T) {
	srv, ts, _ := newTestServer(t, nil)
	writeLegacy := func(dir, name, ct, body string, exp time.Time) {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		meta, _ := json.Marshal(map[string]any{"filename": name, "content_type": ct, "expires_at": exp})
		_ = os.WriteFile(filepath.Join(dir, "meta.json"), meta, 0o600)
		_ = os.WriteFile(filepath.Join(dir, "blob"), []byte(body), 0o600)
	}

	now := srv.now()
	writeLegacy(filepath.Join(srv.cfg.DataDir, "t", "s", "mlosz"), "bone.apk", "application/vnd.android.package-archive", "apk-bytes", now.Add(time.Hour))
	writeLegacy(filepath.Join(srv.cfg.DataDir, "abc12"), "old.txt", "text/plain", "root-bytes", now.Add(time.Hour))
	writeLegacy(filepath.Join(srv.cfg.DataDir, "t", "s", "old99"), "gone.txt", "text/plain", "expired", now.Add(-time.Minute))

	res, err := http.Get(ts.URL + "/t/s/f/mlosz/bone.apk")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("legacy tenant link failed: %v %v", err, res.StatusCode)
	}
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if string(b) != "apk-bytes" {
		t.Fatalf("unexpected body %q", string(b))
	}

	res2, err := http.Get(ts.URL + "/f/abc12/old.txt")
	if err != nil || res2.StatusCode != http.StatusOK {
		t.Fatalf("legacy root link failed: %v %v", err, res2.StatusCode)
	}
	b2, _ := io.ReadAll(res2.Body)
	_ = res2.Body.Close()
	if string(b2) != "root-bytes" {
		t.Fatalf("unexpected root body %q", string(b2))
	}

	res3, _ := http.Get(ts.URL + "/t/s/f/old99/gone.txt")
	_ = res3.Body.Close()
	if res3.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for expired legacy link, got %d", res3.StatusCode)
	}

	// Add a 100-year "never expire" legacy file, bootstrap an owner, and verify auto-import.
	writeLegacy(filepath.Join(srv.cfg.DataDir, "t", "s", "perm1"), "forever.apk", "application/vnd.android.package-archive", "forever-bytes", now.Add(100*365*24*time.Hour))

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	csrf := map[string]string{CSRFHeader: "1"}
	su := doReq(t, c, "POST", ts.URL+APIPrefix+"/auth/sign-up", strings.NewReader(`{"name":"Owner","email":"owner@x.io","password":"password123"}`), "application/json", csrf)
	_ = su.Body.Close()
	if su.StatusCode != http.StatusCreated {
		t.Fatalf("sign-up = %d", su.StatusCode)
	}

	// Imported files now appear in GET /files; expired legacy file is skipped; 100y becomes null (never).
	lr := doReq(t, c, "GET", ts.URL+APIPrefix+"/files", nil, "", nil)
	var list struct {
		Files []File `json:"files"`
	}
	_ = json.NewDecoder(lr.Body).Decode(&list)
	_ = lr.Body.Close()
	if len(list.Files) != 3 {
		t.Fatalf("expected 3 imported files, got %d: %+v", len(list.Files), list.Files)
	}
	byID := map[string]File{}
	for _, f := range list.Files {
		byID[f.ID] = f
	}
	if byID["perm1"].ExpiresAt != nil {
		t.Fatalf("expected 100y legacy file to import with nil ExpiresAt, got %v", *byID["perm1"].ExpiresAt)
	}
	if byID["mlosz"].Filename != "bone.apk" || byID["abc12"].Filename != "old.txt" {
		t.Fatalf("unexpected imported filenames: %+v", byID)
	}

	// Both old /t/s/f/<id> and new /f/<id>/<filename> URLs serve the imported file.
	for _, path := range []string{"/t/s/f/mlosz", "/t/s/f/mlosz/bone.apk", "/f/mlosz/bone.apk"} {
		r, err := http.Get(ts.URL + path)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("GET %s failed: %v %d", path, err, r.StatusCode)
		}
		got, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if string(got) != "apk-bytes" {
			t.Fatalf("GET %s body = %q", path, string(got))
		}
	}

	// Deleting an imported file via API removes it from both /f/ and /t/s/f/ and does not re-import.
	dr := doReq(t, c, "DELETE", ts.URL+APIPrefix+"/files/mlosz", nil, "", csrf)
	_ = dr.Body.Close()
	if dr.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /files/mlosz = %d", dr.StatusCode)
	}
	if n := srv.ImportLegacyFiles(context.Background()); n != 0 {
		t.Fatalf("expected 0 re-imported files, got %d", n)
	}
	for _, path := range []string{"/t/s/f/mlosz", "/f/mlosz/bone.apk"} {
		r, _ := http.Get(ts.URL + path)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 after delete on %s, got %d", path, r.StatusCode)
		}
	}
}

func TestGoogleOAuthFlow(t *testing.T) {
	var curEmail, curName string
	var gotVerifier string
	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			gotVerifier = r.FormValue("code_verifier")
			if r.FormValue("client_id") != "cid" || r.FormValue("client_secret") != "csec" || gotVerifier == "" {
				http.Error(w, "bad token req", http.StatusBadRequest)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"access_token": "goog_tok"})
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer goog_tok" {
				http.Error(w, "unauth", http.StatusUnauthorized)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"email": curEmail, "email_verified": true, "name": curName,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGoogle.Close()

	srv, ts, _ := newTestServer(t, map[string]string{
		"GOOGLE_CLIENT_ID":     "cid",
		"GOOGLE_CLIENT_SECRET": "csec",
		"ALLOWED_EMAILS":       "friend@example.com",
	})
	srv.googleAuthEndpoint = mockGoogle.URL + "/auth"
	srv.googleTokenEndpoint = mockGoogle.URL + "/token"
	srv.googleUserInfoEndpoint = mockGoogle.URL + "/userinfo"
	srv.oauthHTTP = mockGoogle.Client()

	runOAuth := func(email, name string) (*http.Client, *http.Response) {
		curEmail, curName = email, name
		jar, _ := cookiejar.New(nil)
		c := &http.Client{
			Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		startRes, err := c.Get(ts.URL + APIPrefix + "/auth/google/start")
		if err != nil || startRes.StatusCode != http.StatusFound {
			t.Fatalf("start: err=%v status=%v", err, startRes.StatusCode)
		}
		_ = startRes.Body.Close()
		loc, err := url.Parse(startRes.Header.Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		if loc.Query().Get("code_challenge_method") != "S256" || loc.Query().Get("state") == "" {
			t.Fatalf("missing PKCE/state in redirect: %s", loc)
		}
		cbRes, err := c.Get(ts.URL + APIPrefix + "/auth/google/callback?code=abc&state=" + url.QueryEscape(loc.Query().Get("state")))
		if err != nil {
			t.Fatal(err)
		}
		_ = cbRes.Body.Close()
		return c, cbRes
	}

	// 1. First Google sign-in bootstraps account.
	c1, res1 := runOAuth("owner@example.com", "Owner")
	if res1.StatusCode != http.StatusFound || res1.Header.Get("Location") != "/" {
		t.Fatalf("bootstrap callback = %d loc=%q", res1.StatusCode, res1.Header.Get("Location"))
	}
	if gotVerifier == "" {
		t.Fatal("expected PKCE code_verifier to be sent to token endpoint")
	}
	meRes, err := c1.Get(ts.URL + APIPrefix + "/me")
	if err != nil {
		t.Fatal(err)
	}
	var me struct {
		User *User `json:"user"`
	}
	_ = json.NewDecoder(meRes.Body).Decode(&me)
	_ = meRes.Body.Close()
	if me.User == nil || me.User.Email != "owner@example.com" {
		t.Fatalf("expected signed-in owner, got %+v", me.User)
	}

	// 2. Second unapproved email is blocked when SIGNUP_MODE=closed.
	_, res2 := runOAuth("stranger@example.com", "Stranger")
	if !strings.Contains(res2.Header.Get("Location"), "auth_error=") {
		t.Fatalf("expected auth_error redirect for stranger, got %q", res2.Header.Get("Location"))
	}

	// 3. Allowlisted email in ALLOWED_EMAILS succeeds.
	_, res3 := runOAuth("friend@example.com", "Friend")
	if res3.StatusCode != http.StatusFound || res3.Header.Get("Location") != "/" {
		t.Fatalf("allowlisted user callback = %d loc=%q", res3.StatusCode, res3.Header.Get("Location"))
	}

	// 4. Password sign-up / sign-in are disabled while Google OAuth is enabled.
	csrf := map[string]string{CSRFHeader: "1"}
	rIn := doReq(t, c1, "POST", ts.URL+APIPrefix+"/auth/sign-in", strings.NewReader(`{"email":"owner@example.com","password":"password123"}`), "application/json", csrf)
	_ = rIn.Body.Close()
	if rIn.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on password sign-in with Google enabled, got %d", rIn.StatusCode)
	}
	rUp := doReq(t, c1, "POST", ts.URL+APIPrefix+"/auth/sign-up", strings.NewReader(`{"name":"X","email":"x@example.com","password":"password123"}`), "application/json", csrf)
	_ = rUp.Body.Close()
	if rUp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on password sign-up with Google enabled, got %d", rUp.StatusCode)
	}
}

func TestThumbnailCachingAndCleanup(t *testing.T) {
	_, ts, _ := newTestServer(t, nil)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	csrf := map[string]string{CSRFHeader: "1"}

	res := doReq(t, c, "POST", ts.URL+APIPrefix+"/auth/sign-up", strings.NewReader(`{"name":"Owner","email":"o@x.io","password":"password123"}`), "application/json", csrf)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("sign-up = %d", res.StatusCode)
	}

	up := doReq(t, c, "PUT", ts.URL+APIPrefix+"/files/upload/demo.mp4", strings.NewReader("fake-mp4"), "video/mp4", csrf)
	var upBody struct {
		File File `json:"file"`
	}
	_ = json.NewDecoder(up.Body).Decode(&upBody)
	_ = up.Body.Close()
	id := upBody.File.ID

	// Non-image rejected.
	bad := doReq(t, c, "PUT", ts.URL+APIPrefix+"/thumbs/"+id, strings.NewReader("<svg></svg>"), "image/svg+xml", csrf)
	_ = bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-raster thumb, got %d", bad.StatusCode)
	}

	// Minimal valid JPEG header bytes.
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xff, 0xd9}
	put := doReq(t, c, "PUT", ts.URL+APIPrefix+"/thumbs/"+id, bytes.NewReader(jpeg), "image/jpeg", csrf)
	_ = put.Body.Close()
	if put.StatusCode != http.StatusOK {
		t.Fatalf("PUT thumb = %d", put.StatusCode)
	}

	// Listing exposes thumbUrl; GET serves immutable JPEG.
	lr := doReq(t, c, "GET", ts.URL+APIPrefix+"/files", nil, "", nil)
	var list struct {
		Files []File `json:"files"`
	}
	_ = json.NewDecoder(lr.Body).Decode(&list)
	_ = lr.Body.Close()
	if len(list.Files) != 1 || list.Files[0].ThumbURL != APIPrefix+"/thumbs/"+id {
		t.Fatalf("expected thumbUrl in list, got %+v", list.Files)
	}
	get := doReq(t, c, "GET", ts.URL+list.Files[0].ThumbURL, nil, "", nil)
	gotBytes, _ := io.ReadAll(get.Body)
	_ = get.Body.Close()
	if get.StatusCode != http.StatusOK || get.Header.Get("Content-Type") != "image/jpeg" || !strings.Contains(get.Header.Get("Cache-Control"), "immutable") || !bytes.Equal(gotBytes, jpeg) {
		t.Fatalf("GET thumb = %d ct=%q cc=%q len=%d", get.StatusCode, get.Header.Get("Content-Type"), get.Header.Get("Cache-Control"), len(gotBytes))
	}

	// Unauthenticated client cannot read private thumb.
	unauth := doReq(t, &http.Client{}, "GET", ts.URL+list.Files[0].ThumbURL, nil, "", nil)
	_ = unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth GET thumb = %d, want 401", unauth.StatusCode)
	}

	// Deleting file removes thumb.
	del := doReq(t, c, "DELETE", ts.URL+APIPrefix+"/files/"+id, nil, "", csrf)
	_ = del.Body.Close()
	if del.StatusCode != http.StatusOK {
		t.Fatalf("DELETE file = %d", del.StatusCode)
	}
	gone := doReq(t, c, "GET", ts.URL+list.Files[0].ThumbURL, nil, "", nil)
	_ = gone.Body.Close()
	if gone.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for deleted file thumb, got %d", gone.StatusCode)
	}
}
