package edge

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
	p, err := rt.entryFile(c)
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
