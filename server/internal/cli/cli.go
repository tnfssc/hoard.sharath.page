package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Exit codes. Agents branch on these; keep them stable.
const (
	ExitOK       = 0
	ExitFailure  = 1
	ExitUsage    = 2
	ExitInvalid  = 3
	ExitAuth     = 4
	ExitNotFound = 5
	ExitLimit    = 6
)

var Commands = map[string]bool{
	"login": true, "logout": true, "whoami": true, "upload": true, "files": true, "help": true,
}

const usageText = `hoard: self-hosted file & media host (and server: hoard serve)

Setup:
  hoard login --url <base-url> [--token hrd_...]   store server + API key (token also read from stdin)
  hoard logout                                     forget the stored key
  hoard whoami                                     show user, org and server

Files:
  hoard upload <file> [--name <name>] [--ttl 3d|never]
                                                   upload a file (auto-chunks >50 MiB); prints the URL
  hoard files [list]                               list active files
  hoard files delete <id>                          delete a file

Flags: --json prints one JSON document on stdout (errors too) for scripts.
Env:   HOARD_URL, HOARD_TOKEN override the stored login; HOARD_CONFIG sets the config file.
Exit:  0 ok, 1 failure, 2 usage, 3 invalid, 4 auth, 5 not found, 6 quota/size limit.
`

type Env struct {
	Stdout, Stderr io.Writer
	Stdin          io.Reader
	Getenv         func(string) string
	HTTP           *http.Client
	Version        string
}

func Main(args []string, env Env) int {
	if env.Getenv == nil {
		env.Getenv = os.Getenv
	}
	if env.HTTP == nil {
		env.HTTP = &http.Client{Timeout: 10 * time.Minute}
	}
	c := &ctx{Env: env}
	if err := c.run(args); err != nil {
		return c.fail(err)
	}
	return ExitOK
}

type ctx struct {
	Env
	json       bool
	urlFromEnv string
	warnedEnv  bool
}

type cliError struct {
	code int
	kind string
	msg  string
	hint string
}

func (e *cliError) Error() string { return e.msg }

func usageErr(format string, args ...any) error {
	return &cliError{code: ExitUsage, kind: "usage", msg: fmt.Sprintf(format, args...), hint: "run `hoard help`"}
}

func (c *ctx) fail(err error) int {
	var ce *cliError
	if !errors.As(err, &ce) {
		ce = &cliError{code: ExitFailure, kind: "error", msg: err.Error()}
	}
	if c.urlFromEnv != "" && ce.kind != "foreign_token" && (ce.kind == "network" || ce.kind == "unexpected_response" || ce.code == ExitAuth) {
		ce.hint = "HOARD_URL=" + c.urlFromEnv + " from the environment overrides the stored login; unset it if stale. " + ce.hint
	}
	if c.json {
		c.printJSON(map[string]any{"ok": false, "error": map[string]any{"code": ce.kind, "message": ce.msg, "hint": ce.hint}})
	} else {
		fmt.Fprintln(c.Stderr, "error:", ce.msg)
		if ce.hint != "" {
			fmt.Fprintln(c.Stderr, "hint: ", ce.hint)
		}
	}
	return ce.code
}

func (c *ctx) printJSON(v any) {
	enc := json.NewEncoder(c.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func (c *ctx) out(v any, human func(w io.Writer)) {
	if c.json {
		c.printJSON(v)
		return
	}
	human(c.Stdout)
}

func (c *ctx) run(args []string) error {
	var rest []string
	for _, a := range args {
		if a == "--json" {
			c.json = true
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "--help" || rest[0] == "-h" {
		fmt.Fprint(c.Stdout, usageText)
		return nil
	}
	cmd, args := rest[0], rest[1:]
	for _, a := range args {
		if a == "--help" || a == "-h" {
			fmt.Fprint(c.Stdout, usageText)
			return nil
		}
	}
	switch cmd {
	case "login":
		return c.login(args)
	case "logout":
		return c.logout(args)
	case "whoami":
		return c.whoami(args)
	case "upload":
		return c.upload(args)
	case "files":
		return c.filesCmd(args)
	}
	return usageErr("unknown command %q", cmd)
}

type flagSpec map[string]bool

func parseArgs(args []string, spec flagSpec) (map[string]string, []string, error) {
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
		takes, known := spec[name]
		if !known {
			return nil, nil, usageErr("unknown flag %s", a)
		}
		if takes && !hasVal {
			if i+1 >= len(args) {
				return nil, nil, usageErr("flag --%s needs a value", name)
			}
			i++
			val = args[i]
		}
		if !takes {
			if hasVal {
				return nil, nil, usageErr("flag --%s takes no value", name)
			}
			val = "true"
		}
		flags[name] = val
	}
	return flags, pos, nil
}

func wantArgs(pos []string, min, max int, usage string) error {
	if len(pos) < min || len(pos) > max {
		return usageErr("usage: hoard %s", usage)
	}
	return nil
}
