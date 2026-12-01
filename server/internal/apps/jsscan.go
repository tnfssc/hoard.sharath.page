package apps

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// stripComments blanks out // and /* */ comments but keeps string and
// template literals, so import specifiers stay visible and commented-out code
// doesn't count. Newlines are kept so offsets map to the same lines. The same
// algorithm lives in skills/hoard-app/validate.mjs. Used by the server's
// deploy-time import check (imports.go) and the CLI validator.
func stripComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		var d byte
		if i+1 < n {
			d = src[i+1]
		}
		switch {
		case c == '/' && d == '/':
			for i < n && src[i] != '\n' {
				b.WriteByte(' ')
				i++
			}
		case c == '/' && d == '*':
			end := strings.Index(src[i+2:], "*/")
			stop := n
			if end >= 0 {
				stop = i + 2 + end + 2
			}
			for _, r := range src[i:stop] {
				if r == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
			}
			i = stop
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for j < n && src[j] != c && !(c != '`' && src[j] == '\n') {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			if j >= n {
				j = n - 1
			}
			b.WriteString(src[i : j+1])
			i = j + 1
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

var (
	// import x from "a"; import {a, b as c} from "a"; import * as m from "a"; import "a"
	staticImportRE = regexp.MustCompile(`(?:^|[^.\w$])import\s*(?:[\w$*{}\s,]+?\s*from\s*)?["']([^"'\n]+)["']`)
	// export {a} from "a"; export * from "a"; export * as m from "a"
	reexportRE = regexp.MustCompile(`(?:^|[^.\w$])export\s*(?:\*\s*(?:as\s+[\w$]+\s*)?|\{[^}]*\}\s*)from\s*["']([^"'\n]+)["']`)
	// import("a") with a literal specifier
	dynamicLiteralRE = regexp.MustCompile("(?:^|[^.\\w$])import\\s*\\(\\s*[\"'`]([^\"'`\\n$]+)[\"'`]\\s*\\)")
	dynamicAnyRE     = regexp.MustCompile(`(?:^|[^.\w$])import\s*\(`)
	requireRE        = regexp.MustCompile(`(?:^|[^.\w$])require\s*\(`)
	defaultExportRE  = regexp.MustCompile(`(?:^|[^.\w$])export\s+default\b|(?:^|[^.\w$])export\s*\{[^}]*\bas\s+default\b`)
)

// JSInfo is what the validators need to know about one module's source.
type JSInfo struct {
	Specifiers     []string // static, re-export and literal dynamic imports
	DynamicUnknown bool     // import(expr) with a non-literal specifier
	UsesRequire    bool
	DefaultExport  bool
}

// ScanJS finds a module's import specifiers with regexes (no parser): good
// enough to report mistakes early. The runtime's import map is what actually
// confines modules to their deployment (internal/edge).
func ScanJS(src string) JSInfo {
	code := stripComments(src)
	var info JSInfo
	seen := map[string]bool{}
	add := func(re *regexp.Regexp) int {
		n := 0
		for _, m := range re.FindAllStringSubmatch(code, -1) {
			n++
			if !seen[m[1]] {
				seen[m[1]] = true
				info.Specifiers = append(info.Specifiers, m[1])
			}
		}
		return n
	}
	add(staticImportRE)
	add(reexportRE)
	literal := add(dynamicLiteralRE)
	info.DynamicUnknown = len(dynamicAnyRE.FindAllStringIndex(code, -1)) > literal
	info.UsesRequire = requireRE.MatchString(code)
	info.DefaultExport = defaultExportRE.MatchString(code)
	return info
}

// SpecKind classifies an import specifier by whether the runtime can load it.
type SpecKind int

const (
	SpecRelative SpecKind = iota // ./x.js, ../lib/x.js: loaded from the deployment
	SpecAbsolute                 // /x.js: a host filesystem path, never what you want
	SpecNode                     // node:fs
	SpecNpm                      // npm:, jsr:
	SpecRemote                   // http(s):, data:, file:
	SpecBare                     // lodash
)

// ClassifySpecifier sorts an import specifier into a SpecKind.
func ClassifySpecifier(spec string) SpecKind {
	switch {
	case strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../"):
		return SpecRelative
	case strings.HasPrefix(spec, "/"):
		return SpecAbsolute
	case strings.HasPrefix(spec, "node:"):
		return SpecNode
	case strings.HasPrefix(spec, "npm:") || strings.HasPrefix(spec, "jsr:"):
		return SpecNpm
	case strings.HasPrefix(spec, "http:") || strings.HasPrefix(spec, "https:") || strings.HasPrefix(spec, "data:") || strings.HasPrefix(spec, "file:"):
		return SpecRemote
	}
	return SpecBare
}

// ResolveImport joins a relative specifier to the deployment-relative path of
// the module importing it the way URL resolution does: percent-escapes are
// decoded (so "%2e%2e" climbs like ".."), query and fragment dropped. ok is
// false when the result leaves the deployment.
func ResolveImport(from, spec string) (target string, ok bool) {
	if i := strings.IndexAny(spec, "?#"); i >= 0 {
		spec = spec[:i]
	}
	if u, err := url.PathUnescape(spec); err == nil {
		spec = u
	}
	target = path.Join(path.Dir(from), spec)
	if target == ".." || strings.HasPrefix(target, "../") || strings.HasPrefix(target, "/") {
		return "", false
	}
	return target, true
}
