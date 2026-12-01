// Package egress is the outbound proxy every function's fetch goes through
// (edge-runtime honours HTTP_PROXY/HTTPS_PROXY). It resolves DNS itself, dials
// only public addresses, attributes traffic to the calling app and counts
// subrequests and bytes. It also routes the reserved host "hoard.internal" to
// in-process handlers (KV, runtime events), so the runtime never needs a
// direct connection to anything but this proxy.
package egress

import "net/netip"

// blocked lists ranges a function may never reach, beyond what netip's
// predicates cover (loopback, private, link-local, multicast, unspecified).
var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",       // "this network"
		"100.64.0.0/10",   // CGNAT (RFC 6598)
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // TEST-NET-1
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // TEST-NET-2
		"203.0.113.0/24",  // TEST-NET-3
		"240.0.0.0/4",     // reserved, incl. broadcast
		"64:ff9b::/96",    // NAT64: embeds an IPv4 address
		"64:ff9b:1::/48",  // local-use NAT64
		"100::/64",        // discard-only
		"2001::/32",       // Teredo: embeds an IPv4 address
		"2001:db8::/32",   // documentation
		"2002::/16",       // 6to4: embeds an IPv4 address
		"fec0::/10",       // deprecated site-local
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Allowed reports whether ip is a public unicast address. IPv4-mapped IPv6
// addresses are judged by their IPv4 form, so ::ffff:127.0.0.1 is loopback.
// Cloud metadata endpoints (169.254.169.254, fd00:ec2::254) fall in the
// link-local and ULA ranges.
func Allowed(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if ip.Zone() != "" {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}
