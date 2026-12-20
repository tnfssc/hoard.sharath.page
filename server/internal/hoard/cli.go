package hoard

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var CLICommands = map[string]bool{
	"login": true, "logout": true, "whoami": true, "upload": true, "files": true, "help": true,
}

const cliUsage = `hoard: self-hosted file & media host (server: hoard serve)

Setup:
  hoard login --url <base-url> [--token hrd_...]   store server + API key (or pipe token on stdin)
  hoard logout                                     forget stored key
  hoard whoami                                     show account and server

Files:
  hoard upload <file> [--name <name>] [--ttl 3d|never]
                                                   upload a file (auto-chunks >50 MiB); prints URL
  hoard files [list]                               list active files
  hoard files delete <id>                          delete a file

Flags: --json prints JSON output. Env: HOARD_URL, HOARD_TOKEN, HOARD_CONFIG.
`

type CLIEnv struct {
	Stdout, Stderr io.Writer
	Stdin          io.Reader
	Getenv         func(string) string
	HTTP           *http.Client
	Version        string
}

type cliConfig struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

type cliCtx struct {
	CLIEnv
	asJSON bool
}

func RunCLI(args []string, env CLIEnv) int {
	if env.Getenv == nil {
		env.Getenv = os.Getenv
	}
	if env.HTTP == nil {
		env.HTTP = &http.Client{Timeout: 10 * time.Minute}
	}
	c := &cliCtx{CLIEnv: env}
	if err := c.run(args); err != nil {
		if c.asJSON {
			_ = json.NewEncoder(c.Stdout).Encode(map[string]any{"ok": false, "error": err.Error()})
		} else {
			fmt.Fprintln(c.Stderr, "error:", err)
		}
		return 1
	}
	return 0
}

func (c *cliCtx) out(v any, human func(io.Writer)) {
	if c.asJSON {
		enc := json.NewEncoder(c.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(v)
		return
	}
	human(c.Stdout)
}

func (c *cliCtx) run(args []string) error {
	var rest []string
	for _, a := range args {
		if a == "--json" {
			c.asJSON = true
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		fmt.Fprint(c.Stdout, cliUsage)
		return nil
	}
	switch rest[0] {
	case "login":
		return c.cmdLogin(rest[1:])
	case "logout":
		p, err := c.cfgPath()
		if err != nil {
			return err
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		c.out(map[string]any{"ok": true}, func(w io.Writer) { fmt.Fprintf(w, "Removed %s\n", p) })
		return nil
	case "whoami":
		cfg, err := c.loadCfg()
		if err != nil {
			return err
		}
		var res struct {
			User *User `json:"user"`
		}
		if err := c.apiCall(cfg, "GET", "/me", nil, "", -1, &res); err != nil {
			return err
		}
		if res.User == nil {
			return errors.New("server rejected API key")
		}
		c.out(map[string]any{"ok": true, "url": cfg.URL, "user": res.User}, func(w io.Writer) {
			fmt.Fprintf(w, "%s on %s\n", res.User.Email, cfg.URL)
		})
		return nil
	case "upload":
		return c.cmdUpload(rest[1:])
	case "files":
		return c.cmdFiles(rest[1:])
	}
	return fmt.Errorf("unknown command %q (run `hoard help`)", rest[0])
}

func (c *cliCtx) cfgPath() (string, error) {
	if p := c.Getenv("HOARD_CONFIG"); p != "" {
		return p, nil
	}
	dir := c.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home := c.Getenv("HOME")
		if home == "" {
			var err error
			home, err = os.UserHomeDir()
			if err != nil {
				return "", err
			}
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "hoard", "config.json"), nil
}

func (c *cliCtx) loadCfg() (cliConfig, error) {
	var cfg cliConfig
	if p, err := c.cfgPath(); err == nil {
		if b, rerr := os.ReadFile(p); rerr == nil {
			_ = json.Unmarshal(b, &cfg)
		} else if !errors.Is(rerr, fs.ErrNotExist) {
			return cfg, rerr
		}
	}
	if u := strings.TrimSpace(c.Getenv("HOARD_URL")); u != "" {
		cfg.URL = u
	}
	if t := strings.TrimSpace(c.Getenv("HOARD_TOKEN")); t != "" {
		cfg.Token = t
	}
	if cfg.URL == "" || cfg.Token == "" {
		return cfg, errors.New("not logged in: run `hoard login --url <url> --token hrd_...` or set HOARD_URL/HOARD_TOKEN")
	}
	u, err := normalizeBaseURL(cfg.URL)
	if err != nil {
		return cfg, err
	}
	cfg.URL = u
	return cfg, nil
}

func normalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid server URL %q", raw)
	}
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), APIPrefix)
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimSuffix(u.String(), "/"), nil
}

func parseFlags(args []string, takesVal map[string]bool) (map[string]string, []string, error) {
	flags := map[string]string{}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		val, hasVal := "", false
		if k, v, ok := strings.Cut(name, "="); ok {
			name, val, hasVal = k, v, true
		}
		wantVal, known := takesVal[name]
		if !known {
			return nil, nil, fmt.Errorf("unknown flag %s", a)
		}
		if wantVal && !hasVal {
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("flag --%s needs a value", name)
			}
			i++
			val = args[i]
		}
		flags[name] = val
	}
	return flags, pos, nil
}

func (c *cliCtx) apiCall(cfg cliConfig, method, p string, body io.Reader, ctype string, size int64, out any) error {
	req, err := http.NewRequest(method, cfg.URL+APIPrefix+p, body)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Accept", "application/json")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var env struct {
			Error *apiError `json:"error"`
		}
		if json.Unmarshal(data, &env) == nil && env.Error != nil {
			return errors.New(env.Error.Message)
		}
		return fmt.Errorf("HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (c *cliCtx) apiJSON(cfg cliConfig, method, p string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.apiCall(cfg, method, p, bytes.NewReader(b), "application/json", int64(len(b)), out)
}

func (c *cliCtx) cmdLogin(args []string) error {
	f, pos, err := parseFlags(args, map[string]bool{"url": true, "token": true})
	if err != nil {
		return err
	}
	rawURL := f["url"]
	if rawURL == "" && len(pos) == 1 {
		rawURL = pos[0]
	}
	if rawURL == "" {
		rawURL = c.Getenv("HOARD_URL")
	}
	if rawURL == "" {
		return errors.New("usage: hoard login --url <base-url> [--token hrd_...]")
	}
	base, err := normalizeBaseURL(rawURL)
	if err != nil {
		return err
	}
	tok := f["token"]
	if tok == "" && c.Stdin != nil {
		line, _ := bufio.NewReader(c.Stdin).ReadString('\n')
		tok = line
	}
	if strings.TrimSpace(tok) == "" {
		tok = c.Getenv("HOARD_TOKEN")
	}
	tok = strings.TrimSpace(tok)
	if !strings.HasPrefix(tok, APIKeyPrefix) {
		return errors.New("API key must start with hrd_")
	}
	cfg := cliConfig{URL: base, Token: tok}
	var res struct {
		User *User `json:"user"`
	}
	if err := c.apiCall(cfg, "GET", "/me", nil, "", -1, &res); err != nil {
		return err
	}
	if res.User == nil {
		return errors.New("server rejected API key")
	}
	p, err := c.cfgPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(p, append(b, '\n'), 0o600); err != nil {
		return err
	}
	c.out(map[string]any{"ok": true, "url": base, "email": res.User.Email}, func(w io.Writer) {
		fmt.Fprintf(w, "Logged in to %s as %s\n", base, res.User.Email)
	})
	return nil
}

func (c *cliCtx) cmdUpload(args []string) error {
	f, pos, err := parseFlags(args, map[string]bool{"ttl": true, "name": true})
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: hoard upload <file> [--name <name>] [--ttl <duration|never>]")
	}
	fp, err := os.Open(pos[0])
	if err != nil {
		return err
	}
	defer fp.Close()
	info, err := fp.Stat()
	if err != nil || info.IsDir() {
		return fmt.Errorf("%s is not a readable file", pos[0])
	}
	name := f["name"]
	if name == "" {
		name = filepath.Base(pos[0])
	}
	cfg, err := c.loadCfg()
	if err != nil {
		return err
	}
	var res struct {
		File File `json:"file"`
	}
	if info.Size() <= DefaultChunkSizeBytes {
		ep := "/files/upload/" + url.PathEscape(name)
		if f["ttl"] != "" {
			ep += "?ttl=" + url.QueryEscape(f["ttl"])
		}
		if err := c.apiCall(cfg, "PUT", ep, fp, "application/octet-stream", info.Size(), &res); err != nil {
			return err
		}
	} else {
		var initRes struct {
			UploadID  string `json:"uploadId"`
			ChunkSize int64  `json:"chunkSize"`
		}
		if err := c.apiJSON(cfg, "POST", "/files/uploads", map[string]any{"filename": name, "size": info.Size(), "ttl": f["ttl"]}, &initRes); err != nil {
			return err
		}
		cs := min(int64(DefaultChunkSizeBytes), initRes.ChunkSize)
		if cs <= 0 {
			cs = DefaultChunkSizeBytes
		}
		chunks := int((info.Size() + cs - 1) / cs)
		for i := 0; i < chunks; i++ {
			off := int64(i) * cs
			n := min(cs, info.Size()-off)
			ep := fmt.Sprintf("/files/uploads/%s/chunks/%d", initRes.UploadID, i)
			if err := c.apiCall(cfg, "PUT", ep, io.NewSectionReader(fp, off, n), "application/octet-stream", n, nil); err != nil {
				_ = c.apiCall(cfg, "DELETE", "/files/uploads/"+initRes.UploadID, nil, "", -1, nil)
				return err
			}
		}
		if err := c.apiJSON(cfg, "POST", "/files/uploads/"+initRes.UploadID+"/complete", map[string]any{"chunks": chunks}, &res); err != nil {
			return err
		}
	}
	c.out(res.File, func(w io.Writer) { fmt.Fprintln(w, res.File.URL) })
	return nil
}

func (c *cliCtx) cmdFiles(args []string) error {
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	cfg, err := c.loadCfg()
	if err != nil {
		return err
	}
	switch sub {
	case "list":
		var res struct {
			Files []File `json:"files"`
		}
		if err := c.apiCall(cfg, "GET", "/files", nil, "", -1, &res); err != nil {
			return err
		}
		c.out(res, func(w io.Writer) {
			if len(res.Files) == 0 {
				fmt.Fprintln(w, "No files.")
				return
			}
			for _, f := range res.Files {
				exp := "never"
				if f.ExpiresAt != nil {
					exp = time.UnixMilli(*f.ExpiresAt).UTC().Format(time.RFC3339)
				}
				fmt.Fprintf(w, "%s\t%d\t%s\t%s\n", f.ID, f.Size, exp, f.URL)
			}
		})
		return nil
	case "delete", "rm":
		if len(args) != 1 {
			return errors.New("usage: hoard files delete <id>")
		}
		if err := c.apiCall(cfg, "DELETE", "/files/"+url.PathEscape(args[0]), nil, "", -1, nil); err != nil {
			return err
		}
		c.out(map[string]any{"deleted": args[0]}, func(w io.Writer) { fmt.Fprintf(w, "Deleted %s\n", args[0]) })
		return nil
	}
	return errors.New("usage: hoard files [list|delete <id>]")
}
