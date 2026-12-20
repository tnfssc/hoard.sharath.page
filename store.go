package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	apiPrefix         = "/_hoard/api/v1"
	csrfHeader        = "X-Hoard-CSRF"
	apiKeyPrefix      = "hrd_"
	defaultChunkBytes = 50 << 20
	maxChunkCount     = 4096
	uploadSessionTTL  = 24 * time.Hour
	pbkdf2Iterations  = 210_000
	base62Alphabet    = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	errNotFound = errors.New("not found")
	errConflict = errors.New("conflict")
	dummyHash   = mustHashPassword("hoard-dummy-timing-guard-password")
)

type config struct {
	Addr             string
	BaseURL          string
	BaseScheme       string
	ControlHost      string
	FilesDomain      string
	DataDir          string
	SignupMode       string // closed (default) or open
	SessionTTL       time.Duration
	TrustedProxies   []netip.Prefix
	DefaultTTLSpec   string
	DefaultTTL       time.Duration
	MaxTTL           time.Duration
	AllowNeverExpire bool
	MaxUploadBytes   int64
	MaxChunkBytes    int64
	MaxStorageBytes  int64
}

func (c config) secure() bool { return c.BaseScheme == "https" }

func (c config) filesBaseURL() string {
	if c.FilesDomain != "" {
		return c.BaseScheme + "://" + c.FilesDomain
	}
	return c.BaseURL
}

func (c config) fileURL(id, filename string) string {
	return c.filesBaseURL() + "/f/" + id + "/" + url.PathEscape(filename)
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func loadConfig(getenv func(string) string) (config, error) {
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	port := get("PORT", "3000")
	addr := get("ADDR", ":"+port)
	rawBase := strings.TrimRight(get("BASE_URL", "http://localhost:"+port), "/")
	u, err := url.Parse(rawBase)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return config{}, fmt.Errorf("invalid BASE_URL %q", rawBase)
	}
	cfg := config{
		Addr:             addr,
		BaseURL:          u.Scheme + "://" + u.Host,
		BaseScheme:       u.Scheme,
		ControlHost:      strings.ToLower(u.Hostname()),
		FilesDomain:      strings.ToLower(strings.TrimSuffix(get("FILES_DOMAIN", ""), ".")),
		DataDir:          get("DATA_DIR", "./data"),
		SignupMode:       strings.ToLower(get("SIGNUP_MODE", "closed")),
		SessionTTL:       30 * 24 * time.Hour,
		DefaultTTLSpec:   strings.ToLower(get("FILES_DEFAULT_TTL", "3d")),
		AllowNeverExpire: strings.ToLower(get("FILES_ALLOW_NEVER_EXPIRE", "true")) != "false",
		MaxUploadBytes:   5 << 30,
		MaxChunkBytes:    95 << 20,
	}
	if cfg.SignupMode != "closed" && cfg.SignupMode != "open" {
		return config{}, fmt.Errorf("invalid SIGNUP_MODE %q (want closed or open)", cfg.SignupMode)
	}
	if v := get("SESSION_TTL", ""); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Hour {
			return config{}, fmt.Errorf("invalid SESSION_TTL %q", v)
		}
		cfg.SessionTTL = d
	}
	if v := get("TRUSTED_PROXIES", ""); v != "" {
		for _, tok := range strings.Split(v, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			if p, err := netip.ParsePrefix(tok); err == nil {
				cfg.TrustedProxies = append(cfg.TrustedProxies, p)
			} else if a, err := netip.ParseAddr(tok); err == nil {
				cfg.TrustedProxies = append(cfg.TrustedProxies, netip.PrefixFrom(a, a.BitLen()))
			} else {
				return config{}, fmt.Errorf("invalid TRUSTED_PROXIES entry %q", tok)
			}
		}
	}
	if v := get("FILES_MAX_TTL", ""); v != "" {
		d, err := parseTTL(v)
		if err != nil || d == 0 {
			return config{}, fmt.Errorf("invalid FILES_MAX_TTL %q", v)
		}
		cfg.MaxTTL = d
	}
	d, err := parseTTL(cfg.DefaultTTLSpec)
	if err != nil {
		return config{}, fmt.Errorf("invalid FILES_DEFAULT_TTL %q", cfg.DefaultTTLSpec)
	}
	if d == 0 && !cfg.AllowNeverExpire {
		return config{}, errors.New("FILES_DEFAULT_TTL=never requires FILES_ALLOW_NEVER_EXPIRE=true")
	}
	if d > 0 && cfg.MaxTTL > 0 && d > cfg.MaxTTL {
		return config{}, errors.New("FILES_DEFAULT_TTL exceeds FILES_MAX_TTL")
	}
	cfg.DefaultTTL = d
	for _, item := range []struct {
		name string
		dst  *int64
		min  int64
	}{
		{"FILES_MAX_UPLOAD_BYTES", &cfg.MaxUploadBytes, 1},
		{"FILES_CHUNK_MAX_BYTES", &cfg.MaxChunkBytes, 1},
		{"MAX_STORAGE_BYTES", &cfg.MaxStorageBytes, 0},
	} {
		if v := get(item.name, ""); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < item.min {
				return config{}, fmt.Errorf("invalid %s %q", item.name, v)
			}
			*item.dst = n
		}
	}
	if cfg.MaxChunkBytes > cfg.MaxUploadBytes {
		cfg.MaxChunkBytes = cfg.MaxUploadBytes
	}
	return cfg, nil
}

func parseTTL(spec string) (time.Duration, error) {
	s := strings.ToLower(strings.TrimSpace(spec))
	if s == "never" {
		return 0, nil
	}
	if len(s) >= 2 && s[len(s)-1] == 'd' {
		days, err := strconv.Atoi(s[:len(s)-1])
		if err != nil || days <= 0 || days > 3650 {
			return 0, fmt.Errorf("invalid duration %q", spec)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid duration %q", spec)
	}
	return d, nil
}

func formatTTL(d time.Duration) string {
	if d <= 0 {
		return "never"
	}
	if d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return fmt.Sprintf("%ds", max(1, int(d/time.Second)))
}

// --- Crypto & Auth helpers (100% Go stdlib) ---

func hashPassword(pw string) (string, error) {
	if len(pw) < 8 || len(pw) > 1024 {
		return "", errors.New("Password must be 8 to 1024 characters.")
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	dk, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2$%d$%s$%s", pbkdf2Iterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(dk)), nil
}

func mustHashPassword(pw string) string {
	h, err := hashPassword(pw)
	if err != nil {
		panic(err)
	}
	return h
}

func verifyPassword(encoded, pw string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 10_000 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func newID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func randomFileID() string {
	const limit = 256 - (256 % 62)
	out := make([]byte, 0, 10)
	var buf [32]byte
	for len(out) < 10 {
		_, _ = rand.Read(buf[:])
		for _, b := range buf {
			if int(b) < limit {
				out = append(out, base62Alphabet[int(b)%62])
				if len(out) == 10 {
					break
				}
			}
		}
	}
	return string(out)
}

func parseBearer(hdr string) (string, bool) {
	if !strings.HasPrefix(hdr, "Bearer ") {
		return "", false
	}
	tok := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	return tok, strings.HasPrefix(tok, apiKeyPrefix) && len(tok) > len(apiKeyPrefix)+12
}

type rateLimiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	entries map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *rateLimiter {
	return &rateLimiter{max: max, window: window, entries: map[string][]time.Time{}}
}

func (l *rateLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := now.Add(-l.window)
	ts := l.entries[key]
	kept := ts[:0]
	for _, t := range ts {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.entries[key] = kept
		return false
	}
	l.entries[key] = append(kept, now)
	return true
}

func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host := hostOnly(r.RemoteAddr)
	if len(trusted) > 0 {
		if a, err := netip.ParseAddr(host); err == nil {
			for _, p := range trusted {
				if p.Contains(a) {
					if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
						first, _, _ := strings.Cut(xff, ",")
						if ip := strings.TrimSpace(first); ip != "" {
							return ip
						}
					}
					break
				}
			}
		}
	}
	return host
}

func hostOnly(hp string) string {
	hp = strings.TrimSpace(hp)
	if strings.HasPrefix(hp, "[") {
		if i := strings.IndexByte(hp, ']'); i > 0 {
			return strings.ToLower(hp[1:i])
		}
	}
	if h, _, ok := strings.Cut(hp, ":"); ok && strings.Count(hp, ":") == 1 {
		return strings.ToLower(h)
	}
	return strings.ToLower(hp)
}

// --- Atomic JSON State Store (zero SQLite, zero CGO, zero deps) ---

type userRecord struct {
	ID             string `json:"id"`
	Email          string `json:"email"`
	Name           string `json:"name"`
	PasswordHash   string `json:"passwordHash"`
	DefaultFileTTL string `json:"defaultFileTtl"`
	CreatedAt      int64  `json:"createdAt"`
}

type userView struct {
	ID             string `json:"id"`
	Email          string `json:"email"`
	Name           string `json:"name"`
	DefaultFileTTL string `json:"defaultFileTtl"`
}

func (u userRecord) view() userView {
	return userView{ID: u.ID, Email: u.Email, Name: u.Name, DefaultFileTTL: u.DefaultFileTTL}
}

type sessionRecord struct {
	ID        string `json:"id"`
	UserID    string `json:"userId"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

type apiKeyRecord struct {
	ID         string `json:"id"`
	UserID     string `json:"userId"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	KeyHash    string `json:"keyHash"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt *int64 `json:"lastUsedAt"`
}

type apiKeyView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt *int64 `json:"lastUsedAt"`
}

type fileRecord struct {
	ID          string `json:"id"`
	UserID      string `json:"userId,omitempty"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ExpiresAt   *int64 `json:"expiresAt"`
	CreatedAt   int64  `json:"createdAt"`
	URL         string `json:"url,omitempty"`
}

type stateData struct {
	Users    map[string]userRecord    `json:"users"`
	Sessions map[string]sessionRecord `json:"sessions"`
	APIKeys  map[string]apiKeyRecord  `json:"apiKeys"`
	Files    map[string]fileRecord    `json:"files"`
}

type store struct {
	mu   sync.RWMutex
	path string
	data stateData
}

func openStore(dataDir string) (*store, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	s := &store{
		path: filepath.Join(dataDir, "state.json"),
		data: stateData{
			Users:    map[string]userRecord{},
			Sessions: map[string]sessionRecord{},
			APIKeys:  map[string]apiKeyRecord{},
			Files:    map[string]fileRecord{},
		},
	}
	raw, err := os.ReadFile(s.path)
	if err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &s.data); err != nil {
			return nil, fmt.Errorf("corrupt %s: %w", s.path, err)
		}
		if s.data.Users == nil {
			s.data.Users = map[string]userRecord{}
		}
		if s.data.Sessions == nil {
			s.data.Sessions = map[string]sessionRecord{}
		}
		if s.data.APIKeys == nil {
			s.data.APIKeys = map[string]apiKeyRecord{}
		}
		if s.data.Files == nil {
			s.data.Files = map[string]fileRecord{}
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

func (s *store) read(fn func(d *stateData)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(&s.data)
}

func (s *store) write(fn func(d *stateData) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.data); err != nil {
		return err
	}
	return s.persistLocked()
}

func (s *store) persistLocked() error {
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, s.path)
}

func (s *store) storageUsedLocked(userID string, nowMs int64) int64 {
	var used int64
	for _, f := range s.data.Files {
		if f.UserID == userID && (f.ExpiresAt == nil || *f.ExpiresAt > nowMs) {
			used += f.Size
		}
	}
	return used
}

func (s *store) listFiles(userID string, nowMs int64, urlFn func(id, name string) string) ([]fileRecord, int64) {
	var out []fileRecord
	var used int64
	s.read(func(d *stateData) {
		for _, f := range d.Files {
			if f.UserID == userID && (f.ExpiresAt == nil || *f.ExpiresAt > nowMs) {
				cp := f
				cp.UserID = ""
				cp.URL = urlFn(f.ID, f.Filename)
				out = append(out, cp)
				used += f.Size
			}
		}
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ID > out[j].ID
	})
	if out == nil {
		out = []fileRecord{}
	}
	return out, used
}
