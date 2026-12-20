package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultChunkSizeBytes is the client chunk size (50 MiB, under Cloudflare's 100 MB cap).
const DefaultChunkSizeBytes = 50 << 20

type Files struct {
	DefaultTTL       time.Duration
	DefaultTTLSpec   string
	MaxTTL           time.Duration
	AllowNeverExpire bool
	MaxUploadBytes   int64
	MaxChunkBytes    int64
	SweepInterval    time.Duration
	Domain           string
}

func (c Config) FilesBaseURL() string {
	if c.Files.Domain == "" {
		return c.BaseURL.String()
	}
	u := *c.BaseURL
	u.Host = c.Files.Domain
	if port := c.BaseURL.Port(); port != "" {
		u.Host += ":" + port
	}
	u.Path = ""
	return strings.TrimRight(u.String(), "/")
}

func (c Config) FileURL(id, filename string) string {
	return c.FilesBaseURL() + "/f/" + id + "/" + url.PathEscape(filename)
}

// ParseTTL parses "never"/"0" -> (0, true, nil), day suffixes ("3d", "7d"), or Go durations ("24h").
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

func loadFiles(get func(key, def string) string) (Files, []error) {
	var errs []error
	f := Files{
		DefaultTTL: 72 * time.Hour, DefaultTTLSpec: "3d", AllowNeverExpire: true,
		MaxUploadBytes: 5 << 30, MaxChunkBytes: 95 << 20, SweepInterval: time.Minute,
	}

	if raw := get("FILES_DEFAULT_TTL", "3d"); true {
		d, never, err := ParseTTL(raw)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("FILES_DEFAULT_TTL must be a positive duration (e.g. 24h, 3d, 7d) or never, got %q", raw))
		case never:
			f.DefaultTTL, f.DefaultTTLSpec = 0, "never"
		default:
			f.DefaultTTL, f.DefaultTTLSpec = d, FormatTTL(d)
		}
	}
	if raw := get("FILES_MAX_TTL", ""); raw != "" {
		if d, never, err := ParseTTL(raw); err != nil {
			errs = append(errs, fmt.Errorf("FILES_MAX_TTL must be a positive duration (e.g. 7d, 30d) or never, got %q", raw))
		} else if !never {
			f.MaxTTL = d
		}
	}
	switch raw := strings.ToLower(get("FILES_ALLOW_NEVER_EXPIRE", "true")); raw {
	case "1", "true", "yes", "on":
		f.AllowNeverExpire = true
	case "0", "false", "no", "off":
		f.AllowNeverExpire = false
	default:
		errs = append(errs, fmt.Errorf("FILES_ALLOW_NEVER_EXPIRE must be true or false, got %q", raw))
	}
	if f.DefaultTTL == 0 && !f.AllowNeverExpire {
		errs = append(errs, fmt.Errorf("FILES_DEFAULT_TTL=never requires FILES_ALLOW_NEVER_EXPIRE=true"))
	}
	if f.MaxTTL > 0 && f.DefaultTTL > f.MaxTTL {
		f.DefaultTTL, f.DefaultTTLSpec = f.MaxTTL, FormatTTL(f.MaxTTL)
	}

	parseMin := func(key string, minVal int64, dst *int64) {
		if raw := get(key, ""); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err != nil || n < minVal {
				errs = append(errs, fmt.Errorf("%s must be an integer >= %d, got %q", key, minVal, raw))
			} else {
				*dst = n
			}
		}
	}
	parseMin("FILES_MAX_UPLOAD_BYTES", 1, &f.MaxUploadBytes)
	parseMin("FILES_CHUNK_MAX_BYTES", 1<<20, &f.MaxChunkBytes)

	if raw := get("FILES_SWEEP_INTERVAL", ""); raw != "" {
		if d, err := time.ParseDuration(raw); err != nil || d < time.Second {
			errs = append(errs, fmt.Errorf("FILES_SWEEP_INTERVAL must be a Go duration of at least 1s, got %q", raw))
		} else {
			f.SweepInterval = d
		}
	}
	if dom := strings.Trim(strings.ToLower(get("FILES_DOMAIN", "")), "."); dom != "" {
		if !validHostname(dom) {
			errs = append(errs, fmt.Errorf("FILES_DOMAIN must be a hostname like files.example.com, got %q", dom))
		} else {
			f.Domain = dom
		}
	}
	return f, errs
}

func validHostname(h string) bool {
	if len(h) == 0 || len(h) > 253 || strings.ContainsAny(h, ":/ ") || !strings.Contains(h, ".") {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}
