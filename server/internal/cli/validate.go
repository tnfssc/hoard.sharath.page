package cli

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"hoard.sharath.page/server/internal/apps"
)

// The validator applies the server's bundle rules (apps.PathSegments,
// apps.Hidden, apps.Max*) plus the function runtime's loading rules, so a
// bundle that passes deploys and boots. skills/hoard-app/validate.mjs is a
// zero-dependency copy of these rules; both run the shared cases in
// testdata/validate-cases.json, compared by (level, code, path).

// EntryKind is what an archive or directory entry is.
type EntryKind int

const (
	KindFile EntryKind = iota
	KindDir
	KindLink    // symlink or hardlink
	KindSpecial // device, fifo, socket
)

// Entry is one item of an app directory or bundle, in its original path
// (slash-separated, before the server strips a shared top directory).
type Entry struct {
	Path string
	Kind EntryKind
	Size int64
	Read func() ([]byte, error)
}

// Issue is one validation finding. Codes are stable and shared with
// validate.mjs; messages say what to do.
type Issue struct {
	Level   string `json:"level"` // "error" or "warning"
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Report is the validator's result.
type Report struct {
	Errors    []Issue  `json:"errors"`
	Warnings  []Issue  `json:"warnings"`
	Files     int      `json:"files"`
	Bytes     int64    `json:"bytes"`
	Functions []string `json:"functions"` // routes, e.g. "/api/todos"
	// SyntaxChecked is false when no JS parser (node) was available.
	SyntaxChecked bool `json:"syntaxChecked"`

	// live are the entries the server keeps, in original paths, for packing.
	live []Entry
}

// OK reports whether the bundle has no errors.
func (r *Report) OK() bool { return len(r.Errors) == 0 }

func (r *Report) errorf(code, p, format string, args ...any) {
	r.Errors = append(r.Errors, Issue{"error", code, p, fmt.Sprintf(format, args...)})
}

func (r *Report) warnf(code, p, format string, args ...any) {
	r.Warnings = append(r.Warnings, Issue{"warning", code, p, fmt.Sprintf(format, args...)})
}

// SyntaxChecker parses one JS module and returns a user-facing error, or nil.
type SyntaxChecker func(path string, src []byte) error

// quietHidden are dotfiles nobody expects to deploy; others get a warning
// because something like .well-known/ silently missing is a real surprise.
var quietHidden = map[string]bool{
	".hoard.json": true, ".git": true, ".gitignore": true, ".DS_Store": true, "__MACOSX": true,
	".env": true, ".vscode": true, ".idea": true,
}

type liveItem struct {
	entry Entry
	segs  []string
	final string // path after stripping a shared top directory
}

// Validate checks entries the way the server and runtime will treat them.
// syntax may be nil (no syntax check).
func Validate(entries []Entry, syntax SyntaxChecker) *Report {
	r := &Report{Errors: []Issue{}, Warnings: []Issue{}, Functions: []string{}}
	var items []liveItem
	var declared int64
	files := 0
	warnedHidden := map[string]bool{}
	for _, e := range entries {
		segs, err := apps.PathSegments(e.Path)
		if err != nil {
			r.errorf("unsafe_path", e.Path, "unsafe path (absolute, \"..\", backslash or NUL); the server rejects the whole bundle. Rename it")
			continue
		}
		if len(segs) == 0 {
			continue
		}
		if e.Kind == KindLink {
			r.errorf("link", e.Path, "symlinks and hardlinks are refused by the server; replace it with a real file or remove it")
			continue
		}
		if e.Kind == KindSpecial {
			r.errorf("special_file", e.Path, "devices, fifos and sockets are refused by the server; remove it")
			continue
		}
		if apps.Hidden(segs) {
			// Warn once per hidden top (".well-known", not each file in it).
			for i, s := range segs {
				if strings.HasPrefix(s, ".") || s == "__MACOSX" {
					top := strings.Join(segs[:i+1], "/")
					if !quietHidden[s] && !warnedHidden[top] {
						warnedHidden[top] = true
						r.warnf("hidden_skipped", top, "dotfiles and dot-directories are not deployed (the server drops them); rename it if the app needs it")
					}
					break
				}
			}
			continue
		}
		if e.Kind == KindFile {
			files++
			declared += e.Size
		}
		items = append(items, liveItem{entry: e, segs: segs})
	}
	if files > apps.MaxFiles {
		r.errorf("too_many_files", ".", "%d files; the server accepts at most %d per app", files, apps.MaxFiles)
	}
	if declared > apps.MaxExtractBytes {
		r.errorf("too_large", ".", "%s in total; the server accepts at most %s per app", fmtBytes(declared), fmtBytes(apps.MaxExtractBytes))
	}
	if files == 0 {
		if len(r.Errors) == 0 {
			r.errorf("no_files", ".", "nothing to deploy: no files (dotfiles are skipped)")
		}
		sortIssues(r)
		return r
	}
	if top := stripTopDir(items); top == "api" {
		r.errorf("api_stripped", "api", "every file is under api/, and the server strips a single shared top directory, so api/x.js would deploy as x.js and no function would exist; add a file at the app root (index.html, robots.txt...)")
	}
	if err := checkShape(items); err != "" {
		r.errorf("file_dir_conflict", err, "used as both a file and a directory; the server rejects the bundle")
	}

	byPath := map[string]*liveItem{}
	for i := range items {
		it := &items[i]
		r.live = append(r.live, it.entry)
		if it.entry.Kind == KindFile {
			byPath[it.final] = it
			r.Files++
			r.Bytes += it.entry.Size
		}
	}
	if byPath["index.html"] == nil {
		r.warnf("no_index", "index.html", "no index.html at the app root, so / returns 404; fine for an API-only app, otherwise add one")
	}
	for p := range byPath {
		if p == "node_modules" || strings.HasPrefix(p, "node_modules/") || strings.Contains(p, "/node_modules/") {
			r.warnf("node_modules", "node_modules", "node_modules is deployed as public static files and functions can't import packages from it; delete it from the app directory")
			break
		}
	}
	checkModules(r, byPath, syntax)
	sortIssues(r)
	return r
}

// stripTopDir mirrors apps.stripTopDir: drop one shared top-level directory
// when every entry lives under it. Returns the stripped directory, or "".
func stripTopDir(items []liveItem) string {
	top := items[0].segs[0]
	strip := true
	for _, it := range items {
		if it.segs[0] != top || (len(it.segs) == 1 && it.entry.Kind != KindDir) {
			strip = false
			break
		}
	}
	for i := range items {
		s := items[i].segs
		if strip {
			s = s[1:]
		}
		items[i].final = strings.Join(s, "/")
	}
	if strip {
		return top
	}
	return ""
}

// checkShape mirrors apps.checkBundleShape; only archives can trip it.
func checkShape(items []liveItem) string {
	kinds := map[string]bool{}
	for _, it := range items {
		segs := strings.Split(it.final, "/")
		if it.final == "" {
			continue
		}
		for i := 1; i <= len(segs); i++ {
			p := strings.Join(segs[:i], "/")
			isDir := i < len(segs) || it.entry.Kind == KindDir
			if prev, ok := kinds[p]; ok && prev != isDir {
				return p
			}
			kinds[p] = isDir
		}
	}
	return ""
}

func isModule(p string) bool { return strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".mjs") }

// checkModules follows every api/**/*.js function and what it imports.
func checkModules(r *Report, byPath map[string]*liveItem, syntax SyntaxChecker) {
	var queue, fns []string
	for p := range byPath {
		if strings.HasPrefix(p, "api/") && strings.HasSuffix(p, ".js") {
			fns = append(fns, p)
		}
	}
	sort.Strings(fns)
	queue = append(queue, fns...)
	scanned := map[string]jsInfo{}
	imported := map[string]bool{}
	r.SyntaxChecked = syntax != nil
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if _, ok := scanned[p]; ok {
			continue
		}
		src, err := byPath[p].entry.Read()
		if err != nil {
			r.errorf("unreadable", p, "cannot read: %v", err)
			scanned[p] = jsInfo{}
			continue
		}
		info := scanJS(string(src))
		scanned[p] = info
		if syntax != nil {
			if err := syntax(p, src); err != nil {
				r.errorf("syntax", p, "%v", err)
			}
		}
		if info.usesRequire {
			r.errorf("require", p, "require() does not exist in functions (they are ES modules); use import from a relative path, or inline the code")
		}
		if info.dynamicUnknown {
			r.warnf("dynamic_import", p, "import() with a computed specifier can't be checked; only relative paths to files in this app load")
		}
		for _, spec := range info.specifiers {
			target := checkSpecifier(r, p, spec, func(t string) bool { return byPath[t] != nil })
			if target == "" {
				continue
			}
			if !imported[target] && !strings.HasPrefix(target, "api/") {
				r.warnf("helper_public", target, "imported by a function but also served publicly as a static file; move it under api/ (e.g. api/_lib/) to keep server code private")
			}
			imported[target] = true
			if isModule(target) {
				queue = append(queue, target)
			}
		}
	}
	for _, p := range fns {
		if !scanned[p].defaultExport && !imported[p] {
			r.errorf("no_default_export", p, "no default export: write `export default async function (req, env, ctx) {...}` or `export default { async fetch(req, env, ctx) {...} }` (files only imported by other functions are fine)")
			continue
		}
		if imported[p] && !scanned[p].defaultExport {
			continue // helper module, not an endpoint
		}
		route := "/" + strings.TrimSuffix(p, ".js")
		route = strings.TrimSuffix(route, "/index")
		r.Functions = append(r.Functions, route)
	}
	for p := range byPath {
		if strings.HasPrefix(p, "api/") && !strings.HasSuffix(p, ".js") && !imported[p] {
			r.warnf("api_unreachable", p, "never served: files under api/ are not static, and only api/**/*.js runs as a function (no .ts). Move it out of api/ or rename it to .js")
		}
	}
	sort.Strings(r.Functions)
}

// checkSpecifier reports an import the runtime can't load and returns the
// resolved in-app path of a loadable relative import ("" when reported).
func checkSpecifier(r *Report, p, spec string, exists func(string) bool) string {
	switch classify(spec) {
	case specNode:
		r.errorf("node_import", p, "imports %q: node: modules fail to load in hoard functions; use web APIs (fetch, crypto, TextEncoder, URL...) instead", spec)
	case specNpm:
		r.errorf("npm_import", p, "imports %q: npm: and jsr: packages can't be fetched by the runtime; copy the code you need into a file in this app", spec)
	case specRemote:
		r.errorf("remote_import", p, "imports %q: remote modules are blocked; download the module into this app and import it by relative path", spec)
	case specBare:
		r.errorf("bare_import", p, "imports %q: bare package names don't resolve (no node_modules, no import map); copy the code into this app and import it as \"./file.js\"", spec)
	case specAbsolute:
		r.errorf("absolute_import", p, "imports %q: absolute paths point at the server's filesystem, not your app; use a relative path like \"./lib.js\"", spec)
	case specRelative:
		target := path.Join(path.Dir(p), spec)
		if strings.HasPrefix(target, "../") || target == ".." {
			r.errorf("import_outside_app", p, "imports %q, which is outside the app; keep imported files inside the app directory", spec)
			return ""
		}
		if !exists(target) {
			r.errorf("import_not_found", p, "imports %q but %s is not in the app (paths are case-sensitive and need the extension)", spec, target)
			return ""
		}
		return target
	}
	return ""
}

func sortIssues(r *Report) {
	less := func(s []Issue) func(i, j int) bool {
		return func(i, j int) bool {
			if s[i].Path != s[j].Path {
				return s[i].Path < s[j].Path
			}
			return s[i].Code < s[j].Code
		}
	}
	sort.SliceStable(r.Errors, less(r.Errors))
	sort.SliceStable(r.Warnings, less(r.Warnings))
}

func fmtBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	case n < 1<<30:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
}
