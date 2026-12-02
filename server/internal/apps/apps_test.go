package apps

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

type entry struct {
	name, body string
	typ        byte // tar type; 0 = regular file
}

func tarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o644, Size: int64(len(e.body))}
		if typ == tar.TypeSymlink {
			h.Linkname, h.Size = "/etc/passwd", 0
		}
		if typ == tar.TypeDir {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func zipOf(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func extractBytes(t *testing.T, b []byte, maxBytes int64, maxFiles int) (string, int, int64, error) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "bundle")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out")
	os.Mkdir(dst, 0o755)
	n, size, err := extractArchive(p, dst, maxBytes, maxFiles)
	return dst, n, size, err
}

func TestExtractStripsTopDirAndSkipsHidden(t *testing.T) {
	b := tarGz(t,
		entry{name: "app/", typ: tar.TypeDir},
		entry{name: "app/index.html", body: "<h1>hi</h1>"},
		entry{name: "app/api/hello.js", body: "export default () => new Response('x')"},
		entry{name: "app/.env", body: "SECRET=1"},
		entry{name: "app/__MACOSX/x", body: "junk"},
	)
	dst, n, size, err := extractBytes(t, b, 1<<20, 10)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || size != int64(len("<h1>hi</h1>")+len("export default () => new Response('x')")) {
		t.Fatalf("n=%d size=%d", n, size)
	}
	if _, err := os.Stat(filepath.Join(dst, "index.html")); err != nil {
		t.Fatal("top dir not stripped")
	}
	if _, err := os.Stat(filepath.Join(dst, ".env")); err == nil {
		t.Fatal("dotfile extracted")
	}
}

func TestExtractRejectsUnsafeEntries(t *testing.T) {
	cases := map[string][]byte{
		"traversal":     tarGz(t, entry{name: "../evil.html", body: "x"}),
		"absolute":      tarGz(t, entry{name: "/etc/evil", body: "x"}),
		"symlink":       tarGz(t, entry{name: "index.html", body: "x"}, entry{name: "link", typ: tar.TypeSymlink}),
		"empty":         tarGz(t, entry{name: "dir/", typ: tar.TypeDir}),
		"not-archive":   []byte("hello world, definitely not an archive"),
		"zip-traversal": zipOf(t, map[string]string{"a/../../x": "y"}),
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := extractBytes(t, b, 1<<20, 10); !errors.Is(err, ErrBundle) {
				t.Fatalf("want ErrBundle, got %v", err)
			}
		})
	}
	big := tarGz(t, entry{name: "a.txt", body: strings.Repeat("x", 2000)})
	if _, _, _, err := extractBytes(t, big, 1000, 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	many := tarGz(t, entry{name: "a", body: "1"}, entry{name: "b", body: "2"}, entry{name: "c", body: "3"})
	if _, _, _, err := extractBytes(t, many, 1000, 2); !errors.Is(err, ErrBundle) {
		t.Fatalf("want file-count ErrBundle, got %v", err)
	}
	if _, n, _, err := extractBytes(t, zipOf(t, map[string]string{"site/index.html": "z"}), 1000, 2); err != nil || n != 1 {
		t.Fatalf("zip: n=%d err=%v", n, err)
	}
}

func TestResolveRefusesSymlinks(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "ok.txt"), []byte("ok"), 0o644)
	os.Symlink("/etc/passwd", filepath.Join(root, "link"))
	if _, _, err := Resolve(root, []string{"ok.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resolve(root, []string{"link"}); err == nil {
		t.Fatal("symlink resolved")
	}
	if _, _, err := Resolve(root, []string{"ok.txt", "x"}); err == nil {
		t.Fatal("path through a file resolved")
	}
}

// fixture opens a store on driver with one org and returns a Service.
func fixture(t *testing.T, driver string, limits quota.Limits) (*Service, *store.Store, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(ctx, driver, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	org := &store.Org{ID: "org_1", Slug: "acme", Name: "Acme"}
	if _, err := st.Write(ctx, func(tx store.Tx) error { return store.CreateOrg(ctx, tx, org, "usr_1", "mem_1", 1) }); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(st, filepath.Join(dir, "apps"), limits, func(l, o string) string {
		if l == "control" && o == "acme" {
			return "that name is reserved"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, st, org.ID
}

var testLimits = quota.Limits{StorageBytes: 1 << 20, MaxApps: 2, FnRequestsPerDay: 100, CPUMsPerRequest: 10}

func readActive(t *testing.T, svc *Service, appID, name string) string {
	t.Helper()
	a, err := appByID(context.Background(), svc.st.DB(), appID)
	if err != nil || a.ActiveDeploymentID == nil {
		t.Fatalf("no active deployment: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(svc.layout.DeployDir(appID, *a.ActiveDeploymentID), name))
	if err != nil {
		return ""
	}
	return string(b)
}

func TestServiceLifecycle(t *testing.T) {
	for _, driver := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(driver, func(t *testing.T) {
			ctx := context.Background()
			svc, st, org := fixture(t, driver, testLimits)

			if _, _, err := svc.Create(ctx, org, "usr_1", "control", ""); err == nil {
				t.Fatal("reserved label accepted")
			}
			if _, _, err := svc.Create(ctx, org, "usr_1", "Bad Label", ""); err == nil {
				t.Fatal("invalid label accepted")
			}
			a, _, err := svc.Create(ctx, org, "usr_1", "todo", "Todo")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := svc.Create(ctx, org, "usr_1", "todo", ""); err == nil {
				t.Fatal("duplicate label accepted")
			}
			r, _, err := svc.Create(ctx, org, "usr_1", "", "")
			if err != nil || len(r.Label) != 10 {
				t.Fatalf("random label: %+v %v", r, err)
			}
			var qe *quota.ExceededError
			if _, _, err := svc.Create(ctx, org, "usr_1", "third", ""); !errors.As(err, &qe) {
				t.Fatalf("max apps not enforced: %v", err)
			}

			d1, err := svc.DeployBundle(ctx, org, "usr_1", a.ID, bytes.NewReader(tarGz(t,
				entry{name: "index.html", body: "v1"}, entry{name: "app.js", body: "js"})))
			if err != nil {
				t.Fatal(err)
			}
			if got := readActive(t, svc, a.ID, "index.html"); got != "v1" {
				t.Fatalf("index = %q", got)
			}
			d2, err := svc.PutFile(ctx, org, "usr_1", a.ID, "index.html", strings.NewReader("v2"))
			if err != nil {
				t.Fatal(err)
			}
			if readActive(t, svc, a.ID, "index.html") != "v2" || readActive(t, svc, a.ID, "app.js") != "js" {
				t.Fatal("file update lost content")
			}
			// The old deployment is untouched (hardlinks never modified in place).
			if b, _ := os.ReadFile(filepath.Join(svc.layout.DeployDir(a.ID, d1.Deployment.ID), "index.html")); string(b) != "v1" {
				t.Fatalf("old deployment changed: %q", b)
			}
			if _, err := svc.PutFile(ctx, org, "usr_1", a.ID, "../x", strings.NewReader("x")); err == nil {
				t.Fatal("traversal path accepted")
			}
			if _, err := svc.PutFile(ctx, org, "usr_1", a.ID, ".env", strings.NewReader("x")); err == nil {
				t.Fatal("dotfile accepted")
			}
			if _, err := svc.PutFile(ctx, org, "usr_1", a.ID, "index.html/x", strings.NewReader("x")); err == nil {
				t.Fatal("path under a file accepted")
			}
			if _, err := svc.DeleteFile(ctx, org, "usr_1", a.ID, "app.js"); err != nil {
				t.Fatal(err)
			}
			if readActive(t, svc, a.ID, "app.js") != "" {
				t.Fatal("deleted file still active")
			}
			if _, err := svc.DeleteFile(ctx, org, "usr_1", a.ID, "missing.txt"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("delete missing: %v", err)
			}

			rb, err := svc.Rollback(ctx, org, a.ID, "")
			if err != nil || rb.Deployment.ID != d2.Deployment.ID {
				t.Fatalf("rollback to previous: %+v %v", rb, err)
			}
			if _, err := svc.Rollback(ctx, org, a.ID, d1.Deployment.ID); err != nil {
				t.Fatal(err)
			}
			if readActive(t, svc, a.ID, "index.html") != "v1" {
				t.Fatal("rollback not active")
			}
			ds, _ := svc.Deployments(ctx, org, a.ID)
			if len(ds) != 3 || !ds[2].Active {
				t.Fatalf("deployments: %+v", ds)
			}

			// Another org can't see or touch the app.
			if _, err := svc.Get(ctx, "org_other", a.ID); !errors.Is(err, store.ErrNotFound) {
				t.Fatal("cross-org read")
			}
			if _, err := svc.DeployBundle(ctx, "org_other", "u", a.ID, bytes.NewReader(nil)); !errors.Is(err, store.ErrNotFound) {
				t.Fatal("cross-org deploy")
			}

			// Storage quota: active size only.
			u, _ := store.GetUsage(ctx, st.DB(), org)
			if u.StorageBytes != 4 || u.Apps != 2 { // d1: "v1" + "js"
				t.Fatalf("usage = %+v", u)
			}
			big := tarGz(t, entry{name: "big.bin", body: strings.Repeat("x", 2<<20)})
			if _, err := svc.DeployBundle(ctx, org, "usr_1", a.ID, bytes.NewReader(big)); !errors.As(err, &qe) {
				t.Fatalf("storage quota not enforced: %v", err)
			}

			// KV
			if err := svc.KVPut(ctx, org, a.ID, "count", []byte("1")); err != nil {
				t.Fatal(err)
			}
			svc.KVPut(ctx, org, a.ID, "count", []byte("12"))
			svc.KVPut(ctx, org, a.ID, "other", []byte("x"))
			if v, ok, _ := svc.KVGet(ctx, a.ID, "count"); !ok || string(v) != "12" {
				t.Fatalf("kv get = %q %v", v, ok)
			}
			if keys, _ := svc.KVList(ctx, a.ID, "co"); len(keys) != 1 || keys[0] != "count" {
				t.Fatalf("kv list = %v", keys)
			}
			if keys, _ := svc.KVList(ctx, a.ID, ""); len(keys) != 2 {
				t.Fatalf("kv list all = %v", keys)
			}
			u, _ = store.GetUsage(ctx, st.DB(), org)
			if want := int64(4 + len("count") + 2 + len("other") + 1); u.StorageBytes != want {
				t.Fatalf("storage after kv = %d want %d", u.StorageBytes, want)
			}
			if err := svc.KVPut(ctx, org, a.ID, strings.Repeat("k", 129), nil); !errors.Is(err, ErrKVKey) {
				t.Fatalf("long key: %v", err)
			}
			if err := svc.KVPut(ctx, org, a.ID, "big", make([]byte, KVMaxValueBytes+1)); !errors.Is(err, ErrKVValue) {
				t.Fatalf("big value: %v", err)
			}
			svc.KVDelete(ctx, org, a.ID, "other")
			if _, ok, _ := svc.KVGet(ctx, a.ID, "other"); ok {
				t.Fatal("kv delete")
			}

			// Host lookup.
			site, err := svc.SiteByHost(ctx, "todo", "acme")
			if err != nil || site.App.ID != a.ID || !strings.HasSuffix(site.DeployDir, d1.Deployment.ID) {
				t.Fatalf("site: %+v %v", site, err)
			}
			if _, err := svc.SiteByHost(ctx, "nope", "acme"); !errors.Is(err, store.ErrNotFound) {
				t.Fatal("unknown label")
			}
			// Labels are per org: another org may use "todo" (and "control",
			// reserved only under acme here), and its host resolves to its app.
			beta := &store.Org{ID: "org_2", Slug: "beta", Name: "Beta"}
			if _, err := st.Write(ctx, func(tx store.Tx) error { return store.CreateOrg(ctx, tx, beta, "usr_1", "mem_2", 1) }); err != nil {
				t.Fatal(err)
			}
			b, _, err := svc.Create(ctx, beta.ID, "usr_1", "todo", "")
			if err != nil || b.OrgSlug != "beta" {
				t.Fatalf("same label in another org: %+v %v", b, err)
			}
			if _, _, err := svc.Create(ctx, beta.ID, "usr_1", "control", ""); err != nil {
				t.Fatalf("label reserved under another org: %v", err)
			}
			if site, err := svc.SiteByHost(ctx, "todo", "beta"); err != nil || site.App.ID != b.ID {
				t.Fatalf("beta site: %+v %v", site, err)
			}
			if site, err := svc.SiteByHost(ctx, "todo", "acme"); err != nil || site.App.ID != a.ID || site.App.OrgSlug != "acme" {
				t.Fatalf("acme site after beta create: %+v %v", site, err)
			}

			// Change log carries apps and deployments for the sync feed.
			var n int
			st.DB().QueryRow(`SELECT count(*) FROM changes WHERE tbl IN ('apps', 'deployments') AND org_id = ?`, org).Scan(&n)
			if n < 6 {
				t.Fatalf("changes rows = %d", n)
			}

			if _, err := svc.Delete(ctx, org, a.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(svc.layout.AppDir(a.ID)); !os.IsNotExist(err) {
				t.Fatal("app dir kept")
			}
			if _, err := svc.SiteByHost(ctx, "todo", "acme"); !errors.Is(err, store.ErrNotFound) {
				t.Fatal("deleted app still resolves")
			}
			u, _ = store.GetUsage(ctx, st.DB(), org)
			if u.Apps != 1 || u.StorageBytes != 0 {
				t.Fatalf("usage after delete = %+v", u)
			}
		})
	}
}

func TestPruneKeepsRecentDeployments(t *testing.T) {
	ctx := context.Background()
	svc, _, org := fixture(t, db.DriverSQLite, testLimits)
	a, _, _ := svc.Create(ctx, org, "u", "prune", "")
	var first string
	for i := 0; i < KeepDeployments+3; i++ {
		res, err := svc.PutFile(ctx, org, "u", a.ID, "index.html", strings.NewReader(strings.Repeat("x", i+1)))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = res.Deployment.ID
		}
	}
	ds, _ := svc.Deployments(ctx, org, a.ID)
	ready := 0
	for _, d := range ds {
		if d.Status == "ready" {
			ready++
		}
	}
	if ready != KeepDeployments+1 {
		t.Fatalf("ready = %d", ready)
	}
	if _, err := os.Stat(svc.layout.DeployDir(a.ID, first)); !os.IsNotExist(err) {
		t.Fatal("pruned files kept")
	}
	if _, err := svc.Rollback(ctx, org, a.ID, first); err == nil {
		t.Fatal("rollback to pruned deployment")
	}
}
