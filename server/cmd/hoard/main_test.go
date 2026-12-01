package main

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/db"
)

// run must shut down cleanly on both drivers (an open sync stream must not
// hold it up) and keep what was written before the shutdown.
func TestRunShutdownKeepsWrites(t *testing.T) {
	for _, driver := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(driver, func(t *testing.T) {
			env := map[string]string{
				"DATA_DIR": t.TempDir(), "ADDR": "127.0.0.1:0", "DB_DRIVER": driver,
				"BASE_URL": "http://localhost:3000", "APPS_DOMAIN": "hoard.localhost",
			}
			signUp := `{"name":"E","email":"e@example.com","password":"correct horse battery"}`
			signIn := `{"email":"e@example.com","password":"correct horse battery"}`
			start(t, env, func(base string) {
				c := client()
				// An unused pooled connection would hold Shutdown for 5s (StateNew).
				defer c.CloseIdleConnections()
				if code := post(t, c, base+"/_hoard/api/v1/auth/sign-up", signUp); code != http.StatusCreated {
					t.Fatalf("sign-up: %d", code)
				}
				// A live stream the shutdown has to end.
				res, err := c.Get(base + "/_hoard/api/v1/sync/my_orgs?offset=0&live=1")
				if err != nil {
					t.Fatal(err)
				}
				if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
					t.Fatalf("stream: %s %s", res.Status, res.Header.Get("Content-Type"))
				}
				t.Cleanup(func() { res.Body.Close() })
			})
			start(t, env, func(base string) {
				c := client()
				defer c.CloseIdleConnections()
				if code := post(t, c, base+"/_hoard/api/v1/auth/sign-in", signIn); code != http.StatusOK {
					t.Fatalf("sign-in after restart: %d (write lost?)", code)
				}
			})
		})
	}
}

// start runs hoard, calls use with its base URL, cancels it and requires a
// clean, prompt shutdown.
func start(t *testing.T, env map[string]string, use func(base string)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- run(ctx, func(k string) string { return env[k] }, func(a string) { addr <- a }) }()
	select {
	case a := <-addr:
		use("http://" + a)
	case err := <-done:
		t.Fatalf("run: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown took over 5s")
	}
}

func client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func post(t *testing.T, c *http.Client, url, body string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hoard-CSRF", "1")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}
