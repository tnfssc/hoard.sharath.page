package config

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// DataPlane configures tenant app hosting: host routing, the function
// runtime and per-invocation limits that are platform-wide (CPU per request is
// an org quota, see quota.Limits).
type DataPlane struct {
	// AppsDomain is the parent of every org's app hosts: app "todo" of org
	// "acme" is served at todo.acme.<AppsDomain>. Empty disables app hosting.
	AppsDomain string
	// ControlHost is the hostname (no port) of the control plane: console,
	// admin and the core API. Requests for other non-app hosts get 404.
	ControlHost string
	// EdgeRuntimeBin overrides the embedded edge-runtime binary.
	EdgeRuntimeBin string
	// FnMemoryMB caps a function isolate's heap.
	FnMemoryMB int64
	// FnWallTimeout bounds one function invocation end to end.
	FnWallTimeout time.Duration
	// FnSandboxRequired refuses to run functions when the Landlock network
	// sandbox can't be applied (FN_SANDBOX=required, the default). With
	// FN_SANDBOX=optional they run without it and a warning is logged.
	FnSandboxRequired bool
	// TrustedProxies are peers (cloudflared, a reverse proxy) whose
	// X-Forwarded-Proto and CF-Connecting-IP / X-Forwarded-For are believed.
	// Empty: forwarded headers are ignored.
	TrustedProxies []netip.Prefix
}

// TrustedPeer reports whether remoteAddr (ip:port) is a trusted proxy.
func (d DataPlane) TrustedPeer(remoteAddr string) bool {
	if len(d.TrustedProxies) == 0 {
		return false
	}
	ap, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := ap.Addr().Unmap()
	for _, p := range d.TrustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func parseProxies(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(raw, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if p, err := netip.ParsePrefix(f); err == nil {
			out = append(out, p.Masked())
			continue
		}
		ip, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES must be comma-separated IPs or CIDRs, got %q", f)
		}
		ip = ip.Unmap()
		out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
	}
	return out, nil
}

// AppHost is the hostname of app label in the org with slug org:
// <label>.<org>.<AppsDomain>. Empty when app hosting is off.
func (d DataPlane) AppHost(label, org string) string {
	if d.AppsDomain == "" {
		return ""
	}
	return label + "." + org + "." + d.AppsDomain
}

// ParseAppHost splits an app host (lowercase, no port) into its app label and
// org slug. Any other name is not an app host: AppsDomain itself, an org's
// own name (<org>.<AppsDomain>) and anything deeper than an app.
func (d DataPlane) ParseAppHost(host string) (label, org string, ok bool) {
	if d.AppsDomain == "" {
		return "", "", false
	}
	rest, found := strings.CutSuffix(host, "."+d.AppsDomain)
	if !found {
		return "", "", false
	}
	label, org, found = strings.Cut(rest, ".")
	if !found || label == "" || org == "" || strings.Contains(org, ".") {
		return "", "", false
	}
	return label, org, true
}

// ReservedOrg reports whether an org with this slug would own the control
// host or a name above it (<org>.<AppsDomain> is the control host or one of
// its parents). Its apps would then be shadowed by the control plane or sit
// next to it under the org's name, able to set cookies the control plane
// receives.
func (d DataPlane) ReservedOrg(org string) bool {
	if d.AppsDomain == "" || d.ControlHost == "" {
		return false
	}
	h := org + "." + d.AppsDomain
	return d.ControlHost == h || strings.HasSuffix(d.ControlHost, "."+h)
}

// ReservedApp reports whether an app host would be the control host.
func (d DataPlane) ReservedApp(label, org string) bool {
	return d.AppsDomain != "" && d.AppHost(label, org) == d.ControlHost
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

// maxAppsDomain leaves room for "<label>.<org>." in a 253-byte hostname with
// both labels at their longest (slug.MaxLen, 40).
const maxAppsDomain = 253 - 2*(40+1)

// validAppsDomain checks DNS label syntax and length.
func validAppsDomain(d string) bool {
	if len(d) > maxAppsDomain || !strings.Contains(d, ".") && d != "localhost" {
		return false
	}
	for _, l := range strings.Split(d, ".") {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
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

func loadDataPlane(get func(key, def string) string, cfg *Config) []error {
	var errs []error
	host := strings.ToLower(cfg.BaseURL.Hostname())
	defApps := ""
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || isLoopbackIP(host) {
		defApps = "hoard.localhost"
	}
	d := DataPlane{
		AppsDomain:     strings.Trim(strings.ToLower(get("APPS_DOMAIN", defApps)), "."),
		ControlHost:    strings.TrimSuffix(strings.ToLower(get("CONTROL_HOST", host)), "."),
		EdgeRuntimeBin: get("EDGE_RUNTIME_BIN", ""),
	}
	if d.AppsDomain != "" && !validAppsDomain(d.AppsDomain) {
		errs = append(errs, fmt.Errorf("APPS_DOMAIN must be a domain like apps.example.com, at most %d characters, got %q", maxAppsDomain, d.AppsDomain))
	}
	if strings.ContainsAny(d.ControlHost, ":/ ") {
		errs = append(errs, fmt.Errorf("CONTROL_HOST must be a hostname without port, got %q", d.ControlHost))
	}
	mem, err := strconv.ParseInt(get("FN_MEMORY_MB", "128"), 10, 64)
	if err != nil || mem < 16 || mem > 4096 {
		errs = append(errs, fmt.Errorf("FN_MEMORY_MB must be 16..4096"))
		mem = 128
	}
	d.FnMemoryMB = mem
	wall, err := time.ParseDuration(get("FN_WALL_TIMEOUT", "30s"))
	if err != nil || wall < time.Second || wall > 15*time.Minute {
		errs = append(errs, fmt.Errorf("FN_WALL_TIMEOUT must be a Go duration between 1s and 15m"))
		wall = 30 * time.Second
	}
	d.FnWallTimeout = wall
	switch sb := strings.ToLower(get("FN_SANDBOX", "required")); sb {
	case "required", "optional":
		d.FnSandboxRequired = sb == "required"
	default:
		errs = append(errs, fmt.Errorf("FN_SANDBOX must be required or optional, got %q", sb))
		d.FnSandboxRequired = true
	}
	proxies, err := parseProxies(get("TRUSTED_PROXIES", ""))
	if err != nil {
		errs = append(errs, err)
	}
	d.TrustedProxies = proxies
	cfg.DataPlane = d
	return errs
}

func isLoopbackIP(h string) bool {
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
