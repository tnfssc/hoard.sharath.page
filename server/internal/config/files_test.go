package config

import (
	"strings"
	"testing"
	"time"
)

func TestFilesDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Files.DefaultTTL != 72*time.Hour || cfg.Files.DefaultTTLSpec != "3d" {
		t.Fatalf("unexpected default TTL: %+v", cfg.Files)
	}
	if !cfg.Files.AllowNeverExpire || cfg.Files.MaxTTL != 0 {
		t.Fatalf("unexpected never-expire defaults: %+v", cfg.Files)
	}
	if cfg.Files.MaxUploadBytes != 5<<30 || cfg.Files.MaxChunkBytes != 95<<20 {
		t.Fatalf("unexpected size limits: %+v", cfg.Files)
	}
	if cfg.FilesBaseURL() != "http://localhost:3000" {
		t.Fatalf("FilesBaseURL = %q", cfg.FilesBaseURL())
	}
	if cfg.AppsEnabled {
		t.Fatalf("AppsEnabled should default to false (parked)")
	}
}

func TestFilesConfigCustom(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"BASE_URL":                 "https://hoard.sharath.page",
		"FILES_DEFAULT_TTL":        "never",
		"FILES_MAX_TTL":            "30d",
		"FILES_ALLOW_NEVER_EXPIRE": "true",
		"FILES_MAX_UPLOAD_BYTES":   "1073741824",
		"FILES_DOMAIN":             "f.sharath.page",
		"ENABLE_APPS":              "true",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Files.DefaultTTL != 0 || cfg.Files.DefaultTTLSpec != "never" {
		t.Fatalf("expected never default: %+v", cfg.Files)
	}
	if cfg.Files.MaxTTL != 30*24*time.Hour {
		t.Fatalf("MaxTTL = %v", cfg.Files.MaxTTL)
	}
	if cfg.FilesBaseURL() != "https://f.sharath.page" {
		t.Fatalf("FilesBaseURL = %q", cfg.FilesBaseURL())
	}
	if got := cfg.FileURL("abc123", "my video.mp4"); got != "https://f.sharath.page/f/abc123/my%20video.mp4" {
		t.Fatalf("FileURL = %q", got)
	}
	if !cfg.AppsEnabled {
		t.Fatalf("expected AppsEnabled=true")
	}
}

func TestFilesConfigValidation(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"FILES_DEFAULT_TTL": "bogus"}, "FILES_DEFAULT_TTL"},
		{map[string]string{"FILES_DEFAULT_TTL": "never", "FILES_ALLOW_NEVER_EXPIRE": "false"}, "FILES_DEFAULT_TTL"},
		{map[string]string{"FILES_DOMAIN": "https://f.example.com"}, "FILES_DOMAIN"},
		{map[string]string{"FILES_CHUNK_MAX_BYTES": "100"}, "FILES_CHUNK_MAX_BYTES"},
		{map[string]string{"ENABLE_APPS": "maybe"}, "ENABLE_APPS"},
	} {
		_, err := Load(env(tc.env))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Load(%v) = %v, want error mentioning %q", tc.env, err, tc.want)
		}
	}
}
