// Package slug validates and derives the short names orgs and apps use in
// hostnames (<app-label>.<org-slug>.<APPS_DOMAIN>, or <app-label>--<org-slug>
// with the flat scheme). Rules match DNS labels
// (well under the 63-character limit) so both become hostname labels without
// translation. The TypeScript copy in packages/sdk shares testdata/cases.json
// with this package.
package slug

import (
	"errors"
	"strings"
)

const (
	MinLen = 3
	MaxLen = 40
)

// reserved org slugs collide with control-plane hostnames or paths, or would
// give an org a misleading name directly under APPS_DOMAIN.
var reserved = map[string]bool{
	"admin": true, "api": true, "app": true, "apps": true, "console": true,
	"hoard": true, "www": true, "static": true, "assets": true, "auth": true,
	"mail": true, "status": true, "system": true, "root": true, "default": true,
}

var (
	ErrLength   = errors.New("use 3 to 40 characters")
	ErrChars    = errors.New("use only lowercase letters, digits and single hyphens, starting with a letter")
	ErrReserved = errors.New("that name is reserved")
)

// Validate returns nil when s is a usable org slug: a valid label that is not
// reserved. With nested hosts, org slugs are DNS labels directly under
// APPS_DOMAIN.
func Validate(s string) error {
	if err := ValidateLabel(s); err != nil {
		return err
	}
	if reserved[s] {
		return ErrReserved
	}
	return nil
}

// ValidateLabel returns nil when s is a usable app label. App labels sit
// next to their org's slug (<label>.<org> or <label>--<org>), so they can't collide
// with control-plane names and skip the reserved list.
func ValidateLabel(s string) error {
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
