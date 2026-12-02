package config

import (
	"fmt"
	"net"
	"strings"
)

// App host schemes (HOSTNAME_SCHEME). Both put an app's label and its org's
// slug in the hostname; they differ in how many DNS levels that takes, which
// decides what certificate covers it.
const (
	// SchemeNested: <label>.<org>.<AppsDomain>. Each org owns its own DNS
	// level, *.<org>.<AppsDomain>, so it needs a certificate per org
	// (Cloudflare Advanced Certificate Manager, on-demand TLS or DNS-01).
	SchemeNested = "nested"
	// SchemeFlat: <label>--<org>.<AppsDomain>. One level, so one wildcard
	// *.<AppsDomain> covers every app (Cloudflare's free Universal SSL when
	// AppsDomain is a zone apex). "--" can't occur inside a label or slug, so
	// the split is unambiguous; a single "-" would not be (todo-acme-labs).
	SchemeFlat = "flat"
)

// flatSep joins label and org in SchemeFlat.
const flatSep = "--"

// maxLabelLen is the DNS limit for one label.
const maxLabelLen = 63

// maxAppsDomain leaves room for "<label>.<org>." in a 253-byte hostname with
// both labels at their longest (slug.MaxLen, 40). The flat scheme needs less.
const maxAppsDomain = 253 - 2*(40+1)

// AppHost is the hostname of app label in the org with slug org. Empty when
// app hosting is off.
func (d DataPlane) AppHost(label, org string) string {
	if d.AppsDomain == "" {
		return ""
	}
	if d.HostScheme == SchemeFlat {
		return label + flatSep + org + "." + d.AppsDomain
	}
	return label + "." + org + "." + d.AppsDomain
}

// ParseAppHost splits an app host (lowercase, no port) into its app label and
// org slug. Names that don't fit the configured scheme are not app hosts:
// AppsDomain itself, deeper names, the other scheme's form and, for nested,
// an org's own <org>.<AppsDomain>.
func (d DataPlane) ParseAppHost(host string) (label, org string, ok bool) {
	if d.AppsDomain == "" {
		return "", "", false
	}
	rest, found := strings.CutSuffix(host, "."+d.AppsDomain)
	if !found || strings.HasPrefix(rest, ".") {
		return "", "", false
	}
	sep := "."
	if d.HostScheme == SchemeFlat {
		if strings.Contains(rest, ".") {
			return "", "", false
		}
		sep = flatSep
	}
	label, org, found = strings.Cut(rest, sep)
	if !found || label == "" || org == "" || strings.Contains(org, ".") || strings.Contains(org, flatSep) {
		return "", "", false
	}
	return label, org, true
}

// ReservedOrg reports whether an org with this slug would own the control
// host or a name above it. Only the nested scheme gives orgs a name of their
// own (<org>.<AppsDomain>); its apps would be shadowed by the control plane
// or sit under it, able to set cookies the control plane receives.
func (d DataPlane) ReservedOrg(org string) bool {
	if d.AppsDomain == "" || d.ControlHost == "" || d.HostScheme == SchemeFlat {
		return false
	}
	return underOrAt(d.ControlHost, org+"."+d.AppsDomain)
}

// AppHostProblem says why app label can't be created in org (a short,
// lowercase phrase for "Label: ..."), or "" when its host is usable: not the
// control host or above it, and, in the flat scheme, short enough for one DNS
// label.
func (d DataPlane) AppHostProblem(label, org string) string {
	if d.AppsDomain == "" {
		return ""
	}
	if d.HostScheme == SchemeFlat {
		if n := len(label) + len(flatSep) + len(org); n > maxLabelLen {
			return fmt.Sprintf("too long: in this organization, labels have at most %d characters", maxLabelLen-len(flatSep)-len(org))
		}
	}
	if d.ControlHost != "" && underOrAt(d.ControlHost, d.AppHost(label, org)) {
		return "that name is reserved"
	}
	return ""
}

// underOrAt reports whether host is name or a subdomain of it.
func underOrAt(host, name string) bool {
	return host == name || strings.HasSuffix(host, "."+name)
}

// AppURL is the public URL of an app, using BASE_URL's scheme and port, e.g.
// http://todo.acme.hoard.localhost:3000/. Empty when app hosting is off.
func (c Config) AppURL(label, org string) string {
	host := c.AppHost(label, org)
	if host == "" {
		return ""
	}
	if p := c.BaseURL.Port(); p != "" {
		host = net.JoinHostPort(host, p)
	}
	return c.BaseURL.Scheme + "://" + host + "/"
}

// validAppsDomain checks DNS label syntax and length.
func validAppsDomain(d string) bool {
	if len(d) > maxAppsDomain || !strings.Contains(d, ".") && d != "localhost" {
		return false
	}
	for _, l := range strings.Split(d, ".") {
		if l == "" || len(l) > maxLabelLen || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range l {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
