package apps

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// FunctionsDir is the top-level directory whose *.js files run as functions.
const FunctionsDir = "api"

// IsModule reports whether the import graph walk follows a file's imports.
func IsModule(p string) bool { return strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".mjs") }

// maxImportIssues caps how many refused imports one error lists.
const maxImportIssues = 5

// CheckDeployment refuses a deployment tree a function could use to read
// outside it: anything but directories and regular files (bundles and file
// edits never create links, so one here is a bug or tampering), and imports,
// reachable from api/**/*.js, that are absolute, file: URLs or relative paths
// climbing out of the deployment. These are the CLI validator's
// absolute_import, remote_import (file:) and import_outside_app rules. Other
// load failures (bare names, npm:, missing files) only break the app's own
// function and are left to the validators, so single-file edits can land in
// any order. The edge runtime's import map enforces the same boundary for
// imports this regex scan can't see.
func CheckDeployment(root string) error {
	var fns []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			rel, _ := filepath.Rel(root, p)
			return userErr("invalid_bundle", "%s is a link or special file; deployments hold only files and directories.", filepath.ToSlash(rel))
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.Type().IsRegular() && strings.HasPrefix(rel, FunctionsDir+"/") && strings.HasSuffix(rel, ".js") {
			fns = append(fns, rel)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(fns)
	var issues []string
	seen := map[string]bool{}
	queue := fns
	for len(queue) > 0 && len(issues) < maxImportIssues {
		p := queue[0]
		queue = queue[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		src, err := readRegular(root, p)
		if errors.Is(err, fs.ErrNotExist) {
			continue // a missing import is the app's own problem
		}
		if err != nil {
			return err
		}
		for _, spec := range ScanJS(string(src)).Specifiers {
			target, why := importTarget(p, spec)
			if why != "" {
				issues = append(issues, fmt.Sprintf("%s imports %q, %s", p, spec, why))
				continue
			}
			if target != "" && IsModule(target) {
				queue = append(queue, target)
			}
		}
	}
	if len(issues) == 0 {
		return nil
	}
	if len(issues) > maxImportIssues {
		issues = issues[:maxImportIssues]
	}
	return userErr("import_outside_app",
		"Functions can only import files inside their own app, by relative path (\"./lib.js\", \"../lib/x.js\"): %s.",
		strings.Join(issues, "; "))
}

// importTarget returns the deployment-relative file a relative import loads,
// or why the import is refused ("" target and reason for non-file imports
// the runtime handles itself).
func importTarget(from, spec string) (target, why string) {
	switch ClassifySpecifier(spec) {
	case SpecAbsolute:
		return "", "an absolute path on the server"
	case SpecRemote:
		if strings.HasPrefix(spec, "file:") {
			return "", "a file on the server"
		}
	case SpecRelative:
		t, ok := ResolveImport(from, spec)
		if !ok {
			return "", "which is outside the app"
		}
		return t, ""
	}
	return "", ""
}

// readRegular reads rel under root, refusing symlinks along the way.
func readRegular(root, rel string) ([]byte, error) {
	p, info, err := Resolve(root, strings.Split(path.Clean(rel), "/"))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrNotExist
	}
	return os.ReadFile(p)
}
