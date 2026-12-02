package config

import (
	"strings"
	"testing"
)

const testToken = "0123456789abcdef0123456789abcdef"

func TestTLSDefaultsOff(t *testing.T) {
	cfg, err := Load(env(map[string]string{"BASE_URL": "http://localhost:3000"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TLS.ACME() || cfg.TLS.Relay() || cfg.TLS.Mode != TLSOff {
		t.Fatalf("TLS on by default: %+v", cfg.TLS)
	}
}

func TestTLSACMEDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"TLS_MODE":   "acme",
		"BASE_URL":   "https://hoard.example.com",
		"ACME_EMAIL": "ops@example.com",
		"DATA_DIR":   "/var/lib/hoard",
	}))
	if err != nil {
		t.Fatal(err)
	}
	tl := cfg.TLS
	if !tl.ACME() || tl.ACMEDirectory != LetsEncryptProd || tl.HTTPSAddr != ":443" || tl.HTTPAddr != ":80" {
		t.Fatalf("defaults: %+v", tl)
	}
	if tl.CertDir != "/var/lib/hoard/certs" || tl.ACMEEmail != "ops@example.com" {
		t.Fatalf("cert dir / email: %+v", tl)
	}
}

func TestTLSACMECA(t *testing.T) {
	for in, want := range map[string]string{
		"staging":                       LetsEncryptStaging,
		"prod":                          LetsEncryptProd,
		"https://ca.internal/directory": "https://ca.internal/directory",
	} {
		cfg, err := Load(env(map[string]string{"TLS_MODE": "acme", "BASE_URL": "https://h.example.com", "ACME_CA": in}))
		if err != nil {
			t.Fatalf("ACME_CA=%s: %v", in, err)
		}
		if cfg.TLS.ACMEDirectory != want {
			t.Fatalf("ACME_CA=%s -> %s, want %s", in, cfg.TLS.ACMEDirectory, want)
		}
	}
}

func TestTLSRejects(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want string
	}{
		"unknown mode":       {map[string]string{"TLS_MODE": "caddy"}, "TLS_MODE"},
		"acme over http":     {map[string]string{"TLS_MODE": "acme", "BASE_URL": "http://h.example.com"}, "BASE_URL must be https"},
		"bad email":          {map[string]string{"TLS_MODE": "acme", "BASE_URL": "https://h.example.com", "ACME_EMAIL": "nope"}, "ACME_EMAIL"},
		"bad CA":             {map[string]string{"TLS_MODE": "acme", "BASE_URL": "https://h.example.com", "ACME_CA": "http://ca"}, "ACME_CA"},
		"bad https addr":     {map[string]string{"TLS_MODE": "acme", "BASE_URL": "https://h.example.com", "HTTPS_ADDR": "443"}, "HTTPS_ADDR"},
		"no https at all":    {map[string]string{"TLS_MODE": "acme", "BASE_URL": "https://h.example.com", "HTTPS_ADDR": "off"}, "HTTPS_ADDR=off"},
		"relay without acme": {map[string]string{"RELAY_URL": "relay.example.com:7443", "RELAY_TOKEN": testToken}, "needs TLS_MODE=acme"},
		"relay short token": {map[string]string{"TLS_MODE": "acme", "BASE_URL": "https://h.example.com",
			"RELAY_URL": "relay.example.com:7443", "RELAY_TOKEN": "short"}, "RELAY_TOKEN"},
		"relay no port": {map[string]string{"TLS_MODE": "acme", "BASE_URL": "https://h.example.com",
			"RELAY_URL": "relay.example.com", "RELAY_TOKEN": testToken}, "RELAY_URL"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(env(tc.env))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want mention of %q", err, tc.want)
			}
		})
	}
}

func TestTLSRelayHomeSide(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"TLS_MODE":    "acme",
		"BASE_URL":    "https://hoard.example.com",
		"HTTPS_ADDR":  "off",
		"HTTP_ADDR":   "127.0.0.1:8080",
		"RELAY_URL":   "relay.example.com:7443",
		"RELAY_TOKEN": testToken,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.TLS.Relay() || cfg.TLS.HTTPSAddr != "" || cfg.TLS.HTTPAddr != "127.0.0.1:8080" {
		t.Fatalf("relay home side: %+v", cfg.TLS)
	}
}
