package config

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
)

// TLSMode says who terminates TLS for the control plane and apps.
type TLSMode string

const (
	// TLSOff serves plain HTTP on ADDR. A proxy (Cloudflare Tunnel, Caddy)
	// terminates TLS in front. This is the default.
	TLSOff TLSMode = "off"
	// TLSACME serves HTTPS on HTTPS_ADDR with certificates from an ACME CA,
	// issued on demand per hostname that hoard serves (TLS-ALPN-01).
	TLSACME TLSMode = "acme"
)

// Let's Encrypt directories. ACME_CA=staging selects the staging one.
const (
	LetsEncryptProd    = "https://acme-v02.api.letsencrypt.org/directory"
	LetsEncryptStaging = "https://acme-staging-v02.api.letsencrypt.org/directory"
)

// TLS configures in-process TLS (TLS_MODE=acme) and the home side of the
// relay (RELAY_URL). Zero value: plain HTTP, as before.
type TLS struct {
	Mode TLSMode
	// ACMEEmail is the contact address registered with the CA (optional).
	ACMEEmail string
	// ACMEDirectory is the CA directory URL.
	ACMEDirectory string
	// HTTPSAddr is the direct HTTPS listener; "" disables it (relay only).
	HTTPSAddr string
	// HTTPAddr serves ACME HTTP-01 and redirects everything else to https;
	// "" disables it.
	HTTPAddr string
	// CertDir caches issued certificates and ACME account keys.
	CertDir string
	// RelayURL is host:port of a relay's control listener. Empty: no relay.
	RelayURL string
	// RelayToken authenticates this hoard to the relay (at least 32 chars).
	RelayToken string
	// RelayCAFile is a PEM bundle trusted for the relay's control cert, for
	// private CAs and tests. Empty: system roots.
	RelayCAFile string
}

// ACME reports whether hoard terminates TLS itself.
func (t TLS) ACME() bool { return t.Mode == TLSACME }

// Relay reports whether this hoard is reached through a relay.
func (t TLS) Relay() bool { return t.RelayURL != "" }

// loadTLS reads TLS_MODE and the settings that depend on it. In off mode
// the other TLS variables are ignored, except that a relay needs acme.
func loadTLS(get func(key, def string) string, dataDir string, base *url.URL) (TLS, []error) {
	var errs []error
	t := TLS{Mode: TLSMode(get("TLS_MODE", string(TLSOff)))}
	switch t.Mode {
	case TLSOff, TLSACME:
	default:
		return TLS{Mode: TLSOff}, []error{fmt.Errorf("TLS_MODE must be off or acme, got %q", t.Mode)}
	}
	t.RelayURL = get("RELAY_URL", "")
	t.RelayToken = get("RELAY_TOKEN", "")
	t.RelayCAFile = get("RELAY_CA_FILE", "")
	if t.RelayURL != "" || t.RelayToken != "" {
		if !t.ACME() {
			errs = append(errs, fmt.Errorf("RELAY_URL needs TLS_MODE=acme (the relay passes TLS through)"))
		}
		if _, port, err := net.SplitHostPort(t.RelayURL); err != nil || port == "" {
			errs = append(errs, fmt.Errorf("RELAY_URL must be host:port of the relay's control listener, got %q", t.RelayURL))
		}
		if len(t.RelayToken) < 32 {
			errs = append(errs, fmt.Errorf("RELAY_TOKEN must be at least 32 characters (openssl rand -hex 16)"))
		}
	}
	if !t.ACME() {
		return t, errs
	}

	if base.Scheme != "https" {
		errs = append(errs, fmt.Errorf("BASE_URL must be https when TLS_MODE=acme, got %q", base.String()))
	}
	t.ACMEEmail = get("ACME_EMAIL", "")
	if t.ACMEEmail != "" && !strings.Contains(t.ACMEEmail, "@") {
		errs = append(errs, fmt.Errorf("ACME_EMAIL must be an email address, got %q", t.ACMEEmail))
	}
	switch ca := get("ACME_CA", ""); {
	case ca == "" || ca == "prod":
		t.ACMEDirectory = LetsEncryptProd
	case ca == "staging":
		t.ACMEDirectory = LetsEncryptStaging
	default:
		if u, err := url.Parse(ca); err != nil || u.Scheme != "https" || u.Host == "" {
			errs = append(errs, fmt.Errorf("ACME_CA must be prod, staging or an https directory URL, got %q", ca))
		}
		t.ACMEDirectory = ca
	}
	t.HTTPSAddr = listenAddr(get("HTTPS_ADDR", ":443"))
	t.HTTPAddr = listenAddr(get("HTTP_ADDR", ":80"))
	if t.HTTPSAddr == "" && !t.Relay() {
		errs = append(errs, fmt.Errorf("HTTPS_ADDR=off needs RELAY_URL: nothing would serve HTTPS"))
	}
	for key, a := range map[string]string{"HTTPS_ADDR": t.HTTPSAddr, "HTTP_ADDR": t.HTTPAddr} {
		if a == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(a); err != nil {
			errs = append(errs, fmt.Errorf("%s must be host:port or :port (or off), got %q", key, a))
		}
	}
	t.CertDir = filepath.Join(dataDir, "certs")
	return t, errs
}

// listenAddr maps "off" to "" and leaves other values as they are.
func listenAddr(v string) string {
	if v == "off" {
		return ""
	}
	return v
}
