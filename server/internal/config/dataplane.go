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
	// AppsDomain is the parent of every app host: an app with label "todo" is
	// served at todo.<AppsDomain>. Empty disables app hosting.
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

// AppURL is the public URL of the app with this label, using BASE_URL's
// scheme and port, e.g. http://todo.hoard.localhost:3000/. Empty when app
// hosting is off.
func (c Config) AppURL(label string) string {
	if c.AppsDomain == "" {
		return ""
	}
	host := label + "." + c.AppsDomain
	if p := c.BaseURL.Port(); p != "" {
		host = net.JoinHostPort(host, p)
	}
	return c.BaseURL.Scheme + "://" + host + "/"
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
	if d.AppsDomain != "" && (strings.ContainsAny(d.AppsDomain, ":/ ") || !strings.Contains(d.AppsDomain, ".") && d.AppsDomain != "localhost") {
		errs = append(errs, fmt.Errorf("APPS_DOMAIN must be a domain like apps.example.com, got %q", d.AppsDomain))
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
