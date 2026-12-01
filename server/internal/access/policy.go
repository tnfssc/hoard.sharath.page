package access

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/mail"
	"strings"
)

// Policy modes.
const (
	ModePublic    = "public"    // anyone, no sign-in
	ModeOrg       = "org"       // members of the app's org
	ModeAllowlist = "allowlist" // listed emails / @domains, optionally plus org members
)

// MaxAllowlist bounds the emails list of one policy.
const MaxAllowlist = 500

// Policy is an app's (or an org's default) access policy as stored:
//
//	{"mode":"public"}
//	{"mode":"org"}
//	{"mode":"allowlist","emails":["ana@example.com","@example.org"],"orgMembers":true}
//
// An "@domain" entry matches addresses at exactly that domain (not its
// subdomains).
type Policy struct {
	Mode       string   `json:"mode"`
	Emails     []string `json:"emails,omitempty"`
	OrgMembers bool     `json:"orgMembers,omitempty"`
}

// PublicPolicy is the default for apps and orgs without one.
var PublicPolicy = json.RawMessage(`{"mode":"public"}`)

// PolicyError is a validation failure with a user-safe message.
type PolicyError struct{ Msg string }

func (e *PolicyError) Error() string { return e.Msg }

func policyErr(format string, args ...any) error {
	return &PolicyError{Msg: fmt.Sprintf(format, args...)}
}

// ParsePolicy validates and normalizes a policy: emails lowercased, trimmed,
// de-duplicated; fields that don't apply to the mode dropped. Unknown fields
// are rejected so typos fail loudly.
func ParsePolicy(raw []byte) (Policy, error) {
	var p Policy
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Policy{}, policyErr(`Access policy must be JSON like {"mode":"org"}: %s.`, err.Error())
	}
	switch p.Mode {
	case ModePublic, ModeOrg:
		if len(p.Emails) > 0 || p.OrgMembers {
			return Policy{}, policyErr(`"emails" and "orgMembers" only apply to mode "allowlist".`)
		}
		return Policy{Mode: p.Mode}, nil
	case ModeAllowlist:
	case "":
		return Policy{}, policyErr(`Access policy needs a "mode": "public", "org" or "allowlist".`)
	default:
		return Policy{}, policyErr(`Unknown access mode %q: use "public", "org" or "allowlist".`, p.Mode)
	}
	if len(p.Emails) > MaxAllowlist {
		return Policy{}, policyErr("An allowlist holds at most %d entries.", MaxAllowlist)
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range p.Emails {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" || seen[e] {
			continue
		}
		if err := validEntry(e); err != nil {
			return Policy{}, err
		}
		seen[e] = true
		out = append(out, e)
	}
	if len(out) == 0 && !p.OrgMembers {
		return Policy{}, policyErr(`An allowlist needs at least one email or @domain, or "orgMembers": true.`)
	}
	return Policy{Mode: ModeAllowlist, Emails: out, OrgMembers: p.OrgMembers}, nil
}

func validEntry(e string) error {
	if dom, ok := strings.CutPrefix(e, "@"); ok {
		if !validDomain(dom) {
			return policyErr("%q is not a valid @domain entry.", e)
		}
		return nil
	}
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || len(e) > 254 {
		return policyErr("%q is not a valid email address.", e)
	}
	return nil
}

func validDomain(d string) bool {
	if len(d) == 0 || len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// NormalizePolicy validates raw and returns its canonical JSON.
func NormalizePolicy(raw []byte) (json.RawMessage, error) {
	p, err := ParsePolicy(raw)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(p)
	return b, nil
}

// PolicyOf decodes a stored policy. Anything unreadable fails closed to
// "org" so a corrupt row never opens an app to the world.
func PolicyOf(raw json.RawMessage) Policy {
	if len(raw) == 0 {
		return Policy{Mode: ModePublic}
	}
	p, err := ParsePolicy(raw)
	if err != nil {
		return Policy{Mode: ModeOrg}
	}
	return p
}

// Public reports whether the policy lets anyone in without signing in.
func (p Policy) Public() bool { return p.Mode == ModePublic }

// Identity is what a policy decides on.
type Identity struct {
	UserID string
	Email  string
	// OrgRole is the user's role in the app's org; empty when not a member.
	OrgRole string
}

// Allows reports whether id may use an app with this policy.
func (p Policy) Allows(id Identity) bool {
	switch p.Mode {
	case ModePublic:
		return true
	case ModeOrg:
		return id.OrgRole != ""
	case ModeAllowlist:
		if p.OrgMembers && id.OrgRole != "" {
			return true
		}
		email := strings.ToLower(id.Email)
		_, domain, _ := strings.Cut(email, "@")
		for _, e := range p.Emails {
			if e == email || (strings.HasPrefix(e, "@") && e[1:] == domain) {
				return true
			}
		}
	}
	return false
}
