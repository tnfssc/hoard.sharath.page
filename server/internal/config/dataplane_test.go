package config

import (
	"testing"
	"time"
)

func TestDataPlaneDefaults(t *testing.T) {
	load := func(env map[string]string) (Config, error) {
		return Load(func(k string) string { return env[k] })
	}
	cfg, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppsDomain != "hoard.localhost" || cfg.ControlHost != "localhost" || cfg.FnMemoryMB != 128 || cfg.FnWallTimeout != 30*time.Second {
		t.Fatalf("dev defaults: %+v", cfg.DataPlane)
	}
	cfg, err = load(map[string]string{"BASE_URL": "https://hoard.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppsDomain != "" || cfg.ControlHost != "hoard.example.com" {
		t.Fatalf("prod defaults: %+v", cfg.DataPlane)
	}
	cfg, err = load(map[string]string{"BASE_URL": "https://hoard.example.com", "APPS_DOMAIN": "Apps.Example.com.", "CONTROL_HOST": "Console.Example.com"})
	if err != nil || cfg.AppsDomain != "apps.example.com" || cfg.ControlHost != "console.example.com" {
		t.Fatalf("explicit: %+v %v", cfg.DataPlane, err)
	}
	for _, bad := range []map[string]string{
		{"APPS_DOMAIN": "https://x.com"},
		{"CONTROL_HOST": "x.com:80"},
		{"FN_MEMORY_MB": "1"},
		{"FN_WALL_TIMEOUT": "1ms"},
	} {
		if _, err := load(bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}
