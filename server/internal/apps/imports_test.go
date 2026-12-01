package apps

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hoard.sharath.page/server/internal/db"
)

func TestResolveImport(t *testing.T) {
	for _, c := range []struct {
		from, spec, want string
		ok               bool
	}{
		{"api/a.js", "./lib.js", "api/lib.js", true},
		{"api/a.js", "../lib/x.js", "lib/x.js", true},
		{"api/v1/a.js", "../../lib/x.js?v=2#h", "lib/x.js", true},
		{"api/a.js", "../../x.js", "", false},
		{"api/a.js", "../../../../app_other/deploys/dep_1/api/x.js", "", false},
		{"api/a.js", "./%2e%2e/%2e%2e/x.js", "", false},
		{"api/a.js", "./%2E%2E/%2e%2E/x.json", "", false},
		{"api/a.js", "./x%2F..%2F..%2F..%2Fy.js", "", false},
		{"api/a.js", "../api/../../x.js", "", false},
	} {
		got, ok := ResolveImport(c.from, c.spec)
		if got != c.want || ok != c.ok {
			t.Errorf("ResolveImport(%q, %q) = %q, %v; want %q, %v", c.from, c.spec, got, ok, c.want, c.ok)
		}
	}
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCheckDeployment(t *testing.T) {
	ok := map[string]map[string]string{
		"in-app relative imports": {
			"api/a.js":       `import { x } from "./lib.js"; import y from "../lib/y.js"; export default () => new Response(x + y);`,
			"api/lib.js":     `export const x = 1;`,
			"lib/y.js":       `export default 2;`,
			"api/cfg.js":     `import c from "./cfg.json" with { type: "json" }; export default () => Response.json(c);`,
			"api/cfg.json":   `{}`,
			"api/missing.js": `import "./not-there.js"; export default () => new Response("");`,
		},
		"load failures that only hurt the app": {
			"api/a.js": `import _ from "lodash"; import "npm:x"; import "node:fs"; import "https://esm.sh/x"; export default () => new Response("");`,
		},
		"frontend code is not a function": {
			"index.html": `<script type="module" src="app.js"></script>`,
			"app.js":     `import "/etc/passwd"; import "../../../x.js";`,
		},
		"computed import left to the runtime": {
			"api/a.js": `export default async (r) => import(new URL(r.url).searchParams.get("m"));`,
		},
		"comments are not imports": {
			"api/a.js": "// import \"../../../x.js\"\n/* import \"/etc/x.json\" */\nexport default () => new Response('');",
		},
	}
	for name, files := range ok {
		t.Run(name, func(t *testing.T) {
			if err := CheckDeployment(writeTree(t, files)); err != nil {
				t.Fatal(err)
			}
		})
	}
	bad := map[string]struct {
		files map[string]string
		want  string
	}{
		"relative climb into another app": {map[string]string{
			"api/a.js": `import { s } from "../../../../app_x/deploys/dep_1/api/secret.js"; export default () => new Response(s);`,
		}, `api/a.js imports "../../../../app_x/deploys/dep_1/api/secret.js", which is outside the app`},
		"absolute path to a host json file": {map[string]string{
			"api/a.js": `import c from "/srv/hoard/data/apps/app_x/deploys/dep_1/cfg.json" with { type: "json" }; export default () => Response.json(c);`,
		}, "an absolute path on the server"},
		"file url": {map[string]string{
			"api/a.js": `import "file:///etc/passwd"; export default () => new Response("");`,
		}, "a file on the server"},
		"literal dynamic import": {map[string]string{
			"api/a.js": `export default async () => Response.json(await import("../../x.js"));`,
		}, "outside the app"},
		"percent-encoded climb": {map[string]string{
			"api/a.js": `import "./%2e%2e/%2e%2e/x.js"; export default () => new Response("");`,
		}, "outside the app"},
		"transitive through a helper": {map[string]string{
			"api/a.js": `import "../lib/h.js"; export default () => new Response("");`,
			"lib/h.js": `export * from "../../other/x.js";`,
		}, `lib/h.js imports "../../other/x.js"`},
	}
	for name, c := range bad {
		t.Run(name, func(t *testing.T) {
			err := CheckDeployment(writeTree(t, c.files))
			var ue *UserError
			if !errors.As(err, &ue) || ue.Code != "import_outside_app" || !strings.Contains(ue.Msg, c.want) {
				t.Fatalf("got %v, want import_outside_app containing %q", err, c.want)
			}
		})
	}
	t.Run("symlink", func(t *testing.T) {
		root := writeTree(t, map[string]string{"index.html": "x"})
		if err := os.Symlink("/etc", filepath.Join(root, "etc")); err != nil {
			t.Fatal(err)
		}
		var ue *UserError
		if err := CheckDeployment(root); !errors.As(err, &ue) || !strings.Contains(ue.Msg, "etc is a link") {
			t.Fatalf("symlink accepted: %v", err)
		}
	})
}

func TestExtractKeepsAPIOnlyBundle(t *testing.T) {
	for name, b := range map[string][]byte{
		"tar": tarGz(t, entry{name: "api/", typ: tar.TypeDir}, entry{name: "api/ping.js", body: "x"}, entry{name: "api/v1/users.js", body: "y"}),
		"zip": zipOf(t, map[string]string{"api/ping.js": "x", "api/_lib/h.js": "y"}),
	} {
		t.Run(name, func(t *testing.T) {
			dst, _, _, err := extractBytes(t, b, 1<<20, 10)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dst, "api", "ping.js")); err != nil {
				t.Fatal("api/ stripped from an api-only bundle")
			}
		})
	}
	// A real wrapper around an api-only app is still stripped once.
	dst, _, _, err := extractBytes(t, tarGz(t, entry{name: "myapp/api/ping.js", body: "x"}), 1<<20, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "api", "ping.js")); err != nil {
		t.Fatal("wrapper dir not stripped")
	}
}

func TestDeployRefusesEscapingImports(t *testing.T) {
	ctx := context.Background()
	svc, _, org := fixture(t, db.DriverSQLite, testLimits)
	a, _, err := svc.Create(ctx, org, "usr_1", "app-b", "")
	if err != nil {
		t.Fatal(err)
	}
	escape := `import { s } from "../../../../app_a/deploys/dep_a/api/s.js"; export default () => new Response(s);`
	var ue *UserError
	if _, err := svc.DeployBundle(ctx, org, "usr_1", a.ID, bytes.NewReader(tarGz(t,
		entry{name: "index.html", body: "x"}, entry{name: "api/x.js", body: escape}))); !errors.As(err, &ue) || ue.Code != "import_outside_app" {
		t.Fatalf("bundle with an escaping import deployed: %v", err)
	}
	// api/-only bundles keep their functions.
	if _, err := svc.DeployBundle(ctx, org, "usr_1", a.ID, bytes.NewReader(tarGz(t,
		entry{name: "api/ok.js", body: `import "./lib.js"; export default () => new Response("ok");`},
		entry{name: "api/lib.js", body: "export {};"}))); err != nil {
		t.Fatal(err)
	}
	if readActive(t, svc, a.ID, "api/ok.js") == "" {
		t.Fatal("api/ok.js missing from the active deployment")
	}
	// Single-file edits go through the same check.
	if _, err := svc.PutFile(ctx, org, "usr_1", a.ID, "api/x.js", strings.NewReader(escape)); !errors.As(err, &ue) || ue.Code != "import_outside_app" {
		t.Fatalf("file edit with an escaping import accepted: %v", err)
	}
	if _, err := svc.PutFile(ctx, org, "usr_1", a.ID, "lib/h.js", strings.NewReader(`export * from "/etc/x.js";`)); err != nil {
		t.Fatalf("unreachable helper should be accepted: %v", err)
	}
	if _, err := svc.PutFile(ctx, org, "usr_1", a.ID, "api/y.js", strings.NewReader(`import "../lib/h.js"; export default () => new Response("");`)); !errors.As(err, &ue) {
		t.Fatalf("function reaching an escaping helper accepted: %v", err)
	}
	// Failed deploys leave no staging directories behind.
	entries, _ := os.ReadDir(filepath.Join(svc.layout.AppDir(a.ID), "deploys"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".staging-") {
			t.Fatalf("staging left behind: %s", e.Name())
		}
	}
}
