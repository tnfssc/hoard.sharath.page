package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Relay configures `hoard relay`: a public passthrough on a VPS that forwards
// TLS to hoard instances behind NAT. It needs no database.
type Relay struct {
	// Listen is RELAY_LISTEN, the public TLS port (:443).
	Listen string
	// HTTPListen is RELAY_HTTP_LISTEN: redirects to https and answers the
	// control cert's HTTP-01 challenge. "" (RELAY_HTTP_LISTEN=off) disables it.
	HTTPListen string
	// ControlListen is RELAY_CONTROL_LISTEN: where home agents dial (TLS).
	ControlListen string
	// Hostname is the name of the control cert, issued via ACME (RELAY_HOSTNAME).
	Hostname string
	// CertFile and KeyFile are a static control cert (RELAY_TLS_CERT/KEY),
	// for tests and private CAs. When set, ACME is not used.
	CertFile string
	KeyFile  string
	// ACMEEmail, ACMEDirectory and CertDir are as for TLS (shared env names).
	ACMEEmail     string
	ACMEDirectory string
	CertDir       string
	// Tokens maps each relay token to the hostname suffixes its hoard may serve.
	Tokens []RelayToken
	// MaxStreams caps concurrent proxied connections per home agent.
	MaxStreams int
	// IdleTimeout closes a proxied connection after this long without bytes.
	IdleTimeout time.Duration
	// HelloTimeout bounds reading the ClientHello from a public connection.
	HelloTimeout time.Duration
	// HelloMax caps the bytes read while looking for SNI.
	HelloMax int
}

// RelayToken grants one hoard instance the right to receive traffic for
// hostnames under Suffixes.
type RelayToken struct {
	Token    string
	Suffixes []string
}

// LoadRelay reads the relay settings through getenv.
func LoadRelay(getenv func(string) string) (Relay, error) {
	get := envGetter(getenv)
	var errs []error
	r := Relay{
		Listen:        get("RELAY_LISTEN", ":443"),
		HTTPListen:    listenAddr(get("RELAY_HTTP_LISTEN", ":80")),
		ControlListen: get("RELAY_CONTROL_LISTEN", ":7443"),
		Hostname:      strings.ToLower(get("RELAY_HOSTNAME", "")),
		CertFile:      get("RELAY_TLS_CERT", ""),
		KeyFile:       get("RELAY_TLS_KEY", ""),
		ACMEEmail:     get("ACME_EMAIL", ""),
		ACMEDirectory: LetsEncryptProd,
		CertDir:       filepath.Join(get("DATA_DIR", "./data"), "certs"),
	}
	for key, a := range map[string]string{"RELAY_LISTEN": r.Listen, "RELAY_CONTROL_LISTEN": r.ControlListen} {
		if _, _, err := net.SplitHostPort(a); err != nil {
			errs = append(errs, fmt.Errorf("%s must be host:port or :port, got %q", key, a))
		}
	}
	if r.HTTPListen != "" {
		if _, _, err := net.SplitHostPort(r.HTTPListen); err != nil {
			errs = append(errs, fmt.Errorf("RELAY_HTTP_LISTEN must be host:port, :port or off, got %q", r.HTTPListen))
		}
	}
	switch ca := get("ACME_CA", ""); ca {
	case "", "prod":
	case "staging":
		r.ACMEDirectory = LetsEncryptStaging
	default:
		r.ACMEDirectory = ca
	}
	if (r.CertFile == "") != (r.KeyFile == "") {
		errs = append(errs, fmt.Errorf("RELAY_TLS_CERT and RELAY_TLS_KEY must be set together"))
	}
	if r.CertFile == "" && r.Hostname == "" {
		errs = append(errs, fmt.Errorf("RELAY_HOSTNAME is required: the control cert is issued for it"))
	}
	if r.CertFile == "" && r.Hostname != "" && !validHostname(r.Hostname) {
		errs = append(errs, fmt.Errorf("RELAY_HOSTNAME must be a hostname, got %q", r.Hostname))
	}

	spec := get("RELAY_TOKENS", "")
	if path := get("RELAY_TOKENS_FILE", ""); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("RELAY_TOKENS_FILE: %w", err))
		}
		spec += "\n" + string(b)
	}
	toks, err := ParseRelayTokens(spec)
	if err != nil {
		errs = append(errs, err)
	}
	if len(toks) == 0 && err == nil {
		errs = append(errs, fmt.Errorf("RELAY_TOKENS (or RELAY_TOKENS_FILE) must list at least one token"))
	}
	r.Tokens = toks

	r.MaxStreams = int(intSetting(get, "RELAY_MAX_STREAMS", 256, &errs))
	r.IdleTimeout = durationSetting(get, "RELAY_IDLE_TIMEOUT", 5*time.Minute, &errs)
	r.HelloTimeout = durationSetting(get, "RELAY_HELLO_TIMEOUT", 5*time.Second, &errs)
	r.HelloMax = int(intSetting(get, "RELAY_HELLO_MAX", 64<<10, &errs))
	return r, errors.Join(errs...)
}

// ParseRelayTokens reads entries of the form token=suffix1,suffix2. Entries
// are separated by ';', spaces or newlines; '#' starts a comment to end of line.
func ParseRelayTokens(spec string) ([]RelayToken, error) {
	var out []RelayToken
	seen := map[string]bool{}
	var body strings.Builder
	for _, line := range strings.Split(spec, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		body.WriteString(line + "\n")
	}
	for _, field := range strings.FieldsFunc(body.String(), func(r rune) bool {
		return r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		tok, rest, ok := strings.Cut(field, "=")
		if !ok || len(tok) < 32 {
			return nil, fmt.Errorf("relay token entries look like token=example.com,other.dev, with a token of at least 32 characters")
		}
		if seen[tok] {
			return nil, fmt.Errorf("relay token listed twice")
		}
		seen[tok] = true
		var suffixes []string
		for _, s := range strings.Split(rest, ",") {
			s = strings.ToLower(strings.Trim(s, ". "))
			if !validHostname(s) {
				return nil, fmt.Errorf("relay token suffix %q is not a hostname", s)
			}
			suffixes = append(suffixes, s)
		}
		out = append(out, RelayToken{Token: tok, Suffixes: suffixes})
	}
	return out, nil
}

// validHostname accepts LDH labels of 1-63 chars, 253 in total, no IPs.
func validHostname(h string) bool {
	if h == "" || len(h) > 253 || net.ParseIP(h) != nil {
		return false
	}
	for _, label := range strings.Split(h, ".") {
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

// envGetter wraps getenv with trimming and defaults.
func envGetter(getenv func(string) string) func(key, def string) string {
	return func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
}

func intSetting(get func(key, def string) string, key string, def int, errs *[]error) int64 {
	raw := get(key, strconv.Itoa(def))
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		*errs = append(*errs, fmt.Errorf("%s must be a positive integer, got %q", key, raw))
		return int64(def)
	}
	return n
}

func durationSetting(get func(key, def string) string, key string, def time.Duration, errs *[]error) time.Duration {
	raw := get(key, def.String())
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Second {
		*errs = append(*errs, fmt.Errorf("%s must be a Go duration of at least 1s, got %q", key, raw))
		return def
	}
	return d
}
