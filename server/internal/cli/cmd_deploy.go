package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"hoard.sharath.page/server/internal/apps"
)

// appFile is <dir>/.hoard.json: which app a directory deploys to. It is a
// dotfile, so the server never deploys it.
const appFile = ".hoard.json"

type appLink struct {
	App string `json:"app"`
	URL string `json:"url,omitempty"`
}

// input is a validated app directory or bundle.
type input struct {
	dir    string // set for directories
	bundle []byte // set for archives
	report *Report
}

// load reads and validates a directory or a zip/tar.gz bundle.
func load(p string) (*input, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, &cliError{code: ExitUsage, kind: "usage", msg: err.Error()}
	}
	in := &input{}
	var entries []Entry
	if st.IsDir() {
		in.dir = p
		entries, err = WalkDir(p)
	} else {
		if st.Size() > apps.MaxUploadBytes {
			return nil, &cliError{code: ExitLimit, kind: "too_large", msg: fmt.Sprintf("%s is %s; uploads are limited to %s", p, fmtBytes(st.Size()), fmtBytes(apps.MaxUploadBytes))}
		}
		in.bundle, err = os.ReadFile(p)
		if err == nil {
			entries, err = ReadArchive(in.bundle)
			if err != nil {
				return nil, &cliError{code: ExitInvalid, kind: "invalid_bundle", msg: p + ": " + err.Error(), hint: "deploy the app directory instead; hoard packs it for you"}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	in.report = Validate(entries, NodeSyntax())
	return in, nil
}

func printIssues(w io.Writer, r *Report) {
	for _, i := range r.Errors {
		fmt.Fprintf(w, "ERROR %s: %s [%s]\n", i.Path, i.Message, i.Code)
	}
	for _, i := range r.Warnings {
		fmt.Fprintf(w, "WARN  %s: %s [%s]\n", i.Path, i.Message, i.Code)
	}
}

func invalid(r *Report) error {
	return &cliError{code: ExitInvalid, kind: "invalid_bundle", report: r,
		msg:  fmt.Sprintf("%d validation error(s); nothing was uploaded", len(r.Errors)),
		hint: "fix the ERROR lines above and run again"}
}

func (c *ctx) validate(args []string) error {
	_, pos, err := parseArgs(args, flagSpec{})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 1, 1, "validate <dir|bundle.tar.gz|bundle.zip>"); err != nil {
		return err
	}
	in, err := load(pos[0])
	if err != nil {
		return err
	}
	r := in.report
	if !c.json {
		printIssues(c.Stderr, r)
	}
	if !r.OK() {
		return invalid(r)
	}
	c.out(map[string]any{"ok": true, "validation": r}, func(w io.Writer) {
		fmt.Fprintf(w, "OK: %d files, %s, %d warning(s)%s\n", r.Files, fmtBytes(r.Bytes), len(r.Warnings), syntaxNote(r))
		if len(r.Functions) > 0 {
			fmt.Fprintf(w, "functions: %s\n", strings.Join(r.Functions, " "))
		}
	})
	return nil
}

func syntaxNote(r *Report) string {
	if r.Functions != nil && len(r.Functions) > 0 && !r.SyntaxChecked {
		return " (JS syntax not checked: node not on PATH)"
	}
	return ""
}

func readLink(dir string) appLink {
	var l appLink
	if dir == "" {
		return l
	}
	if b, err := os.ReadFile(filepath.Join(dir, appFile)); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

func (c *ctx) deploy(args []string) error {
	f, pos, err := parseArgs(args, flagSpec{"app": true, "create": false, "name": true})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 1, 1, "deploy <dir|bundle> [--app <label>] [--create] [--name <name>]"); err != nil {
		return err
	}
	in, err := load(pos[0])
	if err != nil {
		return err
	}
	r := in.report
	if !c.json {
		printIssues(c.Stderr, r)
	}
	if !r.OK() {
		return invalid(r)
	}
	body := in.bundle
	if body == nil {
		if body, err = Pack(r); err != nil {
			return err
		}
	}
	if int64(len(body)) > apps.MaxUploadBytes {
		return &cliError{code: ExitLimit, kind: "too_large", msg: fmt.Sprintf("bundle is %s compressed; uploads are limited to %s", fmtBytes(int64(len(body))), fmtBytes(apps.MaxUploadBytes))}
	}

	cl, err := c.client()
	if err != nil {
		return err
	}
	ref := f["app"]
	if ref == "" {
		ref = readLink(in.dir).App
	}
	create := f["create"] == "true"
	var a *App
	if ref != "" {
		if a, err = cl.findApp(ref); err != nil {
			return err
		}
	}
	created := false
	if a == nil {
		switch {
		case !create && ref == "":
			return usageErr("which app? pass --app <label> (add --create for a new app)")
		case !create:
			return &cliError{code: ExitNotFound, kind: "not_found", msg: fmt.Sprintf("no app %q in this organization", ref),
				hint: "add --create to create it, or pick one from hoard apps list"}
		}
		if strings.HasPrefix(ref, "app_") {
			return usageErr("--create needs a label (like todo), not an app id")
		}
		if a, err = cl.createApp(ref, f["name"]); err != nil {
			return err
		}
		created = true
	}
	var res deployResult
	if err := cl.do("POST", "/apps/"+a.ID+"/deployments", body, &res); err != nil {
		return err
	}
	if res.App == nil || res.Deployment == nil {
		return errors.New("server returned an incomplete deploy response")
	}
	if in.dir != "" {
		b, _ := json.MarshalIndent(appLink{App: res.App.Label, URL: res.App.URL}, "", "  ")
		_ = os.WriteFile(filepath.Join(in.dir, appFile), append(b, '\n'), 0o644)
	}
	c.out(map[string]any{"ok": true, "created": created, "app": res.App, "deployment": res.Deployment, "url": res.App.URL,
		"functions": r.Functions, "warnings": r.Warnings}, func(w io.Writer) {
		verb := "Deployed"
		if created {
			verb = "Created and deployed"
		}
		d := res.Deployment
		fmt.Fprintf(w, "%s %s: %s (%d files, %s)\n", verb, res.App.Label, d.ID, d.FileCount, fmtBytes(d.Size))
		printURL(w, res.App)
		if len(r.Functions) > 0 {
			fmt.Fprintf(w, "  functions: %s\n", strings.Join(r.Functions, " "))
		}
	})
	return nil
}

func printURL(w io.Writer, a *App) {
	if a.URL == "" {
		fmt.Fprintln(w, "  (no URL: the server has no APPS_DOMAIN configured, so apps aren't served yet)")
		return
	}
	fmt.Fprintf(w, "  %s\n", a.URL)
}

// remotePath validates a path inside an app like the server does.
func remotePath(p string) (string, error) {
	segs, err := apps.PathSegments(strings.TrimPrefix(p, "/"))
	if err != nil || len(segs) == 0 {
		return "", usageErr("invalid path %q: use a relative path inside the app like api/todos.js (no .., no backslashes)", p)
	}
	if apps.Hidden(segs) {
		return "", usageErr("invalid path %q: dotfiles and __MACOSX are never deployed", p)
	}
	return strings.Join(segs, "/"), nil
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

func (c *ctx) put(args []string) error {
	_, pos, err := parseArgs(args, flagSpec{})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 3, 3, "put <app> <path-in-app> <local-file|->"); err != nil {
		return err
	}
	dest, err := remotePath(pos[1])
	if err != nil {
		return err
	}
	var data []byte
	if pos[2] == "-" {
		data, err = io.ReadAll(io.LimitReader(c.Stdin, apps.MaxUploadBytes+1))
	} else {
		data, err = os.ReadFile(pos[2])
	}
	if err != nil {
		return &cliError{code: ExitUsage, kind: "usage", msg: err.Error()}
	}
	if int64(len(data)) > apps.MaxUploadBytes {
		return &cliError{code: ExitLimit, kind: "too_large", msg: "files are limited to " + fmtBytes(apps.MaxUploadBytes)}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	a, err := cl.mustApp(pos[0])
	if err != nil {
		return err
	}
	if strings.HasPrefix(dest, "api/") && (strings.HasSuffix(dest, ".js") || strings.HasSuffix(dest, ".mjs")) {
		var files struct {
			Files []apps.FileEntry `json:"files"`
		}
		if err := cl.do("GET", "/apps/"+a.ID+"/files", nil, &files); err != nil {
			return err
		}
		r := checkOneModule(dest, data, files.Files, NodeSyntax())
		if !c.json {
			printIssues(c.Stderr, r)
		}
		if !r.OK() {
			return invalid(r)
		}
	}
	var res deployResult
	if err := cl.do("PUT", "/apps/"+a.ID+"/files/"+escapePath(dest), data, &res); err != nil {
		return err
	}
	c.out(map[string]any{"ok": true, "app": res.App, "deployment": res.Deployment, "path": dest, "url": res.App.URL}, func(w io.Writer) {
		fmt.Fprintf(w, "Updated %s/%s: %s (%d files)\n", res.App.Label, dest, res.Deployment.ID, res.Deployment.FileCount)
		printURL(w, res.App)
	})
	return nil
}

// checkOneModule validates a single function file against the files already
// deployed: relative imports must exist there. A missing default export is
// only a warning, since helper modules don't have one.
func checkOneModule(dest string, src []byte, existing []apps.FileEntry, syntax SyntaxChecker) *Report {
	have := map[string]bool{dest: true}
	for _, f := range existing {
		have[f.Path] = true
	}
	r := &Report{Errors: []Issue{}, Warnings: []Issue{}, Functions: []string{}, SyntaxChecked: syntax != nil}
	info := apps.ScanJS(string(src))
	if syntax != nil {
		if err := syntax(dest, src); err != nil {
			r.errorf("syntax", dest, "%v", err)
		}
	}
	if info.UsesRequire {
		r.errorf("require", dest, "require() does not exist in functions (they are ES modules); use import from a relative path, or inline the code")
	}
	for _, spec := range info.Specifiers {
		checkSpecifier(r, dest, spec, func(t string) bool { return have[t] })
	}
	if !info.DefaultExport {
		r.warnf("no_default_export", dest, "no default export: fine for a helper module, but requests to this path will fail")
	}
	return r
}

func (c *ctx) rm(args []string) error {
	_, pos, err := parseArgs(args, flagSpec{})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 2, 2, "rm <app> <path-in-app>"); err != nil {
		return err
	}
	dest, err := remotePath(pos[1])
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	a, err := cl.mustApp(pos[0])
	if err != nil {
		return err
	}
	var res deployResult
	if err := cl.do("DELETE", "/apps/"+a.ID+"/files/"+escapePath(dest), nil, &res); err != nil {
		return err
	}
	c.out(map[string]any{"ok": true, "app": res.App, "deployment": res.Deployment, "path": dest}, func(w io.Writer) {
		fmt.Fprintf(w, "Removed %s/%s: %s (%d files)\n", res.App.Label, dest, res.Deployment.ID, res.Deployment.FileCount)
	})
	return nil
}

func (c *ctx) rollback(args []string) error {
	_, pos, err := parseArgs(args, flagSpec{})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 1, 2, "rollback <app> [<deployment-id>]"); err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	a, err := cl.mustApp(pos[0])
	if err != nil {
		return err
	}
	var body any = map[string]string{}
	if len(pos) == 2 {
		body = map[string]string{"deploymentId": pos[1]}
	}
	var res deployResult
	if err := cl.do("POST", "/apps/"+a.ID+"/rollback", body, &res); err != nil {
		return err
	}
	c.out(map[string]any{"ok": true, "app": res.App, "deployment": res.Deployment, "url": res.App.URL}, func(w io.Writer) {
		d := res.Deployment
		fmt.Fprintf(w, "%s now serves %s (%s, %d files, from %s)\n", res.App.Label, d.ID, describe(d), d.FileCount, fmtTime(d.CreatedAt))
		printURL(w, res.App)
	})
	return nil
}

func describe(d *Deployment) string {
	switch d.Source {
	case "file":
		return "put " + d.Note
	case "delete":
		return "rm " + d.Note
	}
	return d.Source
}

func (c *ctx) deployments(args []string) error {
	_, pos, err := parseArgs(args, flagSpec{})
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 1, 1, "deployments <app>"); err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	a, err := cl.mustApp(pos[0])
	if err != nil {
		return err
	}
	var out struct {
		Deployments []Deployment `json:"deployments"`
	}
	if err := cl.do("GET", "/apps/"+a.ID+"/deployments", nil, &out); err != nil {
		return err
	}
	c.out(map[string]any{"ok": true, "app": a, "deployments": out.Deployments}, func(w io.Writer) {
		if len(out.Deployments) == 0 {
			fmt.Fprintf(w, "%s has no deployments yet.\n", a.Label)
			return
		}
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "\tID\tCREATED\tCHANGE\tFILES\tSIZE\tSTATUS")
		for i := range out.Deployments {
			d := &out.Deployments[i]
			mark := ""
			if d.Active {
				mark = "*"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", mark, d.ID, fmtTime(d.CreatedAt), describe(d), d.FileCount, fmtBytes(d.Size), d.Status)
		}
		tw.Flush()
	})
	return nil
}
