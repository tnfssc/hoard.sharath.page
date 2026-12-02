package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":3000" || cfg.DataDir != "./data" || cfg.DatabaseURL != "file:data/hoard.db" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Secure() || cfg.SignupMode != SignupOpen {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestParsesValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"PORT":                   "8080",
		"DATA_DIR":               "/data",
		"BASE_URL":               "https://hoard.example.com/",
		"ADMIN_EMAILS":           " A@x.io, b@y.io ,",
		"SIGNUP_MODE":            "invite",
		"DEFAULT_QUOTA_MAX_APPS": "3",
		"DATABASE_URL":           "libsql://db.turso.io",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" || cfg.BaseURL.String() != "https://hoard.example.com" || !cfg.Secure() {
		t.Fatalf("bad parse: %+v", cfg)
	}
	if !cfg.IsAdminEmail("a@X.io") || !cfg.IsAdminEmail("b@y.io") || cfg.IsAdminEmail("") {
		t.Fatalf("admin emails: %v", cfg.AdminEmails)
	}
	if cfg.QuotaDefaults.MaxApps != 3 || cfg.SignupMode != SignupInvite || cfg.DatabaseURL != "libsql://db.turso.io" {
		t.Fatalf("bad parse: %+v", cfg)
	}
	if cfg.QuotaDefaults.CPUMsPerRequest != 50 {
		t.Fatalf("default CPU per request = %d, want 50", cfg.QuotaDefaults.CPUMsPerRequest)
	}
}

func TestComposioBaseURL(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil || cfg.Connectors.ComposioBaseURL != DefaultComposioBaseURL {
		t.Fatalf("default: %q %v", cfg.Connectors.ComposioBaseURL, err)
	}
	cfg, err = Load(env(map[string]string{"COMPOSIO_BASE_URL": "http://127.0.0.1:9999/"}))
	if err != nil || cfg.Connectors.ComposioBaseURL != "http://127.0.0.1:9999" {
		t.Fatalf("override: %q %v", cfg.Connectors.ComposioBaseURL, err)
	}
	for _, bad := range []string{"backend.composio.dev", "https://x.example/api/v3", "https://u:p@x.example", "ftp://x.example"} {
		if _, err := Load(env(map[string]string{"COMPOSIO_BASE_URL": bad})); err == nil || !strings.Contains(err.Error(), "COMPOSIO_BASE_URL") {
			t.Errorf("accepted %q: %v", bad, err)
		}
	}
}

func TestRejectsBadValues(t *testing.T) {
	_, err := Load(env(map[string]string{
		"PORT":                        "nope",
		"BASE_URL":                    "hoard.example.com",
		"SIGNUP_MODE":                 "closed",
		"DEFAULT_QUOTA_STORAGE_BYTES": "-1",
	}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"PORT", "BASE_URL", "SIGNUP_MODE", "DEFAULT_QUOTA_STORAGE_BYTES"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}
