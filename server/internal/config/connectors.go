package config

import (
	"fmt"
	"net/url"
	"strings"
)

// DefaultComposioBaseURL is Composio's hosted API.
const DefaultComposioBaseURL = "https://backend.composio.dev"

// Connectors configures env.CONNECTORS (internal/connectors).
type Connectors struct {
	// AllowPrivate lets connections reach loopback, private and other
	// non-public addresses (and plain-http base URLs). Dev and tests only:
	// in production it lets any org admin point a credentialed proxy at
	// hoard's own network. CONNECTORS_ALLOW_PRIVATE=1.
	AllowPrivate bool
	// ComposioBaseURL is the Composio API origin every composio connection is
	// pinned to (COMPOSIO_BASE_URL). Only tests and self-hosters pointing at a
	// fake or a relay change it.
	ComposioBaseURL string
}

func loadConnectors(get func(key, def string) string) (Connectors, error) {
	c := Connectors{AllowPrivate: get("CONNECTORS_ALLOW_PRIVATE", "") == "1"}
	raw := strings.TrimRight(get("COMPOSIO_BASE_URL", DefaultComposioBaseURL), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return c, fmt.Errorf("COMPOSIO_BASE_URL must be an origin like %s, got %q", DefaultComposioBaseURL, raw)
	}
	c.ComposioBaseURL = u.Scheme + "://" + strings.ToLower(u.Host)
	return c, nil
}
