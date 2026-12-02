package connectors

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"

	"hoard.sharath.page/server/internal/apps"
)

// ManifestFile is the app manifest at the bundle root. It is never served as
// a static file.
const ManifestFile = apps.ManifestFile

const (
	maxManifestBytes = 64 << 10
	maxBindings      = 32
	maxRules         = 100
)

// Manifest is the part of hoard.json connectors own. Other top-level keys
// belong to other features and are ignored here.
type Manifest struct {
	Connectors map[string]*Binding `json:"connectors"`
	// PublicData acknowledges that a public app (no access policy) exposes
	// whatever its connectors return to anyone on the internet.
	PublicData bool `json:"publicData"`
}

// Binding is one entry of "connectors": the name functions use
// (env.CONNECTORS.<name>), which connection backs it and what it may do.
type Binding struct {
	// Connection is "org:<name>" or "owner:<name>".
	Connection string   `json:"connection"`
	Allow      []string `json:"allow,omitempty"`
	ReadOnly   bool     `json:"readOnly,omitempty"`
	// As picks the Composio user_id of a composio connection: "app" (the
	// default: one identity per app) or "viewer" (the signed-in visitor of a
	// protected app). hoard sets user_id; the function can't choose it.
	As string `json:"as,omitempty"`

	rules []rule
}

// Composio identities a binding can act as.
const (
	AsApp    = "app"
	AsViewer = "viewer"
)

// Scope is who a connection belongs to.
type Scope string

const (
	ScopeOrg   Scope = "org"
	ScopeOwner Scope = "owner"
)

// Ref splits Connection into scope and connection name.
func (b *Binding) Ref() (Scope, string) {
	s, n, _ := strings.Cut(b.Connection, ":")
	return Scope(s), n
}

var (
	bindingName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	// Connection names are lowercase slugs (no reserved words: they never
	// become hostnames).
	connName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
)

// ManifestError is a hoard.json problem shown to the deployer.
type ManifestError struct{ Msg string }

func (e *ManifestError) Error() string { return e.Msg }

func merr(format string, args ...any) error {
	return &ManifestError{Msg: fmt.Sprintf(format, args...)}
}

// ParseManifest validates hoard.json. A manifest without "connectors" yields
// an empty Manifest.
func ParseManifest(b []byte) (*Manifest, error) {
	if len(b) > maxManifestBytes {
		return nil, merr("hoard.json is larger than 64 KB.")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, merr("hoard.json is not a JSON object: %v.", err)
	}
	m := &Manifest{Connectors: map[string]*Binding{}}
	if raw, ok := top["publicData"]; ok {
		if err := json.Unmarshal(raw, &m.PublicData); err != nil {
			return nil, merr(`hoard.json: "publicData" must be true or false.`)
		}
	}
	raw, ok := top["connectors"]
	if !ok || string(raw) == "null" {
		return m, nil
	}
	var bindings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &bindings); err != nil {
		return nil, merr(`hoard.json: "connectors" must be an object mapping names to {"connection": "org:<name>" | "owner:<name>"}.`)
	}
	if len(bindings) > maxBindings {
		return nil, merr("hoard.json declares %d connectors; the limit is %d.", len(bindings), maxBindings)
	}
	for name, braw := range bindings {
		if !bindingName.MatchString(name) {
			return nil, merr("hoard.json: connector name %q must be a JavaScript identifier (letters, digits, _; up to 64).", name)
		}
		dec := json.NewDecoder(bytes.NewReader(braw))
		dec.DisallowUnknownFields()
		var bd Binding
		if err := dec.Decode(&bd); err != nil {
			return nil, merr("hoard.json: connectors.%s: %v (allowed keys: connection, allow, readOnly, as).", name, err)
		}
		if err := bd.validate(name); err != nil {
			return nil, err
		}
		m.Connectors[name] = &bd
	}
	return m, nil
}

func (b *Binding) validate(name string) error {
	scope, conn := b.Ref()
	switch scope {
	case ScopeOrg, ScopeOwner:
	case "viewer":
		return merr(`hoard.json: connectors.%s: there are no viewer: connections. To act as each signed-in visitor, bind a composio connection with "as": "viewer".`, name)
	default:
		return merr(`hoard.json: connectors.%s.connection must be "org:<name>" or "owner:<name>", got %q.`, name, b.Connection)
	}
	if !connName.MatchString(conn) {
		return merr("hoard.json: connectors.%s.connection: %q is not a valid connection name (lowercase letters, digits, hyphens).", name, conn)
	}
	if b.As != "" && b.As != AsApp && b.As != AsViewer {
		return merr(`hoard.json: connectors.%s.as must be "app" or "viewer", got %q.`, name, b.As)
	}
	if len(b.Allow) > maxRules {
		return merr("hoard.json: connectors.%s.allow has more than %d rules.", name, maxRules)
	}
	b.rules = b.rules[:0]
	for _, s := range b.Allow {
		r, err := parseRule(s)
		if err != nil {
			return merr("hoard.json: connectors.%s.allow: %v", name, err)
		}
		b.rules = append(b.rules, r)
	}
	return nil
}

// Refs lists the distinct connection refs, sorted.
func (m *Manifest) Refs() []string {
	seen := map[string]bool{}
	var out []string
	for _, b := range m.Connectors {
		if !seen[b.Connection] {
			seen[b.Connection] = true
			out = append(out, b.Connection)
		}
	}
	sort.Strings(out)
	return out
}

// rule is one allow entry: "METHOD /path". Method "*" matches any method.
// The path matches itself and everything below it on segment boundaries
// ("/repos" matches "/repos" and "/repos/x", not "/repository"); a trailing
// "*" makes it a raw prefix ("/search*" matches "/search/code" and "/searches").
type rule struct {
	method string
	path   string
	raw    bool
}

var methods = map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "OPTIONS": true, "*": true}

func parseRule(s string) (rule, error) {
	m, p, ok := strings.Cut(strings.TrimSpace(s), " ")
	p = strings.TrimSpace(p)
	if !ok || !methods[strings.ToUpper(m)] {
		return rule{}, fmt.Errorf(`rule %q must look like "GET /path" (methods: GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS or *).`, s)
	}
	r := rule{method: strings.ToUpper(m)}
	if strings.HasSuffix(p, "*") {
		r.raw = true
		p = strings.TrimSuffix(p, "*")
	}
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "?#*\\ ") {
		return rule{}, fmt.Errorf("rule %q: the path must start with / and contain no query, spaces or inner *.", s)
	}
	if clean, err := cleanPath(p); err != nil || (clean != p && clean+"/" != p) {
		return rule{}, fmt.Errorf("rule %q: the path must be normalized (no . or .. segments, no //).", s)
	}
	r.path = p
	return r, nil
}

func (r rule) matchPath(p string) bool {
	if r.raw {
		return strings.HasPrefix(p, r.path)
	}
	if r.path == "/" || p == r.path {
		return true
	}
	if strings.HasSuffix(r.path, "/") {
		return strings.HasPrefix(p, r.path)
	}
	return strings.HasPrefix(p, r.path+"/")
}

// Permit decides whether a call may go out. Without rules everything is
// allowed unless readOnly. With rules a call must match one. readOnly allows
// only GET and HEAD, except calls matching a rule that names their method
// explicitly (so "POST /graphql" can be allowed for a read-only GraphQL API).
func (b *Binding) Permit(method, p string) bool {
	safe := method == http.MethodGet || method == http.MethodHead
	if len(b.rules) == 0 {
		return safe || !b.ReadOnly
	}
	for _, r := range b.rules {
		if !r.matchPath(p) {
			continue
		}
		if r.method == method || (r.method == "GET" && method == http.MethodHead) {
			return true
		}
		if r.method == "*" && (safe || !b.ReadOnly) {
			return true
		}
	}
	return false
}

// cleanPath decodes and validates a request path: it must be absolute and
// already normal, so "/allowed/../admin" or "/a%2F..%2Fb" can't slip past
// prefix rules. It returns the decoded path.
func cleanPath(escaped string) (string, error) {
	if !strings.HasPrefix(escaped, "/") || strings.HasPrefix(escaped, "//") {
		return "", fmt.Errorf("path must start with a single /")
	}
	if l := strings.ToLower(escaped); strings.Contains(l, "%2f") || strings.Contains(l, "%5c") {
		return "", fmt.Errorf("path may not contain encoded slashes")
	}
	dec, err := url.PathUnescape(escaped)
	if err != nil {
		return "", fmt.Errorf("path is not valid percent-encoding")
	}
	if strings.ContainsAny(dec, "\\\x00\r\n") {
		return "", fmt.Errorf("path contains forbidden characters")
	}
	for _, seg := range strings.Split(dec, "/")[1:] {
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("path may not contain . or .. segments")
		}
	}
	c := path.Clean(dec)
	if c != dec && c+"/" != dec {
		return "", fmt.Errorf("path must be normalized (no //)")
	}
	return dec, nil
}
