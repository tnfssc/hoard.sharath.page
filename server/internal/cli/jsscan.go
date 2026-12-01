package cli

import (
	"regexp"
	"strings"
)

// stripComments blanks out // and /* */ comments but keeps string and
// template literals, so import specifiers stay visible and commented-out code
// doesn't count. Newlines are kept so offsets map to the same lines. The same
// algorithm lives in skills/hoard-app/validate.mjs.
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

// jsInfo is what the validator needs to know about one module's source.
type jsInfo struct {
	specifiers     []string // static, re-export and literal dynamic imports
	dynamicUnknown bool     // import(expr) with a non-literal specifier
	usesRequire    bool
	defaultExport  bool
}

func scanJS(src string) jsInfo {
	code := stripComments(src)
	var info jsInfo
	seen := map[string]bool{}
	add := func(re *regexp.Regexp) int {
		n := 0
		for _, m := range re.FindAllStringSubmatch(code, -1) {
			n++
			if !seen[m[1]] {
				seen[m[1]] = true
				info.specifiers = append(info.specifiers, m[1])
			}
		}
		return n
	}
	add(staticImportRE)
	add(reexportRE)
	literal := add(dynamicLiteralRE)
	info.dynamicUnknown = len(dynamicAnyRE.FindAllStringIndex(code, -1)) > literal
	info.usesRequire = requireRE.MatchString(code)
	info.defaultExport = defaultExportRE.MatchString(code)
	return info
}

// specKind classifies an import specifier by whether the runtime can load it.
type specKind int

const (
	specRelative specKind = iota // ./x.js, ../lib/x.js: loaded from the deployment
	specAbsolute                 // /x.js: a host filesystem path, never what you want
	specNode                     // node:fs
	specNpm                      // npm:, jsr:
	specRemote                   // http(s):, data:
	specBare                     // lodash
)

func classify(spec string) specKind {
	switch {
	case strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../"):
		return specRelative
	case strings.HasPrefix(spec, "/"):
		return specAbsolute
	case strings.HasPrefix(spec, "node:"):
		return specNode
	case strings.HasPrefix(spec, "npm:") || strings.HasPrefix(spec, "jsr:"):
		return specNpm
	case strings.HasPrefix(spec, "http:") || strings.HasPrefix(spec, "https:") || strings.HasPrefix(spec, "data:") || strings.HasPrefix(spec, "file:"):
		return specRemote
	}
	return specBare
}
