package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/mail/mailtest"
	"hoard.sharath.page/server/internal/store"
)

var tokenInLink = regexp.MustCompile(`#token=([A-Za-z0-9_-]+)`)

// bothDrivers runs fn on each DB driver: SQL must stay portable.
func bothDrivers(t *testing.T, fn func(t *testing.T, driver string)) {
	for _, d := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(d, func(t *testing.T) { fn(t, d) })
	}
}

// mailEnv is a server with a clock the test controls. Outbound mail goes to
// the fake SMTP relay at smtpAddr, or mail is disabled when smtpAddr is "".
type mailEnv struct {
	s     *Server
	srv   *httptest.Server
	clock *atomic.Int64
}

func newMailEnv(t *testing.T, driver, smtpAddr string, configure func(*Server)) *mailEnv {
	t.Helper()
	dir := t.TempDir()
	conn, err := db.Open(context.Background(), driver, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	env := map[string]string{"BASE_URL": "http://hoard.test"}
	if smtpAddr != "" {
		env["SMTP_URL"] = "smtp://" + smtpAddr
		env["MAIL_FROM"] = "Hoard <no-reply@hoard.test>"
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, store.New(conn))
	s.limiter = newLimiter(1000, time.Minute)
	s.resetLimiter = newLimiter(1000, time.Hour)
	clock := &atomic.Int64{}
	clock.Store(time.Now().UnixMilli())
	s.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	if configure != nil {
		configure(s)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &mailEnv{s: s, srv: srv, clock: clock}
}

func (e *mailEnv) advance(d time.Duration) { e.clock.Add(d.Milliseconds()) }

func tokenFrom(t *testing.T, body string) string {
	t.Helper()
	m := tokenInLink.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no reset link in mail:\n%s", body)
	}
	return m[1]
}

func userID(t *testing.T, c *client) string {
	t.Helper()
	return str(c.must(200, "GET", "/me", nil), "user", "id")
}

func signUpTwo(t *testing.T, env *mailEnv) (alice, bob *client) {
	t.Helper()
	alice = newClient(t, env.srv)
	bob = newClient(t, env.srv)
	alice.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Alice", "email": "alice@x.io", "password": "password1"})
	bob.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Bob", "email": "bob@x.io", "password": "password2"})
	return alice, bob
}

func TestPasswordResetFlow(t *testing.T) { bothDrivers(t, passwordResetFlow) }

func passwordResetFlow(t *testing.T, driver string) {
	fake := mailtest.Start(t, false)
	var revoked []string
	env := newMailEnv(t, driver, fake.Addr, func(s *Server) {
		s.OnRevokeUser(func(_ context.Context, _ store.Tx, userID string) error {
			revoked = append(revoked, userID)
			return nil
		})
	})
	_, bob := signUpTwo(t, env)
	anon := newClient(t, env.srv)
	bobID := userID(t, bob)

	if cfg := anon.must(200, "GET", "/config", nil); cfg["mailEnabled"] != true {
		t.Fatalf("config: %v", cfg)
	}

	// Unknown and known addresses get the same answer. Only the known one is mailed.
	unknown := anon.must(200, "POST", "/auth/password/forgot", map[string]string{"email": "nobody@x.io"})
	known := anon.must(200, "POST", "/auth/password/forgot", map[string]string{"email": "Bob@X.io"})
	if fmt.Sprint(unknown) != fmt.Sprint(known) {
		t.Fatalf("enumeration: %v vs %v", unknown, known)
	}
	msg := fake.Next(t)
	if len(msg.To) != 1 || msg.To[0] != "bob@x.io" {
		t.Fatalf("first mail went to %v; unknown address must not be mailed", msg.To)
	}
	token := tokenFrom(t, msg.Data)

	bob.must(200, "GET", "/me", nil) // signed in before the reset
	if out := anon.must(200, "POST", "/auth/password/reset", map[string]string{"token": token, "password": "newpassword3"}); out["ok"] != true {
		t.Fatalf("reset: %v", out)
	}
	if out := bob.must(200, "GET", "/me", nil); out["user"] != nil {
		t.Fatalf("old session survived reset: %v", out)
	}
	if len(revoked) != 1 || revoked[0] != bobID {
		t.Fatalf("revoke hook: %v, want [%s]", revoked, bobID)
	}
	anon.must(401, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "password2"})
	anon.must(200, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "newpassword3"})

	// Single use.
	if out := anon.must(410, "POST", "/auth/password/reset", map[string]string{"token": token, "password": "another-pass"}); errCode(out) != "reset_invalid" {
		t.Fatalf("reuse: %v", out)
	}

	// A weak password is refused without spending the link.
	anon.must(200, "POST", "/auth/password/forgot", map[string]string{"email": "bob@x.io"})
	second := tokenFrom(t, fake.Next(t).Data)
	if out := anon.must(400, "POST", "/auth/password/reset", map[string]string{"token": second, "password": "short"}); errCode(out) != "invalid" {
		t.Fatalf("short password: %v", out)
	}
	// Asking again retires the older link.
	anon.must(200, "POST", "/auth/password/forgot", map[string]string{"email": "bob@x.io"})
	third := tokenFrom(t, fake.Next(t).Data)
	if out := anon.must(410, "POST", "/auth/password/reset", map[string]string{"token": second, "password": "another-pass"}); errCode(out) != "reset_invalid" {
		t.Fatalf("superseded token: %v", out)
	}
	anon.must(200, "POST", "/auth/password/reset", map[string]string{"token": third, "password": "thirdpassword"})

	// Expiry: 30 minutes.
	anon.must(200, "POST", "/auth/password/forgot", map[string]string{"email": "bob@x.io"})
	expired := tokenFrom(t, fake.Next(t).Data)
	env.advance(30*time.Minute + time.Second)
	if out := anon.must(410, "POST", "/auth/password/reset", map[string]string{"token": expired, "password": "another-pass"}); errCode(out) != "reset_invalid" {
		t.Fatalf("expired: %v", out)
	}

	// Tokens are stored hashed and never reach the sync change log.
	var n int64
	if err := env.s.st.DB().QueryRow(`SELECT count(*) FROM password_resets WHERE token_hash = ?`, auth.HashToken(third)).Scan(&n); err != nil || n != 1 {
		t.Fatalf("hashed token row: n=%d err=%v", n, err)
	}
	if err := env.s.st.DB().QueryRow(`SELECT count(*) FROM password_resets WHERE token_hash = ?`, third).Scan(&n); err != nil || n != 0 {
		t.Fatalf("raw token stored: n=%d err=%v", n, err)
	}
	for _, tok := range []string{third, expired} {
		if err := env.s.st.DB().QueryRow(`SELECT count(*) FROM changes WHERE row_json LIKE '%' || ? || '%'`, tok).Scan(&n); err != nil || n != 0 {
			t.Fatalf("token in change log: n=%d err=%v", n, err)
		}
	}
}

func TestForgotPasswordIsQuietWhenBanned(t *testing.T) { bothDrivers(t, forgotQuietWhenBanned) }

func forgotQuietWhenBanned(t *testing.T, driver string) {
	fake := mailtest.Start(t, false)
	env := newMailEnv(t, driver, fake.Addr, nil)
	alice, bob := signUpTwo(t, env)
	anon := newClient(t, env.srv)
	alice.must(200, "PATCH", "/admin/users/"+userID(t, bob), map[string]any{"banned": true, "banReason": "spam"})

	anon.must(200, "POST", "/auth/password/forgot", map[string]string{"email": "bob@x.io"})
	if !fake.Quiet(300 * time.Millisecond) {
		t.Fatal("banned account was mailed a reset link")
	}
}

func TestForgotPasswordRateLimited(t *testing.T) { bothDrivers(t, forgotRateLimited) }

func forgotRateLimited(t *testing.T, driver string) {
	fake := mailtest.Start(t, false)
	env := newMailEnv(t, driver, fake.Addr, func(s *Server) { s.resetLimiter = newLimiter(1, time.Hour) })
	_, _ = signUpTwo(t, env)
	anon := newClient(t, env.srv)

	anon.must(200, "POST", "/auth/password/forgot", map[string]string{"email": "bob@x.io"})
	fake.Next(t)
	// Over the limit: still 200, nothing sent.
	anon.must(200, "POST", "/auth/password/forgot", map[string]string{"email": "bob@x.io"})
	if !fake.Quiet(300 * time.Millisecond) {
		t.Fatal("second request inside the limit window was mailed")
	}
}

func TestMailDisabledAdminLink(t *testing.T) { bothDrivers(t, mailDisabledAdminLink) }

func mailDisabledAdminLink(t *testing.T, driver string) {
	env := newMailEnv(t, driver, "", nil)
	alice, bob := signUpTwo(t, env)
	anon := newClient(t, env.srv)
	bobID := userID(t, bob)

	if cfg := anon.must(200, "GET", "/config", nil); cfg["mailEnabled"] != false {
		t.Fatalf("config: %v", cfg)
	}
	// No mail: the public route refuses, and nothing can be emailed.
	if out := anon.must(404, "POST", "/auth/password/forgot", map[string]string{"email": "bob@x.io"}); errCode(out) != "mail_disabled" {
		t.Fatalf("forgot without mail: %v", out)
	}
	if out := alice.must(404, "POST", "/admin/users/"+bobID+"/password-reset", map[string]string{"deliver": "email"}); errCode(out) != "mail_disabled" {
		t.Fatalf("email without mail: %v", out)
	}
	// Members can't issue resets.
	bob.must(403, "POST", "/admin/users/"+bobID+"/password-reset", nil)

	out := alice.must(200, "POST", "/admin/users/"+bobID+"/password-reset", nil)
	if out["emailed"] != false || out["url"] == nil {
		t.Fatalf("link issue: %v", out)
	}
	token := tokenFrom(t, str(out, "url"))
	anon.must(200, "POST", "/auth/password/reset", map[string]string{"token": token, "password": "handedover1"})
	anon.must(200, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "handedover1"})
}

func TestAdminEmailsResetAndBannedAreRefused(t *testing.T) { bothDrivers(t, adminEmailsReset) }

func adminEmailsReset(t *testing.T, driver string) {
	fake := mailtest.Start(t, false)
	env := newMailEnv(t, driver, fake.Addr, nil)
	alice, bob := signUpTwo(t, env)
	anon := newClient(t, env.srv)
	bobID := userID(t, bob)

	out := alice.must(200, "POST", "/admin/users/"+bobID+"/password-reset", nil)
	if out["emailed"] != true || out["url"] != nil {
		t.Fatalf("email issue: %v (url must not be returned when emailed)", out)
	}
	msg := fake.Next(t)
	if len(msg.To) != 1 || msg.To[0] != "bob@x.io" {
		t.Fatalf("to: %v", msg.To)
	}
	anon.must(200, "POST", "/auth/password/reset", map[string]string{"token": tokenFrom(t, msg.Data), "password": "adminsent1"})

	alice.must(200, "PATCH", "/admin/users/"+bobID, map[string]any{"banned": true, "banReason": "x"})
	alice.must(403, "POST", "/admin/users/"+bobID+"/password-reset", nil)
}

func TestInviteEmail(t *testing.T) { bothDrivers(t, inviteEmail) }

func inviteEmail(t *testing.T, driver string) {
	fake := mailtest.Start(t, false)
	env := newMailEnv(t, driver, fake.Addr, nil)
	alice := newClient(t, env.srv)
	alice.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Alice", "email": "alice@x.io", "password": "password1"})
	alice.must(201, "POST", "/orgs", map[string]string{"name": "Acme Labs"})

	out := alice.must(201, "POST", "/org/invitations", map[string]string{"email": "carol@x.io"})
	if out["emailed"] != true {
		t.Fatalf("invite emailed: %v", out)
	}
	link := str(out, "invitation", "url")
	msg := fake.Next(t)
	if len(msg.To) != 1 || msg.To[0] != "carol@x.io" {
		t.Fatalf("to: %v", msg.To)
	}
	if !strings.Contains(msg.Data, link) {
		t.Fatalf("mail lacks invite link %q:\n%s", link, msg.Data)
	}
}

func TestInviteWithoutMail(t *testing.T) { bothDrivers(t, inviteWithoutMail) }

func inviteWithoutMail(t *testing.T, driver string) {
	env := newMailEnv(t, driver, "", nil)
	alice := newClient(t, env.srv)
	alice.must(201, "POST", "/auth/sign-up", map[string]string{"name": "Alice", "email": "alice@x.io", "password": "password1"})
	alice.must(201, "POST", "/orgs", map[string]string{"name": "Acme Labs"})
	out := alice.must(201, "POST", "/org/invitations", map[string]string{"email": "carol@x.io"})
	if out["emailed"] != false || str(out, "invitation", "url") == "" {
		t.Fatalf("invite without mail: %v", out)
	}
}
