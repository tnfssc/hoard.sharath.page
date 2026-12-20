package api

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

var tokenInLink = regexp.MustCompile(`#token=([A-Za-z0-9_-]+)`)

func TestAdminPasswordResetFlow(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.Open(context.Background(), "file:"+filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	cfg, err := config.Load(func(k string) string {
		if k == "BASE_URL" {
			return "http://hoard.test"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, store.New(conn))
	s.limiter = newLimiter(1000, time.Minute)
	clock := &atomic.Int64{}
	clock.Store(time.Now().UnixMilli())
	s.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	alice := newClient(t, srv)
	bob := newClient(t, srv)
	anon := newClient(t, srv)
	alice.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Alice", "email": "alice@x.io", "password": "password1"})
	bob.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Bob", "email": "bob@x.io", "password": "password2"})
	bobID := str(bob.must(200, "GET", "/me", nil), "user", "id")

	// Non-admin cannot issue reset links.
	bob.must(403, "POST", "/admin/users/"+bobID+"/password-reset", nil)

	res := alice.must(200, "POST", "/admin/users/"+bobID+"/password-reset", nil)
	link := str(res, "url")
	if !strings.HasPrefix(link, "http://hoard.test/reset-password#token=") {
		t.Fatalf("unexpected reset link: %q", link)
	}
	tok := tokenInLink.FindStringSubmatch(link)[1]

	// Weak password refused without burning the token.
	anon.must(400, "POST", "/auth/password/reset", map[string]string{"token": tok, "password": "short"})

	// Valid reset consumes token and signs Bob out everywhere.
	anon.must(200, "POST", "/auth/password/reset", map[string]string{"token": tok, "password": "newpassword3"})
	if out := bob.must(200, "GET", "/me", nil); out["user"] != nil {
		t.Fatalf("old session survived reset: %v", out)
	}
	anon.must(401, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "password2"})
	anon.must(200, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "newpassword3"})

	// Single-use: reusing fails with 410 reset_invalid.
	if out := anon.must(410, "POST", "/auth/password/reset", map[string]string{"token": tok, "password": "another-pass"}); errCode(out) != "reset_invalid" {
		t.Fatalf("reuse: %v", out)
	}

	// Expiry after 30 minutes.
	res2 := alice.must(200, "POST", "/admin/users/"+bobID+"/password-reset", nil)
	tok2 := tokenInLink.FindStringSubmatch(str(res2, "url"))[1]
	clock.Add((30*time.Minute + time.Second).Milliseconds())
	if out := anon.must(410, "POST", "/auth/password/reset", map[string]string{"token": tok2, "password": "another-pass"}); errCode(out) != "reset_invalid" {
		t.Fatalf("expired: %v", out)
	}

	// Banned users cannot receive reset links.
	alice.must(200, "PATCH", "/admin/users/"+bobID, map[string]any{"banned": true})
	alice.must(403, "POST", "/admin/users/"+bobID+"/password-reset", nil)
}
