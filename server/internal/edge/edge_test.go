package edge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// TestHelperDial is the child half of TestLandlockLimitsConnect.
func TestHelperDial(t *testing.T) {
	addrs := os.Getenv("HOARD_TEST_DIAL")
	if addrs == "" {
		return
	}
	for _, a := range strings.Split(addrs, ",") {
		c, err := net.Dial("tcp", a)
		if err != nil {
			fmt.Printf("%s=blocked\n", a)
			continue
		}
		c.Close()
		fmt.Printf("%s=ok\n", a)
	}
	os.Exit(0)
}

func TestLandlockLimitsConnect(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	allowed, _ := net.Listen("tcp", "127.0.0.1:0")
	defer allowed.Close()
	other, _ := net.Listen("tcp", "127.0.0.1:0")
	defer other.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperDial$")
	cmd.Env = append(os.Environ(), "HOARD_TEST_DIAL="+allowed.Addr().String()+","+other.Addr().String())
	var out bytes.Buffer
	cmd.Stdout = &out
	p, sbErr, err := launch(cmd, []uint16{uint16(allowed.Addr().(*net.TCPAddr).Port)}, false)
	if err != nil {
		t.Fatal(err)
	}
	<-p.done
	if sbErr != nil {
		t.Skipf("landlock unavailable here: %v", sbErr)
	}
	got := out.String()
	if !strings.Contains(got, allowed.Addr().String()+"=ok") || !strings.Contains(got, other.Addr().String()+"=blocked") {
		t.Fatalf("sandboxed child output:\n%s", got)
	}
	// The parent (other threads) is not restricted.
	c, err := net.Dial("tcp", other.Addr().String())
	if err != nil {
		t.Fatalf("parent restricted: %v", err)
	}
	c.Close()
}

func TestEntryFile(t *testing.T) {
	dir := t.TempDir()
	rt := New(Options{DataDir: dir})
	c := Call{
		AppDir:     filepath.Join(dir, "apps", "app_1"),
		DeployDir:  filepath.Join(dir, "apps", "app_1", "deploys", "dep_1"),
		EntriesDir: filepath.Join(dir, "apps", "app_1", "entries", "dep_1"),
		Script:     []string{"api", "my fn#1.js"},
	}
	p, _, err := rt.entryFile(c)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	src := string(b)
	if !strings.HasPrefix(src, `import "./prelude.js";`) ||
		!strings.Contains(src, `import mod from "../../deploys/dep_1/api/my%20fn%231.js";`) {
		t.Fatalf("entry:\n%s", src)
	}
	for _, f := range []string{"prelude.js", "runtime.js", "deno.json", "package.json"} {
		if _, err := os.Stat(filepath.Join(c.EntriesDir, f)); err != nil {
			t.Fatalf("missing %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(c.AppDir, "package.json")); err != nil {
		t.Fatal("missing app-level stop marker")
	}

	// A shim left by an older hoard is replaced once per process.
	stale := filepath.Join(c.EntriesDir, "runtime.js")
	os.WriteFile(stale, []byte("// old"), 0o640)
	if _, _, err := New(Options{DataDir: dir}).entryFile(c); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(stale); string(b) == "// old" {
		t.Fatal("stale runtime.js kept")
	}
}

// The deno.json next to every entry is the import map that confines a
// worker's module graph to its own deployment.
func TestImportMapConfinesDeployment(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(link, "apps", "app_1")
	c := Call{
		AppDir:     app,
		DeployDir:  filepath.Join(app, "deploys", "dep_1"),
		EntriesDir: filepath.Join(app, "entries", "dep_1"),
		Script:     []string{"api", "x.js"},
	}
	os.MkdirAll(c.DeployDir, 0o750)
	entry, sb, err := New(Options{DataDir: link}).entryFile(c)
	if err != nil {
		t.Fatal(err)
	}
	realApp := filepath.Join(real, "apps", "app_1")
	if sb.appDir != realApp || !strings.HasPrefix(entry, realApp+"/entries/dep_1/") {
		t.Fatalf("paths not resolved through the symlink: %+v %s", sb, entry)
	}
	b, err := os.ReadFile(filepath.Join(realApp, "entries", "dep_1", "deno.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Imports map[string]string }
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"file:///": "hoard-denied:/"}
	for _, d := range []string{
		realApp + "/deploys/dep_1/", realApp + "/entries/dep_1/",
		"/var/tmp/sb-compile-edge-runtime/app_1/deploys/dep_1/", "/var/tmp/sb-compile-edge-runtime/app_1/entries/dep_1/",
	} {
		want["file://"+d] = "file://" + d
	}
	if !reflect.DeepEqual(m.Imports, want) {
		t.Fatalf("import map:\n%s", b)
	}
	// What the runtime would do with the map: longest matching prefix wins.
	resolve := func(u string) string {
		best := ""
		for k := range m.Imports {
			if strings.HasPrefix(u, k) && len(k) > len(best) {
				best = k
			}
		}
		return m.Imports[best] + strings.TrimPrefix(u, best)
	}
	for u, allowed := range map[string]bool{
		"file://" + realApp + "/deploys/dep_1/api/lib.js":                       true,
		"file://" + realApp + "/entries/dep_1/runtime.js":                       true,
		"file:///var/tmp/sb-compile-edge-runtime/app_1/deploys/dep_1/lib/x.js":  true,
		"file://" + realApp + "/deploys/dep_0/api/old.js":                       false,
		"file://" + realApp + "/deploys/dep_1x/api/x.js":                        false,
		"file://" + real + "/apps/app_2/deploys/dep_9/api/secret.js":            false,
		"file://" + real + "/hoard.json":                                        false,
		"file:///etc/passwd":                                                    false,
		"file:///var/tmp/sb-compile-edge-runtime/app_2/deploys/dep_9/api/x.js":  false,
		"file:///var/tmp/sb-compile-edge-runtime/app_1/deploys/dep_1x/api/x.js": false,
	} {
		if got := !strings.HasPrefix(resolve(u), "hoard-denied:"); got != allowed {
			t.Errorf("%s allowed=%v, want %v", u, got, allowed)
		}
	}
}

func TestServeWithoutBinary(t *testing.T) {
	if len(embeddedZst) > 0 {
		t.Skip("binary embedded")
	}
	rt := New(Options{DataDir: t.TempDir(), ProxyAddr: "127.0.0.1:1"})
	if rt.Available() == nil {
		t.Fatal("available without a binary")
	}
	w := httptest.NewRecorder()
	res := rt.Serve(w, httptest.NewRequest("GET", "/api/x", nil), Call{})
	if w.Code != http.StatusServiceUnavailable || res.ErrorCode != "functions_unavailable" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
