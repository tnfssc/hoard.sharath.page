package config

// Connectors configures env.CONNECTORS (internal/connectors).
type Connectors struct {
	// AllowPrivate lets connections reach loopback, private and other
	// non-public addresses (and plain-http base URLs). Dev and tests only:
	// in production it lets any org admin point a credentialed proxy at
	// hoard's own network. CONNECTORS_ALLOW_PRIVATE=1.
	AllowPrivate bool
}

func loadConnectors(get func(key, def string) string) Connectors {
	return Connectors{AllowPrivate: get("CONNECTORS_ALLOW_PRIVATE", "") == "1"}
}
