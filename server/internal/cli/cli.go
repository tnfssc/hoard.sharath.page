// Package cli is hoard's client side: `hoard login`, `hoard deploy` and
// friends, built into the same binary as the server. It talks to the core
// API with an org API key, validates app bundles with the same rules the
// server applies, and prints human output or (with --json) one JSON
// document on stdout for agents.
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
	ExitFailure  = 1 // server error, network, anything else
	ExitUsage    = 2 // bad arguments
	ExitInvalid  = 3 // bundle or file failed validation (locally or on the server)
	ExitAuth     = 4 // not logged in, key rejected, or role not allowed
	ExitNotFound = 5 // app, deployment or file doesn't exist
	ExitLimit    = 6 // quota or size limit
	ExitConflict = 7 // label taken
)

// Commands lists the subcommands this package handles, for cmd/hoard's dispatch.
var Commands = map[string]bool{
	"login": true, "logout": true, "whoami": true, "upload": true, "files": true,
	"apps": true, "deploy": true, "validate": true,
	"put": true, "rm": true, "rollback": true, "deployments": true, "usage": true, "access": true, "logs": true, "help": true,
}

const usageText = `hoard: self-hosted file host (and server: hoard serve)

Setup:
  hoard login --url <base-url> [--token hrd_...]   store server + API key (token also read from stdin)
  hoard logout                                     forget the stored key
  hoard whoami                                     show user, org and server

Files:
  hoard upload <file> [--name <name>] [--ttl 3d|never]
                                                   upload a file (auto-chunks >50 MiB); prints the URL
  hoard files [list]                               list active files
  hoard files delete <id>                          delete a file

Apps (when ENABLE_APPS=true):
  hoard validate <dir|bundle>                      check an app without deploying
  hoard deploy <dir|bundle> [--app <label>] [--create] [--name <name>]
                                                   validate, upload, activate; prints the URL
  hoard put <app> <path> <file|->                  replace or add one file (new deployment)
  hoard rm <app> <path>                            remove one file (new deployment)
  hoard rollback <app> [<deployment-id>]           serve the previous (or given) deployment
  hoard deployments <app>                          list deployments
  hoard apps [list]                                list apps
  hoard apps create <label> [--name <name>]        create an empty app
  hoard apps delete <app> --yes                    delete an app, its files and its KV data
  hoard access <app> [public|org|allowlist] [--emails a@x.com,@x.org] [--org-members]
                                                   show or set who may open the app (org admin)
  hoard usage [--days N]                           org limits, usage and per-app counters
  hoard logs <app> [--follow] [--since 10m] [--level error] [--request <id>] [--limit N]
                                                   function logs (console + one line per request)
  hoard logs <app> --enable|--disable              turn recording on or off (off by default)

<app> is an app label (todo; hoard apps list shows its URL) or id
(app_...). Labels are unique within the key's org. deploy remembers the app in
<dir>/.hoard.json (a dotfile, never deployed).

Flags: --json prints one JSON document on stdout (errors too) for scripts.
Env:   HOARD_URL, HOARD_TOKEN override the stored login; HOARD_CONFIG sets the
       config file (default $XDG_CONFIG_HOME/hoard/config.json or ~/.config/hoard/config.json).
Exit:  0 ok, 1 failure, 2 usage, 3 invalid bundle, 4 auth, 5 not found, 6 quota/size limit, 7 label taken.
`

// Env is what a command can touch; tests swap every piece.
type Env struct {
	Stdout, Stderr io.Writer
	Stdin          io.Reader
	Getenv         func(string) string
	HTTP           *http.Client
	Version        string
}

// Main runs one CLI command (args[0] is the command) and returns the exit code.
func Main(args []string, env Env) int {
	if env.Getenv == nil {
		env.Getenv = os.Getenv
	}
	if env.HTTP == nil {
		env.HTTP = &http.Client{Timeout: 10 * time.Minute}
	}
	c := &ctx{Env: env}
	err := c.run(args)
	if err == nil {
		return ExitOK
	}
	return c.fail(err)
}

type ctx struct {
	Env
	json bool
	// urlFromEnv is HOARD_URL when it overrides a different stored login,
	// so connection errors can point at it.
	urlFromEnv string
	warnedEnv  bool
}

// cliError is an error with an exit code and an optional next step.
type cliError struct {
	code int
	kind string // machine-readable, e.g. "unauthenticated", "invalid_bundle"
	msg  string
	hint string
	// report is attached when validation failed, for --json output.
	report *Report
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
		ce.hint = "HOARD_URL=" + c.urlFromEnv + " from the environment overrides the stored login; unset it (and HOARD_TOKEN) if it is stale. " + ce.hint
	}
	if c.json {
		out := map[string]any{"ok": false, "error": map[string]any{"code": ce.kind, "message": ce.msg, "hint": ce.hint}}
		if ce.report != nil {
			out["validation"] = ce.report
		}
		c.printJSON(out)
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

// out prints human text unless --json, in which case v is printed instead.
func (c *ctx) out(v any, human func(w io.Writer)) {
	if c.json {
		c.printJSON(v)
		return
	}
	human(c.Stdout)
}

func (c *ctx) run(args []string) error {
	// --json anywhere applies to the whole command.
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
	case "apps":
		return c.apps(args)
	case "validate":
		return c.validate(args)
	case "deploy":
		return c.deploy(args)
	case "put":
		return c.put(args)
	case "rm":
		return c.rm(args)
	case "rollback":
		return c.rollback(args)
	case "deployments":
		return c.deployments(args)
	case "usage":
		return c.usage(args)
	case "access":
		return c.access(args)
	case "logs":
		return c.logs(args)
	}
	return usageErr("unknown command %q", cmd)
}

// flagSpec maps a flag name (without dashes) to whether it takes a value.
type flagSpec map[string]bool

// parseArgs accepts flags anywhere (`deploy ./app --app todo`), as
// --name value, --name=value or -name; "--" ends flags.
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
