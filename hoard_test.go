package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T, extra map[string]string) (*server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"DATA_DIR": dir, "BASE_URL": "http://127.0.0.1"}
	for k, v := range extra {
		env[k] = v
	}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	st, err := openStore(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := newServer(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.handler())
	t.Cleanup(ts.Close)
	srv.cfg.BaseURL = ts.URL
	return srv, ts
}

func doJSON(t *testing.T, c *http.Client, method, u string, body any, token string) (*http.Response, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, u, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	} else if method != "GET" && method != "HEAD" {
		req.Header.Set(csrfHeader, "1")
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res, data
}

func TestConfigAndTTL(t *testing.T) {
	d, err := parseTTL("7d")
	if err != nil || d != 7*24*time.Hour || formatTTL(d) != "7d" {
		t.Fatalf("7d parse/format failed: %v %v", d, err)
	}
	if d, err := parseTTL("never"); err != nil || d != 0 || formatTTL(0) != "never" {
		t.Fatalf("never failed: %v %v", d, err)
	}
	if cleanFilename("../evil/foo\"bar.mp4") != "foo_bar.mp4" {
		t.Fatalf("cleanFilename failed")
	}
	if _, err := loadConfig(func(k string) string {
		if k == "FILES_DEFAULT_TTL" {
			return "never"
		}
		if k == "FILES_ALLOW_NEVER_EXPIRE" {
			return "false"
		}
		return ""
	}); err == nil {
		t.Fatal("expected error when default=never and allowNever=false")
	}
}

func TestAuthFilesQuotaAndServing(t *testing.T) {
	srv, ts := newTestServer(t, map[string]string{"MAX_STORAGE_BYTES": "100"})
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}

	// First account bootstraps; closed mode rejects a second sign-up.
	res, _ := doJSON(t, c, "POST", ts.URL+apiPrefix+"/auth/sign-up", map[string]string{
		"name": "Alice", "email": "alice@example.com", "password": "password123",
	}, "")
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("sign-up status = %d", res.StatusCode)
	}
	res, _ = doJSON(t, c, "POST", ts.URL+apiPrefix+"/auth/sign-up", map[string]string{
		"name": "Bob", "email": "bob@example.com", "password": "password123",
	}, "")
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("closed second sign-up status = %d", res.StatusCode)
	}

	// Create API key & update user default TTL.
	res, raw := doJSON(t, c, "POST", ts.URL+apiPrefix+"/api-keys", map[string]string{"name": "cli"}, "")
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create key = %d %s", res.StatusCode, raw)
	}
	var keyRes struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(raw, &keyRes)
	if !strings.HasPrefix(keyRes.Key, apiKeyPrefix) {
		t.Fatalf("unexpected key %q", keyRes.Key)
	}
	res, _ = doJSON(t, c, "PATCH", ts.URL+apiPrefix+"/me/settings", map[string]string{"defaultFileTtl": "7d"}, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update settings = %d", res.StatusCode)
	}

	// Direct upload HTML (must be CSP sandboxed on same origin) + Range check.
	payload := "<html><body><script>alert(1)</script>hello world</body></html>"
	req, _ := http.NewRequest("PUT", ts.URL+apiPrefix+"/files/upload/demo.html?ttl=never", strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+keyRes.Key)
	uRes, err := http.DefaultClient.Do(req)
	if err != nil || uRes.StatusCode != http.StatusCreated {
		t.Fatalf("upload err=%v status=%v", err, uRes.StatusCode)
	}
	var up struct {
		File fileRecord `json:"file"`
	}
	_ = json.NewDecoder(uRes.Body).Decode(&up)
	_ = uRes.Body.Close()

	// Exceeding MAX_STORAGE_BYTES fails cleanly with 507.
	req2, _ := http.NewRequest("PUT", ts.URL+apiPrefix+"/files/upload/big.bin", bytes.NewReader(make([]byte, 80)))
	req2.Header.Set("Authorization", "Bearer "+keyRes.Key)
	r2, _ := http.DefaultClient.Do(req2)
	_ = r2.Body.Close()
	if r2.StatusCode != http.StatusInsufficientStorage {
		t.Fatalf("expected 507 quota exceeded, got %d", r2.StatusCode)
	}

	// Serve public file: check sandbox CSP and Range seeking.
	gRes, err := http.Get(up.File.URL)
	if err != nil || gRes.StatusCode != http.StatusOK {
		t.Fatalf("get public file: %v %v", err, gRes.StatusCode)
	}
	if gRes.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("expected sandbox CSP, got %q", gRes.Header.Get("Content-Security-Policy"))
	}
	if gRes.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" {
		t.Fatalf("missing CORP")
	}
	_ = gRes.Body.Close()

	rReq, _ := http.NewRequest("GET", up.File.URL, nil)
	rReq.Header.Set("Range", "bytes=0-5")
	rRes, _ := http.DefaultClient.Do(rReq)
	b, _ := io.ReadAll(rRes.Body)
	_ = rRes.Body.Close()
	if rRes.StatusCode != http.StatusPartialContent || string(b) != "<html>" {
		t.Fatalf("range failed: %d %q", rRes.StatusCode, string(b))
	}

	// Persistence check: reopen store from disk and verify file survived.
	reopened, err := openStore(srv.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := reopened.listFiles(up.File.ID, 0, srv.cfg.fileURL)
	_ = files
	if len(reopened.data.Files) != 1 {
		t.Fatalf("expected 1 persisted file, got %d", len(reopened.data.Files))
	}

	// Update expiry and sweep.
	res, _ = doJSON(t, c, "PATCH", ts.URL+apiPrefix+"/files/"+up.File.ID, map[string]string{"ttl": "1s"}, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("patch expiry = %d", res.StatusCode)
	}
	srv.now = func() time.Time { return time.Now().Add(5 * time.Second) }
	srv.sweep()
	g404, _ := http.Get(up.File.URL)
	_ = g404.Body.Close()
	if g404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after sweep, got %d", g404.StatusCode)
	}
}

func TestChunkedUploadAndDedicatedFilesDomain(t *testing.T) {
	srv, ts := newTestServer(t, map[string]string{
		"FILES_DOMAIN":          "files.example.test",
		"FILES_CHUNK_MAX_BYTES": "10",
	})
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	_, _ = doJSON(t, c, "POST", ts.URL+apiPrefix+"/auth/sign-up", map[string]string{
		"name": "Alice", "email": "alice@example.com", "password": "password123",
	}, "")

	res, raw := doJSON(t, c, "POST", ts.URL+apiPrefix+"/files/uploads", map[string]any{
		"filename": "clip.mp4", "size": 15, "ttl": "24h",
	}, "")
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("init = %d %s", res.StatusCode, raw)
	}
	var initRes struct {
		UploadID string `json:"uploadId"`
	}
	_ = json.Unmarshal(raw, &initRes)

	for i, part := range []string{"0123456789", "abcde"} {
		req, _ := http.NewRequest("PUT", ts.URL+apiPrefix+"/files/uploads/"+initRes.UploadID+"/chunks/"+string(rune('0'+i)), strings.NewReader(part))
		req.Header.Set(csrfHeader, "1")
		pr, _ := c.Do(req)
		_ = pr.Body.Close()
		if pr.StatusCode != http.StatusOK {
			t.Fatalf("chunk %d status = %d", i, pr.StatusCode)
		}
	}
	res, raw = doJSON(t, c, "POST", ts.URL+apiPrefix+"/files/uploads/"+initRes.UploadID+"/complete", map[string]any{"chunks": 2}, "")
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("complete = %d %s", res.StatusCode, raw)
	}
	var done struct {
		File fileRecord `json:"file"`
	}
	_ = json.Unmarshal(raw, &done)
	if !strings.HasPrefix(done.File.URL, "http://files.example.test/f/") || done.File.Size != 15 {
		t.Fatalf("unexpected chunked result: %+v", done.File)
	}

	req := httptest.NewRequest("GET", "/f/"+done.File.ID+"/clip.mp4", nil)
	req.Host = "files.example.test"
	rw := httptest.NewRecorder()
	srv.handler().ServeHTTP(rw, req)
	if rw.Code != http.StatusOK || rw.Body.String() != "0123456789abcde" {
		t.Fatalf("files domain serve failed: %d %q", rw.Code, rw.Body.String())
	}
}

func TestCLIFlow(t *testing.T) {
	_, ts := newTestServer(t, nil)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	_, _ = doJSON(t, c, "POST", ts.URL+apiPrefix+"/auth/sign-up", map[string]string{
		"name": "Alice", "email": "alice@example.com", "password": "password123",
	}, "")
	_, raw := doJSON(t, c, "POST", ts.URL+apiPrefix+"/api-keys", map[string]string{"name": "cli"}, "")
	var keyRes struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(raw, &keyRes)

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	sample := filepath.Join(t.TempDir(), "hello.txt")
	_ = os.WriteFile(sample, []byte("hello hoard"), 0o600)
	envMap := map[string]string{"HOARD_CONFIG": cfgPath}
	run := func(stdin string, args ...string) (int, string, string) {
		var out, errB bytes.Buffer
		code := runCLI(args, cliEnv{
			Stdout: &out, Stderr: &errB, Stdin: strings.NewReader(stdin),
			Getenv: func(k string) string { return envMap[k] },
		})
		return code, out.String(), errB.String()
	}
	if code, _, errS := run(keyRes.Key+"\n", "login", "--url", ts.URL); code != 0 {
		t.Fatalf("login failed: %s", errS)
	}
	if code, out, errS := run("", "whoami"); code != 0 || !strings.Contains(out, "alice@example.com") {
		t.Fatalf("whoami failed: %d %q %q", code, out, errS)
	}
	code, urlOut, errS := run("", "upload", sample, "--ttl", "7d")
	if code != 0 || !strings.Contains(urlOut, "/f/") {
		t.Fatalf("upload failed: %d %q %q", code, urlOut, errS)
	}
	if code, listOut, _ := run("", "files"); code != 0 || !strings.Contains(listOut, "hello.txt") {
		t.Fatalf("files list failed: %d %q", code, listOut)
	}
}
