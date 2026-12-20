// Package config reads hoard's environment once at startup and fails fast on
// values that would otherwise surface as confusing runtime errors.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/quota"
)

type SignupMode string

const (
	// SignupOpen lets anyone create an account.
	SignupOpen SignupMode = "open"
	// SignupInvite only accepts sign-ups that carry a pending invitation.
	// The very first account is always allowed so a fresh install is usable.
	SignupInvite SignupMode = "invite"
)

type Config struct {
	Addr          string
	DataDir       string
	DatabaseURL   string
	DatabaseToken string
	BaseURL       *url.URL
	AdminEmails   map[string]bool
	SignupMode    SignupMode
	SessionTTL    time.Duration
	QuotaDefaults quota.Limits
	DataPlane
	Files      Files
	Connectors Connectors
	Mail       Mail
	TLS        TLS
}

// Secure reports whether cookies must carry the Secure attribute.
func (c Config) Secure() bool { return c.BaseURL.Scheme == "https" }

// IsAdminEmail reports whether email is listed in ADMIN_EMAILS.
func (c Config) IsAdminEmail(email string) bool {
	return c.AdminEmails[strings.ToLower(strings.TrimSpace(email))]
}

// Load reads configuration through getenv so tests can inject values.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}

	port := get("PORT", "3000")
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		errs = append(errs, fmt.Errorf("PORT must be a port number, got %q", port))
	}
	cfg := Config{
		Addr:          get("ADDR", ":"+port),
		DataDir:       get("DATA_DIR", "./data"),
		DatabaseToken: get("DATABASE_AUTH_TOKEN", ""),
		AdminEmails:   map[string]bool{},
		SignupMode:    SignupMode(get("SIGNUP_MODE", string(SignupOpen))),
	}
	cfg.DatabaseURL = get("DATABASE_URL", "file:"+filepath.Join(cfg.DataDir, "hoard.db"))

	base, err := url.Parse(get("BASE_URL", "http://localhost:"+port))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		errs = append(errs, fmt.Errorf("BASE_URL must be an absolute http(s) URL like https://hoard.example.com"))
		base = &url.URL{Scheme: "http", Host: "localhost:" + port}
	}
	base.Path = strings.TrimRight(base.Path, "/")
	cfg.BaseURL = base

	for _, e := range strings.Split(getenv("ADMIN_EMAILS"), ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			cfg.AdminEmails[e] = true
		}
	}
	if cfg.SignupMode != SignupOpen && cfg.SignupMode != SignupInvite {
		errs = append(errs, fmt.Errorf("SIGNUP_MODE must be open or invite, got %q", cfg.SignupMode))
	}

	ttl, err := time.ParseDuration(get("SESSION_TTL", "720h"))
	if err != nil || ttl < time.Hour {
		errs = append(errs, fmt.Errorf("SESSION_TTL must be a Go duration of at least 1h"))
		ttl = 720 * time.Hour
	}
	cfg.SessionTTL = ttl

	num := func(key string, def int64) int64 {
		raw := get(key, strconv.FormatInt(def, 10))
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			errs = append(errs, fmt.Errorf("%s must be a non-negative integer, got %q", key, raw))
			return def
		}
		return n
	}
	d := quota.BuiltinDefaults
	cfg.QuotaDefaults = quota.Limits{
		StorageBytes:     num("DEFAULT_QUOTA_STORAGE_BYTES", d.StorageBytes),
		MaxApps:          num("DEFAULT_QUOTA_MAX_APPS", d.MaxApps),
		FnRequestsPerDay: num("DEFAULT_QUOTA_FN_REQUESTS_PER_DAY", d.FnRequestsPerDay),
		CPUMsPerRequest:  num("DEFAULT_QUOTA_CPU_MS_PER_REQUEST", d.CPUMsPerRequest),
	}
	errs = append(errs, loadDataPlane(get, &cfg)...)
	filesCfg, filesErrs := loadFiles(get)
	cfg.Files = filesCfg
	errs = append(errs, filesErrs...)
	if cfg.Connectors, err = loadConnectors(get); err != nil {
		errs = append(errs, err)
	}
	mailCfg, mailErrs := loadMail(get)
	cfg.Mail = mailCfg
	errs = append(errs, mailErrs...)
	tlsCfg, tlsErrs := loadTLS(get, cfg.DataDir, cfg.BaseURL)
	cfg.TLS = tlsCfg
	errs = append(errs, tlsErrs...)
	return cfg, errors.Join(errs...)
}
