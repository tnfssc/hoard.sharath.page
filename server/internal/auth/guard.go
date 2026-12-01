package auth

import "errors"

// Roles inside an org. "owner" from other systems maps to admin.
const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// NormalizeRole maps external role names onto hoard's two roles.
func NormalizeRole(r string) (string, bool) {
	switch r {
	case RoleAdmin, "owner":
		return RoleAdmin, true
	case RoleMember:
		return RoleMember, true
	}
	return "", false
}

// Via says how a request authenticated.
type Via string

const (
	ViaSession Via = "session"
	ViaAPIKey  Via = "api_key"
)

// Principal is the resolved caller. The API middleware builds it from the
// session cookie or an API key; handlers only ever read tenant from here.
type Principal struct {
	UserID        string
	Email         string
	Name          string
	PlatformAdmin bool
	Banned        bool
	Via           Via
	SessionID     string
	APIKeyID      string
	// OrgID and Role are the active org and the caller's current role in it,
	// re-checked against members on every request. Empty when none.
	OrgID string
	Role  string
}

var (
	ErrUnauthenticated = errors.New("sign in required")
	ErrBanned          = errors.New("account is suspended")
	ErrNoActiveOrg     = errors.New("no active organization")
	ErrOrgAdmin        = errors.New("organization admin role required")
	ErrPlatformAdmin   = errors.New("platform admin required")
)

// RequireUser passes any signed-in, non-banned caller.
func RequireUser(p *Principal) error {
	if p == nil || p.UserID == "" {
		return ErrUnauthenticated
	}
	if p.Banned {
		return ErrBanned
	}
	return nil
}

// RequireActiveOrg passes callers with a verified membership in their active
// org and returns that org id.
func RequireActiveOrg(p *Principal) (string, error) {
	if err := RequireUser(p); err != nil {
		return "", err
	}
	if p.OrgID == "" || p.Role == "" {
		return "", ErrNoActiveOrg
	}
	return p.OrgID, nil
}

// RequireOrgAdmin passes admins of the active org.
func RequireOrgAdmin(p *Principal) (string, error) {
	org, err := RequireActiveOrg(p)
	if err != nil {
		return "", err
	}
	if p.Role != RoleAdmin {
		return "", ErrOrgAdmin
	}
	return org, nil
}

// RequirePlatformAdmin passes platform admins on a browser session only:
// API keys are org-scoped and never carry platform powers.
func RequirePlatformAdmin(p *Principal) error {
	if err := RequireUser(p); err != nil {
		return err
	}
	if !p.PlatformAdmin || p.Via != ViaSession {
		return ErrPlatformAdmin
	}
	return nil
}
