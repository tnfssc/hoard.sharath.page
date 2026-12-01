package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected hash format %q", h)
	}
	if !VerifyPassword(h, "correct horse battery") {
		t.Fatal("valid password rejected")
	}
	if VerifyPassword(h, "correct horse batterY") {
		t.Fatal("wrong password accepted")
	}
	for _, bad := range []string{"", "$argon2id$", "$bcrypt$x$y$z$w", h[:len(h)-4]} {
		if VerifyPassword(bad, "correct horse battery") {
			t.Fatalf("malformed hash %q accepted", bad)
		}
	}
	if _, err := HashPassword("short"); !errors.Is(err, ErrPasswordLength) {
		t.Fatalf("short password: %v", err)
	}
}

func TestTokensAndKeys(t *testing.T) {
	a, b := NewToken(), NewToken()
	if a == b || len(a) != 43 {
		t.Fatalf("bad tokens %q %q", a, b)
	}
	if HashToken(a) == a || len(HashToken(a)) != 64 {
		t.Fatal("hash looks wrong")
	}
	key, display := NewAPIKey()
	if !strings.HasPrefix(key, "hrd_") || !strings.HasPrefix(key, display) || len(display) != 10 {
		t.Fatalf("key %q display %q", key, display)
	}
	got, err := ParseBearer("Bearer " + key)
	if err != nil || got != key {
		t.Fatalf("ParseBearer = %q, %v", got, err)
	}
	for _, h := range []string{"", "Bearer", "Basic " + key, "Bearer zz_" + key, "Bearer hrd_short"} {
		if _, err := ParseBearer(h); err == nil {
			t.Errorf("ParseBearer(%q) accepted", h)
		}
	}
	if !strings.HasPrefix(NewID("usr"), "usr_") || len(NewID("usr")) != 36 {
		t.Fatal("bad id")
	}
}

func TestGuards(t *testing.T) {
	member := &Principal{UserID: "u", OrgID: "o", Role: RoleMember, Via: ViaSession}
	admin := &Principal{UserID: "u", OrgID: "o", Role: RoleAdmin, Via: ViaSession}
	noOrg := &Principal{UserID: "u", Via: ViaSession}
	banned := &Principal{UserID: "u", OrgID: "o", Role: RoleAdmin, Banned: true, PlatformAdmin: true, Via: ViaSession}
	staff := &Principal{UserID: "u", PlatformAdmin: true, Via: ViaSession}
	staffKey := &Principal{UserID: "u", PlatformAdmin: true, Via: ViaAPIKey, OrgID: "o", Role: RoleAdmin}
	// Membership lookup failed: org set but no role → no tenant.
	stale := &Principal{UserID: "u", OrgID: "o", Via: ViaSession}

	check := func(name string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", name, err, want)
		}
	}
	check("nil user", RequireUser(nil), ErrUnauthenticated)
	check("empty user", RequireUser(&Principal{}), ErrUnauthenticated)
	check("banned", RequireUser(banned), ErrBanned)
	check("member ok", RequireUser(member), nil)

	_, err := RequireActiveOrg(noOrg)
	check("no org", err, ErrNoActiveOrg)
	_, err = RequireActiveOrg(stale)
	check("stale membership", err, ErrNoActiveOrg)
	org, err := RequireActiveOrg(member)
	check("member org", err, nil)
	if org != "o" {
		t.Errorf("org = %q", org)
	}

	_, err = RequireOrgAdmin(member)
	check("member not admin", err, ErrOrgAdmin)
	_, err = RequireOrgAdmin(admin)
	check("admin", err, nil)
	_, err = RequireOrgAdmin(banned)
	check("banned admin", err, ErrBanned)

	check("staff", RequirePlatformAdmin(staff), nil)
	check("staff via key", RequirePlatformAdmin(staffKey), ErrPlatformAdmin)
	check("non-staff", RequirePlatformAdmin(admin), ErrPlatformAdmin)
	check("banned staff", RequirePlatformAdmin(banned), ErrBanned)
}

func TestNormalizeRole(t *testing.T) {
	for in, want := range map[string]string{"owner": "admin", "admin": "admin", "member": "member"} {
		if got, ok := NormalizeRole(in); !ok || got != want {
			t.Errorf("NormalizeRole(%q) = %q, %v", in, got, ok)
		}
	}
	if _, ok := NormalizeRole("guest"); ok {
		t.Error("guest accepted")
	}
}
