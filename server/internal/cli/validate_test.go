package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

type validateCase struct {
	Name     string            `json:"name"`
	Files    map[string]string `json:"files"`
	Symlinks map[string]string `json:"symlinks"`
	Generate *struct {
		Prefix string `json:"prefix"`
		Count  int    `json:"count"`
	} `json:"generate"`
	Expect struct {
		Errors    [][2]string `json:"errors"`
		Warnings  [][2]string `json:"warnings"`
		Functions []string    `json:"functions"`
	} `json:"expect"`
}

func loadCases(t *testing.T) []validateCase {
	t.Helper()
	b, err := os.ReadFile("testdata/validate-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []validateCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Cases
}

func writeCase(t *testing.T, c validateCase) string {
	t.Helper()
	dir := t.TempDir()
	write := func(p, body string) {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for p, body := range c.Files {
		write(p, body)
	}
	for p, target := range c.Symlinks {
		if err := os.Symlink(target, filepath.Join(dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	if g := c.Generate; g != nil {
		for i := 0; i < g.Count; i++ {
			write(fmt.Sprintf("%s%d.txt", g.Prefix, i), "x")
		}
	}
	return dir
}

func pairs(is []Issue) [][2]string {
	out := [][2]string{}
	for _, i := range is {
		out = append(out, [2]string{i.Code, i.Path})
	}
	sort.Slice(out, func(a, b int) bool { return out[a][0]+out[a][1] < out[b][0]+out[b][1] })
	return out
}

func sorted(p [][2]string) [][2]string {
	out := append([][2]string{}, p...)
	sort.Slice(out, func(a, b int) bool { return out[a][0]+out[a][1] < out[b][0]+out[b][1] })
	return out
}

func TestValidateSharedCases(t *testing.T) {
	for _, c := range loadCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			entries, err := WalkDir(writeCase(t, c))
			if err != nil {
				t.Fatal(err)
			}
			r := Validate(entries, nil)
			if got, want := pairs(r.Errors), sorted(c.Expect.Errors); !reflect.DeepEqual(got, want) {
				t.Errorf("errors = %v, want %v\n%+v", got, want, r.Errors)
			}
			if got, want := pairs(r.Warnings), sorted(c.Expect.Warnings); !reflect.DeepEqual(got, want) {
				t.Errorf("warnings = %v, want %v\n%+v", got, want, r.Warnings)
			}
			if want := append([]string{}, c.Expect.Functions...); !reflect.DeepEqual(r.Functions, want) {
				t.Errorf("functions = %v, want %v", r.Functions, want)
			}
		})
	}
}

// Packing then reading back must give the validator the same view, so a
// deploy of a directory and of its tarball behave the same.
func TestPackRoundTrip(t *testing.T) {
	for _, c := range loadCases(t) {
		if len(c.Symlinks) > 0 || c.Generate != nil {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			entries, err := WalkDir(writeCase(t, c))
			if err != nil {
				t.Fatal(err)
			}
			r := Validate(entries, nil)
			if !r.OK() {
				return // deploy refuses to pack bundles with errors
			}
			b, err := Pack(r)
			if err != nil {
				t.Fatal(err)
			}
			back, err := ReadArchive(b)
			if err != nil {
				t.Fatal(err)
			}
			r2 := Validate(back, nil)
			// Hidden entries are not packed, so only compare the rest.
			strip := func(is []Issue) [][2]string {
				var out [][2]string
				for _, p := range pairs(is) {
					if p[0] != "hidden_skipped" {
						out = append(out, p)
					}
				}
				return out
			}
			if !reflect.DeepEqual(strip(r.Errors), strip(r2.Errors)) || !reflect.DeepEqual(strip(r.Warnings), strip(r2.Warnings)) {
				t.Errorf("dir %v/%v, tarball %v/%v", r.Errors, r.Warnings, r2.Errors, r2.Warnings)
			}
			if r.Files != r2.Files || r.Bytes != r2.Bytes {
				t.Errorf("files/bytes %d/%d vs %d/%d", r.Files, r.Bytes, r2.Files, r2.Bytes)
			}
		})
	}
}

func TestArchiveRules(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name string, typ byte, body string) {
		h := &tar.Header{Name: name, Typeflag: typ, Mode: 0o644, Size: int64(len(body))}
		if typ != tar.TypeReg {
			h.Size = 0
			h.Linkname = "/etc/passwd"
		}
		tw.WriteHeader(h)
		if typ == tar.TypeReg {
			tw.Write([]byte(body))
		}
	}
	add("index.html", tar.TypeReg, "x")
	add("../evil.html", tar.TypeReg, "x")
	add(".hidden/link", tar.TypeSymlink, "")
	add("a", tar.TypeReg, "x")
	add("a/b.html", tar.TypeReg, "x")
	tw.Close()
	gz.Close()
	entries, err := ReadArchive(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	r := Validate(entries, nil)
	want := [][2]string{{"file_dir_conflict", "a"}, {"link", ".hidden/link"}, {"unsafe_path", "../evil.html"}}
	if got := pairs(r.Errors); !reflect.DeepEqual(got, sorted(want)) {
		t.Errorf("errors = %v, want %v", got, want)
	}
	if _, err := ReadArchive([]byte("plain text")); err == nil || !strings.Contains(err.Error(), "zip or tar.gz") {
		t.Errorf("want archive type error, got %v", err)
	}
}

func TestNodeSyntax(t *testing.T) {
	check := NodeSyntax()
	if check == nil {
		t.Skip("node not on PATH")
	}
	if err := check("api/a.js", []byte("export default () => new Response('x');")); err != nil {
		t.Errorf("valid module: %v", err)
	}
	err := check("api/a.js", []byte("export default () => new Response('x' ;\n"))
	if err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("want a syntax error at line 1, got %v", err)
	}
}
