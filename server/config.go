package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const DefaultChunkSizeBytes = 50 << 20 // 50 MiB, safely under Cloudflare's 100 MB cap

type Config struct {
	Addr               string
	DataDir            string
	DatabaseURL        string
	BaseURL            *url.URL
	ControlHost        string
	SignupMode         string // "closed" (first account always allowed) or "open"
	SessionTTL         time.Duration
	DefaultTTL         time.Duration
	DefaultTTLSpec     string
	MaxTTL             time.Duration
	AllowNeverExpire   bool
	MaxUploadBytes     int64
	MaxChunkBytes      int64
	MaxStorageBytes    int64 // 0 = unlimited
	SweepInterval      time.Duration
	FilesDomain        string
	GoogleClientID     string
	GoogleClientSecret string
	AllowedEmails      map[string]bool
}

func (c Config) Secure() bool        { return c.BaseURL.Scheme == "https" }
func (c Config) GoogleEnabled() bool { return c.GoogleClientID != "" && c.GoogleClientSecret != "" }
func (c Config) IsAllowedEmail(email string) bool {
	return len(c.AllowedEmails) > 0 && c.AllowedEmails[strings.ToLower(strings.TrimSpace(email))]
}

func (c Config) FilesBaseURL() string {
	if c.FilesDomain == "" {
		return c.BaseURL.String()
	}
	u := *c.BaseURL
	u.Host = c.FilesDomain
	if port := c.BaseURL.Port(); port != "" {
		u.Host += ":" + port
	}
	u.Path = ""
	return strings.TrimRight(u.String(), "/")
}

func (c Config) FileURL(id, filename string) string {
	return c.FilesBaseURL() + "/f/" + id + "/" + url.PathEscape(filename)
}

// ParseTTL parses "never"/"0" -> (0, true, nil), day suffixes ("3d"), or Go durations ("24h").
func ParseTTL(raw string) (d time.Duration, never bool, err error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false, fmt.Errorf("empty duration")
	}
	if s == "never" || s == "none" || s == "0" {
		return 0, true, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n <= 0 || n > 36500 {
			return 0, false, fmt.Errorf("invalid day duration %q", raw)
		}
		return time.Duration(n) * 24 * time.Hour, false, nil
	}
	if d, err = time.ParseDuration(s); err != nil || d <= 0 {
		return 0, false, fmt.Errorf("invalid duration %q", raw)
	}
	return d, false, nil
}

func FormatTTL(d time.Duration) string {
	if d <= 0 {
		return "never"
	}
	if d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", int64(d/(24*time.Hour)))
	}
	return d.String()
}

func LoadConfig(getenv func(string) string) (Config, error) {
	var errs []error
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}

	port := get("PORT", "3000")
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		errs = append(errs, fmt.Errorf("PORT must be 1..65535, got %q", port))
	}

	cfg := Config{
		Addr:             get("ADDR", ":"+port),
		DataDir:          get("DATA_DIR", "./data"),
		SignupMode:       get("SIGNUP_MODE", "closed"),
		SessionTTL:       720 * time.Hour,
		DefaultTTL:       72 * time.Hour,
		DefaultTTLSpec:   "3d",
		AllowNeverExpire: true,
		MaxUploadBytes:   5 << 30,  // 5 GiB
		MaxChunkBytes:    95 << 20, // 95 MiB
		SweepInterval:    time.Minute,
	}
	cfg.DatabaseURL = get("DATABASE_URL", "file:"+filepath.Join(cfg.DataDir, "hoard.db"))

	base, err := url.Parse(get("BASE_URL", "http://localhost:"+port))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		errs = append(errs, fmt.Errorf("BASE_URL must be an absolute http(s) URL"))
		base = &url.URL{Scheme: "http", Host: "localhost:" + port}
	}
	base.Path = strings.TrimRight(base.Path, "/")
	cfg.BaseURL = base
	cfg.ControlHost = strings.TrimSuffix(strings.ToLower(get("CONTROL_HOST", base.Hostname())), ".")

	if cfg.SignupMode != "closed" && cfg.SignupMode != "open" {
		errs = append(errs, fmt.Errorf("SIGNUP_MODE must be closed or open, got %q", cfg.SignupMode))
	}
	if ttl, err := time.ParseDuration(get("SESSION_TTL", "720h")); err != nil || ttl < time.Hour {
		errs = append(errs, fmt.Errorf("SESSION_TTL must be >= 1h"))
	} else {
		cfg.SessionTTL = ttl
	}

	if raw := get("FILES_DEFAULT_TTL", "3d"); true {
		d, never, err := ParseTTL(raw)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("FILES_DEFAULT_TTL invalid: %q", raw))
		case never:
			cfg.DefaultTTL, cfg.DefaultTTLSpec = 0, "never"
		default:
			cfg.DefaultTTL, cfg.DefaultTTLSpec = d, FormatTTL(d)
		}
	}
	if raw := get("FILES_MAX_TTL", ""); raw != "" {
		if d, never, err := ParseTTL(raw); err != nil {
			errs = append(errs, fmt.Errorf("FILES_MAX_TTL invalid: %q", raw))
		} else if !never {
			cfg.MaxTTL = d
		}
	}
	switch strings.ToLower(get("FILES_ALLOW_NEVER_EXPIRE", "true")) {
	case "1", "true", "yes", "on":
		cfg.AllowNeverExpire = true
	case "0", "false", "no", "off":
		cfg.AllowNeverExpire = false
	default:
		errs = append(errs, fmt.Errorf("FILES_ALLOW_NEVER_EXPIRE must be true or false"))
	}
	if cfg.DefaultTTL == 0 && !cfg.AllowNeverExpire {
		errs = append(errs, fmt.Errorf("FILES_DEFAULT_TTL=never requires FILES_ALLOW_NEVER_EXPIRE=true"))
	}
	if cfg.MaxTTL > 0 && cfg.DefaultTTL > cfg.MaxTTL {
		cfg.DefaultTTL, cfg.DefaultTTLSpec = cfg.MaxTTL, FormatTTL(cfg.MaxTTL)
	}

	parseInt := func(key string, minVal int64, dst *int64) {
		if raw := get(key, ""); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err != nil || n < minVal {
				errs = append(errs, fmt.Errorf("%s must be >= %d, got %q", key, minVal, raw))
			} else {
				*dst = n
			}
		}
	}
	parseInt("FILES_MAX_UPLOAD_BYTES", 1, &cfg.MaxUploadBytes)
	parseInt("FILES_CHUNK_MAX_BYTES", 1<<20, &cfg.MaxChunkBytes)
	parseInt("MAX_STORAGE_BYTES", 0, &cfg.MaxStorageBytes)

	if raw := get("FILES_SWEEP_INTERVAL", ""); raw != "" {
		if d, err := time.ParseDuration(raw); err != nil || d < time.Second {
			errs = append(errs, fmt.Errorf("FILES_SWEEP_INTERVAL must be >= 1s"))
		} else {
			cfg.SweepInterval = d
		}
	}
	if dom := strings.Trim(strings.ToLower(get("FILES_DOMAIN", "")), "."); dom != "" {
		if strings.ContainsAny(dom, ":/ ") || !strings.Contains(dom, ".") {
			errs = append(errs, fmt.Errorf("FILES_DOMAIN must be a hostname, got %q", dom))
		} else {
			cfg.FilesDomain = dom
		}
	}
	cfg.GoogleClientID = get("GOOGLE_CLIENT_ID", "")
	cfg.GoogleClientSecret = get("GOOGLE_CLIENT_SECRET", "")
	if (cfg.GoogleClientID == "") != (cfg.GoogleClientSecret == "") {
		errs = append(errs, fmt.Errorf("GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET must both be set"))
	}
	if raw := get("ALLOWED_EMAILS", ""); raw != "" {
		cfg.AllowedEmails = map[string]bool{}
		for _, part := range strings.Split(raw, ",") {
			if e := strings.ToLower(strings.TrimSpace(part)); e != "" {
				cfg.AllowedEmails[e] = true
			}
		}
	}
	return cfg, errors.Join(errs...)
}

func hostOnly(hostport string) string {
	h := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
}
