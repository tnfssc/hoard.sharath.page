package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Config is the stored login. The file is 0600 in a 0700 directory because
// the token is an org API key.
type Config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func (c *ctx) configPath() (string, error) {
	if p := c.Getenv("HOARD_CONFIG"); p != "" {
		return p, nil
	}
	dir := c.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home := c.Getenv("HOME")
		if home == "" {
			h, err := os.UserHomeDir()
			if err != nil {
				return "", errors.New("cannot find a home directory for the config file; set HOARD_CONFIG or HOARD_URL/HOARD_TOKEN")
			}
			home = h
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "hoard", "config.json"), nil
}

func (c *ctx) readConfig() (Config, error) {
	var cfg Config
	p, err := c.configPath()
	if err != nil {
		return cfg, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, &cliError{code: ExitFailure, kind: "config", msg: "config file " + p + " is not valid JSON", hint: "run `hoard login` again"}
	}
	return cfg, nil
}

func (c *ctx) writeConfig(cfg Config) (string, error) {
	p, err := c.configPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return "", err
	}
	return p, os.Rename(tmp, p)
}

// loadConfig merges the stored login with HOARD_URL / HOARD_TOKEN.
func (c *ctx) loadConfig() (Config, error) {
	cfg, err := c.readConfig()
	if err != nil {
		return cfg, err
	}
	envURL := strings.TrimSpace(c.Getenv("HOARD_URL"))
	envTok := strings.TrimSpace(c.Getenv("HOARD_TOKEN"))
	// The old hoard file host used HOARD_URL/HOARD_TOKEN too (with JWT
	// tokens), and agents' shells re-export them on every command. A non-hrd_
	// token means both variables belong to that host: ignore them when there
	// is a stored login, refuse otherwise.
	if envTok != "" && !strings.HasPrefix(envTok, "hrd_") {
		if cfg.URL == "" || cfg.Token == "" {
			return cfg, &cliError{code: ExitAuth, kind: "foreign_token",
				msg:  "HOARD_TOKEN in the environment is not a hoard API key (those start with hrd_); it is probably for the old hoard file host",
				hint: "run hoard login (a stored login wins over these variables), or set HOARD_URL/HOARD_TOKEN to the new server's URL and an hrd_ key"}
		}
		if !c.warnedEnv {
			c.warnedEnv = true
			fmt.Fprintln(c.Stderr, "note: ignoring HOARD_URL/HOARD_TOKEN from the environment (not an hrd_ key, likely the old file host); using the stored login")
		}
		envURL, envTok = "", ""
	}
	if envURL != "" {
		if envURL != cfg.URL {
			c.urlFromEnv = envURL
		}
		cfg.URL = envURL
	}
	if envTok != "" {
		cfg.Token = envTok
	}
	if cfg.URL == "" || cfg.Token == "" {
		return cfg, &cliError{code: ExitAuth, kind: "not_logged_in", msg: "not logged in to a hoard server",
			hint: "create an API key in the hoard console (API keys page), then run: hoard login --url https://<your-hoard> --token hrd_... (or set HOARD_URL and HOARD_TOKEN)"}
	}
	u, err := normalizeURL(cfg.URL)
	if err != nil {
		return cfg, err
	}
	cfg.URL = u
	return cfg, nil
}

// normalizeURL accepts "hoard.example.com" or a full URL and returns
// scheme://host[/path] without a trailing slash.
func normalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", usageErr("server URL must look like https://hoard.example.com, got %q", raw)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.Path = strings.TrimSuffix(u.Path, "/_hoard/api/v1")
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimSuffix(u.String(), "/"), nil
}
