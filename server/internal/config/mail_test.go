package config

import (
	"strings"
	"testing"
)

func TestMailOptional(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mail.Enabled() {
		t.Fatal("mail enabled without SMTP_URL")
	}
}

func TestMailParses(t *testing.T) {
	cases := []struct {
		name, url, from, host string
	}{
		{"starttls default port", "smtp://u:p%40ss@mail.example.com", "Hoard <no-reply@example.com>", "mail.example.com:587"},
		{"implicit tls default port", "smtps://mail.example.com", "no-reply@example.com", "mail.example.com:465"},
		{"explicit port", "smtp://mail.example.com:2525/", "no-reply@example.com", "mail.example.com:2525"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := Load(env(map[string]string{"SMTP_URL": c.url, "MAIL_FROM": c.from}))
			if err != nil {
				t.Fatal(err)
			}
			if !cfg.Mail.Enabled() || cfg.Mail.URL.Host != c.host || cfg.Mail.URL.Path != "" {
				t.Fatalf("url = %+v", cfg.Mail.URL)
			}
			if cfg.Mail.From.Address != "no-reply@example.com" {
				t.Fatalf("from = %+v", cfg.Mail.From)
			}
		})
	}
	cfg, _ := Load(env(map[string]string{"SMTP_URL": "smtp://u:p%40ss@mail.example.com", "MAIL_FROM": "no-reply@example.com"}))
	if pw, _ := cfg.Mail.URL.User.Password(); pw != "p@ss" {
		t.Fatalf("password not decoded: %q", pw)
	}
}

func TestMailRejects(t *testing.T) {
	cases := map[string]map[string]string{
		"MAIL_FROM without SMTP_URL": {"MAIL_FROM": "no-reply@example.com"},
		"SMTP_URL without MAIL_FROM": {"SMTP_URL": "smtp://mail.example.com"},
		"wrong scheme":               {"SMTP_URL": "https://mail.example.com", "MAIL_FROM": "no-reply@example.com"},
		"no host":                    {"SMTP_URL": "smtp://", "MAIL_FROM": "no-reply@example.com"},
		"path":                       {"SMTP_URL": "smtp://mail.example.com/x", "MAIL_FROM": "no-reply@example.com"},
		"bad port":                   {"SMTP_URL": "smtp://mail.example.com:99999", "MAIL_FROM": "no-reply@example.com"},
		"bad from":                   {"SMTP_URL": "smtp://mail.example.com", "MAIL_FROM": "not an address"},
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(env(m)); err == nil || !strings.Contains(err.Error(), "SMTP_URL") && !strings.Contains(err.Error(), "MAIL_FROM") {
				t.Fatalf("expected mail error, got %v", err)
			}
		})
	}
}
