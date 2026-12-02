package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func relayEnv(extra map[string]string) map[string]string {
	m := map[string]string{
		"RELAY_HOSTNAME": "relay.example.com",
		"RELAY_TOKENS":   testToken + "=example.com,other.dev",
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestLoadRelayDefaults(t *testing.T) {
	r, err := LoadRelay(env(relayEnv(nil)))
	if err != nil {
		t.Fatal(err)
	}
	if r.Listen != ":443" || r.ControlListen != ":7443" || r.HTTPListen != ":80" || r.Hostname != "relay.example.com" {
		t.Fatalf("defaults: %+v", r)
	}
	if r.MaxStreams != 256 || r.IdleTimeout != 5*time.Minute || r.HelloTimeout != 5*time.Second || r.HelloMax != 64<<10 {
		t.Fatalf("limit defaults: %+v", r)
	}
	if len(r.Tokens) != 1 || r.Tokens[0].Suffixes[1] != "other.dev" {
		t.Fatalf("tokens: %+v", r.Tokens)
	}
}

func TestLoadRelayStaticCertNeedsNoHostname(t *testing.T) {
	r, err := LoadRelay(env(map[string]string{
		"RELAY_HOSTNAME": "", "RELAY_TLS_CERT": "/c.pem", "RELAY_TLS_KEY": "/k.pem",
		"RELAY_TOKENS": testToken + "=test", "RELAY_HTTP_LISTEN": "off",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if r.CertFile != "/c.pem" || r.HTTPListen != "" {
		t.Fatalf("%+v", r)
	}
}

func TestLoadRelayRejects(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want string
	}{
		"no hostname":      {map[string]string{"RELAY_HOSTNAME": ""}, "RELAY_HOSTNAME"},
		"bad hostname":     {map[string]string{"RELAY_HOSTNAME": "not a host"}, "RELAY_HOSTNAME"},
		"no tokens":        {map[string]string{"RELAY_TOKENS": ""}, "RELAY_TOKENS"},
		"short token":      {map[string]string{"RELAY_TOKENS": "tok=example.com"}, "32 characters"},
		"bad suffix":       {map[string]string{"RELAY_TOKENS": testToken + "=*.example.com"}, "not a hostname"},
		"duplicate token":  {map[string]string{"RELAY_TOKENS": testToken + "=a.test " + testToken + "=b.test"}, "twice"},
		"half static cert": {map[string]string{"RELAY_TLS_CERT": "/c.pem"}, "RELAY_TLS_KEY"},
		"bad listen":       {map[string]string{"RELAY_LISTEN": "443"}, "RELAY_LISTEN"},
		"bad max streams":  {map[string]string{"RELAY_MAX_STREAMS": "0"}, "RELAY_MAX_STREAMS"},
		"bad idle":         {map[string]string{"RELAY_IDLE_TIMEOUT": "soon"}, "RELAY_IDLE_TIMEOUT"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := LoadRelay(env(relayEnv(tc.env)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want mention of %q", err, tc.want)
			}
		})
	}
}

func TestRelayTokensFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens")
	body := "# relay grants\n" + testToken + "=example.com\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := LoadRelay(env(map[string]string{
		"RELAY_HOSTNAME": "relay.example.com", "RELAY_TOKENS": "", "RELAY_TOKENS_FILE": path,
	}))
	if err != nil || len(r.Tokens) != 1 {
		t.Fatalf("tokens=%+v err=%v", r.Tokens, err)
	}
	if _, err := LoadRelay(env(map[string]string{"RELAY_HOSTNAME": "x.example.com", "RELAY_TOKENS_FILE": filepath.Join(t.TempDir(), "missing")})); err == nil {
		t.Fatal("missing tokens file accepted")
	}
}
