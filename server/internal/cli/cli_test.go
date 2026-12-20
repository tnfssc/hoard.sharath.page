package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/files"
	"hoard.sharath.page/server/internal/store"
)

func TestParseArgs(t *testing.T) {
	spec := flagSpec{"ttl": true, "yes": false, "name": true}
	cases := []struct {
		args  []string
		flags map[string]string
		pos   []string
		err   string
	}{
		{[]string{"clip.mp4", "--ttl", "7d", "--yes"}, map[string]string{"ttl": "7d", "yes": "true"}, []string{"clip.mp4"}, ""},
		{[]string{"--ttl=never", "clip.mp4"}, map[string]string{"ttl": "never"}, []string{"clip.mp4"}, ""},
		{[]string{"-yes", "clip.mp4", "--", "--ttl"}, map[string]string{"yes": "true"}, []string{"clip.mp4", "--ttl"}, ""},
		{[]string{"--ttl"}, nil, nil, "needs a value"},
		{[]string{"--yes=1"}, nil, nil, "takes no value"},
		{[]string{"--nope"}, nil, nil, "unknown flag"},
	}
	for _, c := range cases {
		f, pos, err := parseArgs(c.args, spec)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%v: err = %v, want %q", c.args, err, c.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(f, c.flags) || !reflect.DeepEqual(pos, c.pos) {
			t.Errorf("%v: got %v %v %v", c.args, f, pos, err)
		}
	}
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"hoard.example.com":                       "https://hoard.example.com",
		"http://localhost:3000/":                  "http://localhost:3000",
		"https://h.example.com/_hoard/api/v1/":    "https://h.example.com",
		"  http://127.0.0.1:8080/_hoard/api/v1  ": "http://127.0.0.1:8080",
	} {
		if got, err := normalizeURL(in); err != nil || got != want {
			t.Errorf("normalizeURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := normalizeURL("ftp://x"); err == nil {
		t.Error("ftp URL accepted")
	}
}

func TestCLILoginUploadListDelete(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	conn, err := db.Open(ctx, db.DriverSQLite, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	cfg, err := config.Load(func(k string) string {
		return map[string]string{"DATA_DIR": dir, "BASE_URL": "http://localhost:3999"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(conn)
	core := api.New(cfg, st)
	fsvc, err := files.NewService(st, filepath.Join(dir, "files"), cfg.Files, cfg.QuotaDefaults, cfg.FileURL)
	if err != nil {
		t.Fatal(err)
	}
	core.Mount(files.NewAPI(fsvc).Routes()...)
	srv := httptest.NewServer(core.Handler())
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}
	post := func(path, body string) []byte {
		req, _ := http.NewRequest("POST", srv.URL+api.Prefix+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Hoard-CSRF", "1")
		res, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b bytes.Buffer
		_, _ = b.ReadFrom(res.Body)
		if res.StatusCode >= 300 {
			t.Fatalf("POST %s: %d %s", path, res.StatusCode, b.String())
		}
		return b.Bytes()
	}
	post("/auth/sign-up", `{"name":"Alice","email":"alice@example.com","password":"correct horse battery"}`)
	post("/orgs", `{"name":"Personal","slug":"personal"}`)
	var keyRes struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(post("/org/api-keys", `{"name":"cli"}`), &keyRes)

	cfgFile := filepath.Join(dir, "cli.json")
	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := Main(args, Env{
			Stdout: &out, Stderr: &errBuf, HTTP: srv.Client(), Version: "test",
			Getenv: func(k string) string {
				if k == "HOARD_CONFIG" {
					return cfgFile
				}
				return ""
			},
		})
		return code, out.String(), errBuf.String()
	}

	if code, _, errOut := run("login", "--url", srv.URL, "--token", keyRes.Key); code != ExitOK {
		t.Fatalf("login failed (%d): %s", code, errOut)
	}
	if code, out, errOut := run("whoami"); code != ExitOK || !strings.Contains(out, "alice@example.com") {
		t.Fatalf("whoami (%d): %q %q", code, out, errOut)
	}

	sample := filepath.Join(dir, "hello.txt")
	_ = os.WriteFile(sample, []byte("hello hoard"), 0o600)
	code, out, errOut := run("upload", sample, "--ttl", "never", "--json")
	if code != ExitOK {
		t.Fatalf("upload (%d): %q %q", code, out, errOut)
	}
	var uploaded cliFile
	if err := json.Unmarshal([]byte(out), &uploaded); err != nil || uploaded.ID == "" || uploaded.Filename != "hello.txt" {
		t.Fatalf("unexpected upload json: %q %v", out, err)
	}

	if code, listOut, _ := run("files", "list"); code != ExitOK || !strings.Contains(listOut, uploaded.ID) {
		t.Fatalf("files list (%d): %q", code, listOut)
	}
	if code, _, errOut := run("files", "delete", uploaded.ID); code != ExitOK {
		t.Fatalf("files delete (%d): %s", code, errOut)
	}
	if code, _, errOut := run("logout"); code != ExitOK {
		t.Fatalf("logout (%d): %s", code, errOut)
	}
}
