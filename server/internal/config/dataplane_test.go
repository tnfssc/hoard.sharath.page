package config

import (
	"strings"
	"testing"
	"time"
)

func TestAppHosts(t *testing.T) {
	cfg, err := Load(func(k string) string {
		return map[string]string{"BASE_URL": "https://hoard.example.com:8443", "APPS_DOMAIN": "example.com"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.AppURL("todo", "acme"); got != "https://todo.acme.example.com:8443/" {
		t.Fatalf("AppURL = %q", got)
	}
	for host, want := range map[string][2]string{
		"todo.acme.example.com":   {"todo", "acme"},
		"acme.example.com":        {},
		"example.com":             {},
		"a.todo.acme.example.com": {},
		".acme.example.com":       {},
		"todo..example.com":       {},
		"todo.acme.example.org":   {},
		"todo.acmeexample.com":    {},
	} {
		label, org, ok := cfg.ParseAppHost(host)
		if ok != (want[0] != "") || label != want[0] || org != want[1] {
			t.Errorf("ParseAppHost(%q) = %q, %q, %v; want %v", host, label, org, ok, want)
		}
	}
	// The control host is hoard.example.com: org "hoard" would own it.
	if !cfg.ReservedOrg("hoard") || cfg.ReservedOrg("acme") || cfg.ReservedOrg("oard") {
		t.Fatal("ReservedOrg")
	}
	cfg.ControlHost = "console.acme.example.com"
	if !cfg.ReservedOrg("acme") || !cfg.ReservedApp("console", "acme") || cfg.ReservedApp("todo", "acme") {
		t.Fatal("ReservedOrg/ReservedApp below an org")
	}
	cfg.AppsDomain = ""
	if cfg.AppURL("todo", "acme") != "" || cfg.ReservedOrg("hoard") {
		t.Fatal("hosting off")
	}
	if _, _, ok := cfg.ParseAppHost("todo.acme.example.com"); ok {
		t.Fatal("parsed with hosting off")
	}
	for _, bad := range []string{"a..b", "-a.com", "a_b.com", strings.Repeat("a", 64) + ".com", strings.Repeat("abcdefghi.", 18) + "com"} {
		if _, err := Load(func(k string) string { return map[string]string{"APPS_DOMAIN": bad}[k] }); err == nil {
			t.Errorf("APPS_DOMAIN %q accepted", bad)
		}
	}
}

func TestDataPlaneDefaults(t *testing.T) {
	load := func(env map[string]string) (Config, error) {
		return Load(func(k string) string { return env[k] })
	}
	cfg, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppsDomain != "hoard.localhost" || cfg.ControlHost != "localhost" || cfg.FnMemoryMB != 128 || cfg.FnWallTimeout != 30*time.Second || !cfg.FnSandboxRequired {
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
	if cfg, err := load(map[string]string{"FN_SANDBOX": "Optional"}); err != nil || cfg.FnSandboxRequired {
		t.Fatalf("FN_SANDBOX=optional: %+v %v", cfg.DataPlane, err)
	}
	for _, bad := range []map[string]string{
		{"APPS_DOMAIN": "https://x.com"},
		{"CONTROL_HOST": "x.com:80"},
		{"FN_MEMORY_MB": "1"},
		{"FN_WALL_TIMEOUT": "1ms"},
		{"TRUSTED_PROXIES": "nope"},
		{"FN_SANDBOX": "off"},
	} {
		if _, err := load(bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestTrustedProxies(t *testing.T) {
	cfg, err := Load(func(k string) string {
		return map[string]string{"TRUSTED_PROXIES": "127.0.0.1, 172.16.0.0/12 ,::1"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]bool{
		"127.0.0.1:5000": true, "172.20.1.2:80": true, "[::1]:9": true, "[::ffff:127.0.0.1]:1": true,
		"10.0.0.1:80": false, "garbage": false,
	} {
		if got := cfg.TrustedPeer(addr); got != want {
			t.Errorf("TrustedPeer(%q) = %v, want %v", addr, got, want)
		}
	}
	if c, _ := Load(func(string) string { return "" }); c.TrustedPeer("127.0.0.1:1") {
		t.Error("no proxies configured but peer trusted")
	}
}
