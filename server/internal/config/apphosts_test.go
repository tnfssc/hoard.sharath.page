package config

import (
	"strings"
	"testing"
)

func loadHosts(t *testing.T, env map[string]string) Config {
	t.Helper()
	cfg, err := Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func checkParse(t *testing.T, cfg Config, cases map[string][2]string) {
	t.Helper()
	for host, want := range cases {
		label, org, ok := cfg.ParseAppHost(host)
		if ok != (want[0] != "") || label != want[0] || org != want[1] {
			t.Errorf("%s ParseAppHost(%q) = %q, %q, %v; want %v", cfg.HostScheme, host, label, org, ok, want)
		}
		if ok && cfg.AppHost(label, org) != host {
			t.Errorf("%s AppHost(%q, %q) = %q, want %q", cfg.HostScheme, label, org, cfg.AppHost(label, org), host)
		}
	}
}

func TestNestedAppHosts(t *testing.T) {
	cfg := loadHosts(t, map[string]string{"BASE_URL": "https://hoard.example.com:8443", "APPS_DOMAIN": "example.com"})
	if cfg.HostScheme != SchemeNested {
		t.Fatalf("default scheme %q", cfg.HostScheme)
	}
	if got := cfg.AppURL("todo", "acme"); got != "https://todo.acme.example.com:8443/" {
		t.Fatalf("AppURL = %q", got)
	}
	checkParse(t, cfg, map[string][2]string{
		"todo.acme.example.com":        {"todo", "acme"},
		"todo-x.acme-labs.example.com": {"todo-x", "acme-labs"},
		"acme.example.com":             {},
		"todo--acme.example.com":       {},
		"example.com":                  {},
		"a.todo.acme.example.com":      {},
		".acme.example.com":            {},
		"todo..example.com":            {},
		"todo.acme.example.org":        {},
		"todo.acmeexample.com":         {},
	})
	// Panel and apps share example.com; the control host is hoard.example.com,
	// so an org "hoard" would own it.
	if !cfg.ReservedOrg("hoard") || cfg.ReservedOrg("acme") || cfg.ReservedOrg("oard") {
		t.Fatal("ReservedOrg")
	}
	cfg.ControlHost = "console.acme.example.com"
	if !cfg.ReservedOrg("acme") || cfg.AppHostProblem("console", "acme") == "" || cfg.AppHostProblem("todo", "acme") != "" {
		t.Fatal("control host below an org")
	}
	// Nested labels are separate DNS labels; 40 + 40 fits.
	if p := cfg.AppHostProblem(strings.Repeat("a", 40), strings.Repeat("b", 40)); p != "" {
		t.Fatal(p)
	}
	cfg.AppsDomain = ""
	if cfg.AppURL("todo", "acme") != "" || cfg.ReservedOrg("hoard") || cfg.AppHostProblem("hoard", "x") != "" {
		t.Fatal("hosting off")
	}
	if _, _, ok := cfg.ParseAppHost("todo.acme.example.com"); ok {
		t.Fatal("parsed with hosting off")
	}
}

func TestFlatAppHosts(t *testing.T) {
	cfg := loadHosts(t, map[string]string{"BASE_URL": "http://localhost:3000", "HOSTNAME_SCHEME": "Flat"})
	if cfg.HostScheme != SchemeFlat {
		t.Fatalf("scheme %q", cfg.HostScheme)
	}
	if got := cfg.AppURL("todo", "acme"); got != "http://todo--acme.hoard.localhost:3000/" {
		t.Fatalf("AppURL = %q", got)
	}
	checkParse(t, cfg, map[string][2]string{
		"todo--acme.hoard.localhost":        {"todo", "acme"},
		"todo-x--acme-labs.hoard.localhost": {"todo-x", "acme-labs"},
		"todo.acme.hoard.localhost":         {},
		"todo-acme.hoard.localhost":         {},
		"todo--acme--x.hoard.localhost":     {},
		"--acme.hoard.localhost":            {},
		"todo--.hoard.localhost":            {},
		"a.todo--acme.hoard.localhost":      {},
		"hoard.localhost":                   {},
	})
	// Orgs have no name of their own in the flat scheme.
	cfg.ControlHost = "hoard.hoard.localhost"
	if cfg.ReservedOrg("hoard") {
		t.Fatal("ReservedOrg in flat scheme")
	}
	cfg.ControlHost = "console--acme.hoard.localhost"
	if cfg.AppHostProblem("console", "acme") == "" || cfg.AppHostProblem("todo", "acme") != "" {
		t.Fatal("control host as a flat app host")
	}
	// label--org must fit one 63-character DNS label.
	org := strings.Repeat("b", 40)
	if p := cfg.AppHostProblem(strings.Repeat("a", 21), org); p != "" {
		t.Fatal(p)
	}
	if p := cfg.AppHostProblem(strings.Repeat("a", 22), org); !strings.Contains(p, "at most 21 characters") {
		t.Fatalf("too long: %q", p)
	}
}

func TestHostConfigErrors(t *testing.T) {
	for _, env := range []map[string]string{
		{"HOSTNAME_SCHEME": "dotted"},
		{"APPS_DOMAIN": "a..b"},
		{"APPS_DOMAIN": "-a.com"},
		{"APPS_DOMAIN": "a_b.com"},
		{"APPS_DOMAIN": strings.Repeat("a", 64) + ".com"},
		{"APPS_DOMAIN": strings.Repeat("abcdefghi.", 18) + "com"},
	} {
		if _, err := Load(func(k string) string { return env[k] }); err == nil {
			t.Errorf("accepted %v", env)
		}
	}
}
