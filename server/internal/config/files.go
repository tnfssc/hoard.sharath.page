package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultChunkSizeBytes is the client-recommended chunk size for large files
// (50 MiB, comfortably below Cloudflare's 100 MB request-body cap).
const DefaultChunkSizeBytes = 50 << 20

// Files configures standalone file uploads and public /f/{id}/{filename} serving.
type Files struct {
	// DefaultTTL is the default expiry for new uploads when neither the upload
	// request nor the org specifies one. Zero means never expire by default.
	DefaultTTL time.Duration
	// DefaultTTLSpec is the canonical string form of DefaultTTL ("never", "72h", etc.).
	DefaultTTLSpec string
	// MaxTTL caps accepted upload TTLs. Zero means unlimited (and allows never-expire
	// when AllowNeverExpire is true).
	MaxTTL time.Duration
	// AllowNeverExpire permits uploads with no expiry.
	AllowNeverExpire bool
	// MaxUploadBytes caps the total size of one uploaded file (default 5 GiB).
	MaxUploadBytes int64
	// MaxChunkBytes caps one single HTTP upload request / chunk body (default 95 MiB,
	// under Cloudflare's 100 MB Free/Pro request cap).
	MaxChunkBytes int64
	// SweepInterval controls how often expired files and stale chunked uploads are cleaned up.
	SweepInterval time.Duration
	// Domain is an optional dedicated hostname for serving /f/{id}/{filename}
	// (e.g. "f.sharath.page") so raw files live on a separate origin from console
	// session cookies. Empty serves files on BaseURL with safe sandboxing headers.
	Domain string
}

// FilesBaseURL returns the public origin used to construct /f/... share links.
func (c Config) FilesBaseURL() string {
	if c.Files.Domain == "" {
		return c.BaseURL.String()
	}
	u := *c.BaseURL
	if port := c.BaseURL.Port(); port != "" {
		u.Host = c.Files.Domain + ":" + port
	} else {
		u.Host = c.Files.Domain
	}
	u.Path = ""
	return strings.TrimRight(u.String(), "/")
}

// FileURL builds the public URL for an uploaded file.
func (c Config) FileURL(id, filename string) string {
	return c.FilesBaseURL() + "/f/" + id + "/" + url.PathEscape(filename)
}

// ParseTTL parses a file TTL string: "never" / "0" -> (0, true, nil);
// Go durations ("30m", "24h") plus day suffixes ("3d", "7d", "30d") -> (d, false, nil).
func ParseTTL(raw string) (d time.Duration, never bool, err error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false, fmt.Errorf("empty duration")
	}
	if s == "never" || s == "none" || s == "0" {
		return 0, true, nil
	}
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || n <= 0 || n > 36500 {
			return 0, false, fmt.Errorf("invalid day duration %q", raw)
		}
		return time.Duration(n) * 24 * time.Hour, false, nil
	}
	d, err = time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, false, fmt.Errorf("invalid duration %q", raw)
	}
	return d, false, nil
}

// FormatTTL formats a duration (or zero for never) into a compact string like "72h", "7d", or "never".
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
		DefaultTTL:       72 * time.Hour,
		DefaultTTLSpec:   "3d",
		MaxTTL:           0,
		AllowNeverExpire: true,
		MaxUploadBytes:   5 << 30,  // 5 GiB
		MaxChunkBytes:    95 << 20, // 95 MiB (under Cloudflare's 100 MB cap)
		SweepInterval:    time.Minute,
	}

	rawDef := get("FILES_DEFAULT_TTL", "3d")
	defDur, defNever, err := ParseTTL(rawDef)
	if err != nil {
		errs = append(errs, fmt.Errorf("FILES_DEFAULT_TTL must be a positive duration (e.g. 24h, 3d, 7d) or never, got %q", rawDef))
	} else if defNever {
		f.DefaultTTL = 0
		f.DefaultTTLSpec = "never"
	} else {
		f.DefaultTTL = defDur
		f.DefaultTTLSpec = FormatTTL(defDur)
	}

	if rawMax := get("FILES_MAX_TTL", ""); rawMax != "" {
		maxDur, maxNever, err := ParseTTL(rawMax)
		if err != nil {
			errs = append(errs, fmt.Errorf("FILES_MAX_TTL must be a positive duration (e.g. 7d, 30d) or never, got %q", rawMax))
		} else if !maxNever {
			f.MaxTTL = maxDur
		}
	}

	switch rawAllow := strings.ToLower(get("FILES_ALLOW_NEVER_EXPIRE", "true")); rawAllow {
	case "1", "true", "yes", "on":
		f.AllowNeverExpire = true
	case "0", "false", "no", "off":
		f.AllowNeverExpire = false
	default:
		errs = append(errs, fmt.Errorf("FILES_ALLOW_NEVER_EXPIRE must be true or false, got %q", rawAllow))
	}

	if f.DefaultTTL == 0 && !f.AllowNeverExpire {
		errs = append(errs, fmt.Errorf("FILES_DEFAULT_TTL=never requires FILES_ALLOW_NEVER_EXPIRE=true"))
	}
	if f.MaxTTL > 0 && f.DefaultTTL > f.MaxTTL {
		f.DefaultTTL = f.MaxTTL
		f.DefaultTTLSpec = FormatTTL(f.MaxTTL)
	}

	if raw := get("FILES_MAX_UPLOAD_BYTES", ""); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("FILES_MAX_UPLOAD_BYTES must be a positive integer, got %q", raw))
		} else {
			f.MaxUploadBytes = n
		}
	}

	if raw := get("FILES_CHUNK_MAX_BYTES", ""); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1<<20 {
			errs = append(errs, fmt.Errorf("FILES_CHUNK_MAX_BYTES must be at least 1048576 (1 MiB), got %q", raw))
		} else {
			f.MaxChunkBytes = n
		}
	}

	if raw := get("FILES_SWEEP_INTERVAL", ""); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < time.Second {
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
