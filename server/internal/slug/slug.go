// Package slug validates and derives the short names orgs (and later apps)
// use in hostnames. Rules match DNS labels so a slug can become
// <slug>.<base-domain> without translation. The TypeScript copy in
// packages/sdk shares testdata/cases.json with this package.
package slug

import (
	"errors"
	"strings"
)

const (
	MinLen = 3
	MaxLen = 40
)

// reserved slugs collide with control-plane hostnames or paths.
var reserved = map[string]bool{
	"admin": true, "api": true, "app": true, "apps": true, "console": true,
	"hoard": true, "www": true, "static": true, "assets": true, "auth": true,
	"mail": true, "status": true, "system": true, "root": true, "default": true,
}

var (
	ErrLength   = errors.New("slug must be 3 to 40 characters")
	ErrChars    = errors.New("slug may only contain lowercase letters, digits and single hyphens, and must start with a letter")
	ErrReserved = errors.New("slug is reserved")
)

// Validate returns nil when s is a usable slug.
func Validate(s string) error {
	if len(s) < MinLen || len(s) > MaxLen {
		return ErrLength
	}
	if s[0] < 'a' || s[0] > 'z' || s[len(s)-1] == '-' || strings.Contains(s, "--") {
		return ErrChars
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return ErrChars
		}
	}
	if reserved[s] {
		return ErrReserved
	}
	return nil
}

// FromName derives a candidate slug from a display name. The result may still
// fail Validate (too short, reserved); callers then ask for one explicitly.
func FromName(name string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(name) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(c)
		} else {
			dash = true
		}
	}
	s := strings.TrimLeft(b.String(), "0123456789-")
	if len(s) > MaxLen {
		s = s[:MaxLen]
	}
	return strings.TrimRight(s, "-")
}
